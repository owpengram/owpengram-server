#!/usr/bin/env bash
# Sets up the self-hosted language model that powers message translation
# (messages.translateText) and the AI writing tools (compose, tones, rich
# compose): builds llama.cpp's llama-server from the official repository at
# a pinned tag, downloads a pinned GGUF model with a sha256 check, smoke-tests
# a translation, and runs it under pm2 next to owpengram-server and
# owpengram-whisper (pm2 runs a bash script, see run.sh). llama-server
# listens on 127.0.0.1 only and needs no API key; no request leaves the host.
#
# Run as the user that owns pm2 (onysd on prod), from anywhere:
#   deploy/llm/install.sh                       # default model (see below)
#   LLM_MODEL=qwen3-4b-2507 deploy/llm/install.sh
#   deploy/llm/install.sh --no-pm2              # build + download + test only
#
# Prerequisites (Ubuntu; install once as a sudoer, the script never sudoes):
#   sudo apt-get install -y build-essential cmake git curl
#
# Then add the lines the script prints at the end to owpengram-server's .env
# and restart owpengram-server (./owpengram-server.sh restart). The full
# procedure, resource numbers and rollback are in deploy/llm/RUNBOOK.md.
#
# Re-running is safe: a finished build or a verified model is reused, and the
# pm2 process is restarted rather than duplicated.
set -euo pipefail

# --- pinned versions -------------------------------------------------------
# llama.cpp b13005 (2026-12-05), about a week old when this was written, per
# our "not the newest, a settled release" rule. The tag is verified against
# the commit it pointed to.
LLAMA_REPO="https://github.com/ggml-org/llama.cpp.git"
LLAMA_TAG="b13005"
LLAMA_COMMIT="0a069810e605f3d5486bfea489164dba46647614"
# Models: Apache-2.0 instruct models, Q4_K_M GGUF at a fixed Hugging Face
# revision; sha256 values are that revision's LFS object ids.
LLM_MODEL="${LLM_MODEL:-gemma4-e2b}"
case "$LLM_MODEL" in
  gemma4-e2b)     # Google Gemma 4 E2B instruct, Apache-2.0, 3.1 GB, ~4.1 GB RAM: the
                  # default since 2026-12-23. On prod (12 threads) ~25 t/s and
                  # ~700 t/s prompt vs E4B 13 / 210; rewrite and translation
                  # quality about the same, long summaries a little looser
    HF_REPO="unsloth/gemma-4-E2B-it-GGUF"
    HF_REVISION="0314792d7f1f7e229411f620751375812bb9faf2"
    MODEL_FILE="gemma-4-E2B-it-Q4_K_M.gguf"
    MODEL_SHA256="740185b21d22ceb83a11c3aa62ad5842ef32c70f6096d756bbee85a1e4ec34b8" ;;
  gemma4-e4b)     # Google Gemma 4 E4B instruct, Apache-2.0, 5.0 GB, ~6 GB RAM:
                  # the best Ukrainian/Russian of the candidates, half the speed
    HF_REPO="unsloth/gemma-4-E4B-it-GGUF"
    HF_REVISION="bfc15c382204943c3a8fff0c750b94ae2364d7a3"
    MODEL_FILE="gemma-4-E4B-it-Q4_K_M.gguf"
    MODEL_SHA256="85a896a047553e842f25297ee5b031d64ff30147d9c4af17b1e4b394cd1fab87" ;;
  qwen3-4b-2507)  # Qwen3-4B-Instruct-2507, Apache-2.0, 2.5 GB, ~3.5 GB RAM:
                  # ~1.5x faster, weaker Ukrainian
    HF_REPO="unsloth/Qwen3-4B-Instruct-2507-GGUF"
    HF_REVISION="a06e946bb6b655725eafa393f4a9745d460374c9"
    MODEL_FILE="Qwen3-4B-Instruct-2507-Q4_K_M.gguf"
    MODEL_SHA256="3605803b982cb64aead44f6c1b2ae36e3acdb41d8e46c8a94c6533bc4c67e597" ;;
  *) echo "[ERROR] unknown LLM_MODEL=$LLM_MODEL (gemma4-e2b, gemma4-e4b, qwen3-4b-2507)" >&2; exit 1 ;;
esac

# --- layout ------------------------------------------------------------------
# Outside the owpengram-server checkout, so git status there stays clean.
LLM_HOME="${LLM_HOME:-$HOME/owpengram-llm}"
PM2_NAME="${PM2_NAME:-owpengram-llm}"
LLM_PORT="${LLM_PORT:-8179}"
LLM_ALIAS="${LLM_ALIAS:-owpengram-llm}"
# All 12 physical cores (Ryzen 9 5900X on prod) since 2026-12-23: the model is
# niced, so telesrv, Postgres and whisper still win when they need the CPU.
# Generation is memory-bound (E4B: same 13 t/s on 8 and 12 threads); the
# extra threads speed up reading long prompts.
LLM_THREADS="${LLM_THREADS:-12}"
# One request at a time. Measured with Gemma 4 E4B on CPU: two parallel
# slots made two concurrent translations take 18.5 s together instead of
# 11 s one after the other, so extra requests wait in telesrv's queue
# (TELESRV_AI_LLM_MAX_QUEUE) instead.
LLM_PARALLEL="${LLM_PARALLEL:-1}"
LLM_CONTEXT="${LLM_CONTEXT:-8192}"
JOBS="${JOBS:-$(( $(nproc) > 8 ? 8 : $(nproc) ))}"
USE_PM2=1
[[ "${1:-}" == "--no-pm2" ]] && USE_PM2=0

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
SRC="$LLM_HOME/src/llama.cpp-$LLAMA_TAG"
BUILD="$LLM_HOME/build/$LLAMA_TAG"
BIN_DIR="$LLM_HOME/bin"
MODELS="$LLM_HOME/models"

ok()  { echo "[ok] $*"; }
die() { echo "[ERROR] $*" >&2; exit 1; }

[[ "$(id -u)" -ne 0 ]] || die "do not run as root: llama-server parses user text and must run unprivileged"

missing=()
for tool in git cmake make g++ curl sha256sum; do
  command -v "$tool" >/dev/null 2>&1 || missing+=("$tool")
done
if ((USE_PM2)) && ! command -v pm2 >/dev/null 2>&1; then missing+=(pm2); fi
if ((${#missing[@]})); then
  die "missing: ${missing[*]} -- as a sudoer run: sudo apt-get install -y build-essential cmake git curl (pm2: npm i -g pm2)"
fi
ok "prerequisites present ($(cmake --version | head -1))"
grep -qw avx2 /proc/cpuinfo || echo "[warn] this CPU has no AVX2: the model will be several times slower than measured on prod"

mkdir -p "$LLM_HOME/src" "$LLM_HOME/build" "$BIN_DIR" "$MODELS"

# --- 1. source at the pinned tag -----------------------------------------------
if [[ ! -d "$SRC/.git" ]]; then
  echo "[..] cloning $LLAMA_REPO at $LLAMA_TAG"
  git clone --quiet --depth 1 --branch "$LLAMA_TAG" "$LLAMA_REPO" "$SRC"
fi
head_commit="$(git -C "$SRC" rev-parse 'HEAD^{commit}')"
[[ "$head_commit" == "$LLAMA_COMMIT" ]] || die "llama.cpp $LLAMA_TAG is $head_commit, expected $LLAMA_COMMIT (tag moved? remove $SRC to re-clone, then investigate)"
[[ -z "$(git -C "$SRC" status --porcelain)" ]] || die "$SRC has local changes"
ok "llama.cpp $LLAMA_TAG ($LLAMA_COMMIT)"

# --- 2. build llama-server (static, CPU, native SIMD: AVX2/FMA on prod) -------
# No curl/OpenSSL: the server never downloads anything itself.
SERVER_BIN="$BIN_DIR/llama-server-$LLAMA_TAG"
if [[ ! -x "$SERVER_BIN" ]]; then
  echo "[..] building llama-server with $JOBS jobs (5-10 minutes)"
  cmake -S "$SRC" -B "$BUILD" -DCMAKE_BUILD_TYPE=Release \
    -DBUILD_SHARED_LIBS=OFF -DGGML_NATIVE=ON \
    -DLLAMA_CURL=OFF -DLLAMA_OPENSSL=OFF \
    -DLLAMA_BUILD_TESTS=OFF -DLLAMA_BUILD_EXAMPLES=OFF \
    -DLLAMA_BUILD_SERVER=ON -DLLAMA_BUILD_TOOLS=ON >/dev/null
  nice -n 10 cmake --build "$BUILD" --config Release --target llama-server -j "$JOBS" >/dev/null
  install -m 0755 "$BUILD/bin/llama-server" "$SERVER_BIN"
fi
ln -sfn "$(basename "$SERVER_BIN")" "$BIN_DIR/llama-server"
ok "llama-server: $SERVER_BIN"

# --- 3. model, verified -----------------------------------------------------------
MODEL_PATH="$MODELS/$MODEL_FILE"
verify_model() { echo "$MODEL_SHA256  $1" | sha256sum --check --status; }
if [[ -f "$MODEL_PATH" ]] && verify_model "$MODEL_PATH"; then
  ok "model $MODEL_FILE already verified"
else
  echo "[..] downloading $MODEL_FILE from $HF_REPO (revision $HF_REVISION)"
  curl -fL --retry 3 --proto '=https' --tlsv1.2 -o "$MODEL_PATH.part" \
    "https://huggingface.co/$HF_REPO/resolve/$HF_REVISION/$MODEL_FILE"
  verify_model "$MODEL_PATH.part" || { rm -f "$MODEL_PATH.part"; die "sha256 mismatch for $MODEL_FILE"; }
  mv -f "$MODEL_PATH.part" "$MODEL_PATH"
  ok "model $MODEL_FILE sha256 $MODEL_SHA256"
fi

# --- 4. settings run.sh reads -------------------------------------------------------
cat >"$LLM_HOME/llm.env" <<EOF
# Written by deploy/llm/install.sh; read by deploy/llm/run.sh and health.sh.
LLM_BIN=$BIN_DIR/llama-server
LLM_MODEL_PATH=$MODEL_PATH
LLM_ALIAS=$LLM_ALIAS
LLM_HOST=127.0.0.1
LLM_PORT=$LLM_PORT
LLM_THREADS=$LLM_THREADS
LLM_PARALLEL=$LLM_PARALLEL
LLM_CONTEXT=$LLM_CONTEXT
EOF
ok "settings: $LLM_HOME/llm.env"

# --- 5. smoke test on a spare port: one translation, timed ----------------------------
SMOKE_PORT=$((LLM_PORT + 10000))
echo "[..] smoke test on 127.0.0.1:$SMOKE_PORT (loading the model takes a few seconds)"
nice -n 10 "$BIN_DIR/llama-server" -m "$MODEL_PATH" --alias "$LLM_ALIAS" \
  -t "$LLM_THREADS" -tb "$LLM_THREADS" -c 4096 --parallel 1 --jinja --reasoning-budget 0 --chat-template-kwargs '{"enable_thinking":false}' --no-webui \
  --host 127.0.0.1 --port "$SMOKE_PORT" >"$LLM_HOME/smoke.log" 2>&1 &
smoke_pid=$!
trap 'kill "$smoke_pid" 2>/dev/null || true' EXIT
for _ in $(seq 1 180); do
  curl -fsS "http://127.0.0.1:$SMOKE_PORT/health" >/dev/null 2>&1 && break
  kill -0 "$smoke_pid" 2>/dev/null || die "llama-server exited, see $LLM_HOME/smoke.log"
  sleep 1
done
start_ns=$(date +%s%N)
reply="$(curl -fsS --max-time 300 "http://127.0.0.1:$SMOKE_PORT/v1/chat/completions" \
  -H 'Content-Type: application/json' \
  -d '{"model":"'"$LLM_ALIAS"'","temperature":0.2,"max_tokens":128,"messages":[
        {"role":"system","content":"You are a translation engine. Translate the user text into the requested language. Output only the translation."},
        {"role":"user","content":"Translate to Ukrainian:\n\nThe server update is scheduled for Friday night."}]}')"
elapsed_ms=$(( ($(date +%s%N) - start_ns) / 1000000 ))
rss_mb=$(( $(awk '/VmRSS/{print $2}' "/proc/$smoke_pid/status" 2>/dev/null || echo 0) / 1024 ))
kill "$smoke_pid" 2>/dev/null || true
wait "$smoke_pid" 2>/dev/null || true
trap - EXIT
grep -q '"content"' <<<"$reply" || die "unexpected reply: $reply"
grep -qi 'п.ятниц' <<<"$reply" || echo "[warn] the translation does not mention Friday, check it: $reply"
ok "smoke test: translated in ${elapsed_ms} ms (cold), RSS ${rss_mb} MB"

# --- 6. pm2, like owpengram-server -------------------------------------------------
if ((USE_PM2)); then
  if pm2 describe "$PM2_NAME" >/dev/null 2>&1; then
    LLM_HOME="$LLM_HOME" pm2 restart "$PM2_NAME" --update-env >/dev/null
    ok "pm2: restarted $PM2_NAME"
  else
    # The memory ceiling is the model plus its KV cache with headroom; pm2
    # restarts the process if it ever leaks past it.
    LLM_HOME="$LLM_HOME" pm2 start "$SCRIPT_DIR/run.sh" --name "$PM2_NAME" --interpreter bash \
      --cwd "$LLM_HOME" --max-memory-restart 9G --time >/dev/null
    ok "pm2: started $PM2_NAME"
  fi
  pm2 save >/dev/null
  ok "pm2: process list saved"
  for _ in $(seq 1 180); do
    curl -fsS "http://127.0.0.1:$LLM_PORT/health" >/dev/null 2>&1 && break
    sleep 1
  done
  LLM_HOME="$LLM_HOME" "$SCRIPT_DIR/health.sh" "$LLM_PORT" || die "pm2 $PM2_NAME is not healthy: pm2 logs $PM2_NAME"
fi

cat <<EOF

Done. To enable translation and the AI tools, add to owpengram-server's .env
(replace an existing TELESRV_AI_PROVIDERS line):
  TELESRV_AI_PROVIDERS=llm
  TELESRV_AI_LLM_KIND=openai_chat
  TELESRV_AI_LLM_BASE_URL=http://127.0.0.1:$LLM_PORT/v1
  TELESRV_AI_LLM_MODEL=$LLM_ALIAS
  TELESRV_AI_LLM_MAX_OUTPUT_TOKENS=1024
  TELESRV_AI_LLM_MAX_CONCURRENCY=$LLM_PARALLEL
  TELESRV_AI_LLM_MAX_QUEUE=16
  TELESRV_TRANSLATION_PROVIDERS=llm
  TELESRV_AI_TIMEOUT=90s
  TELESRV_TRANSLATION_TIMEOUT=90s
then restart owpengram-server (./owpengram-server.sh restart).
See deploy/llm/RUNBOOK.md for the rest (rate limits, checks, rollback).
EOF
