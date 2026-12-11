#!/usr/bin/env bash
# Sets up the speech-to-text backend for voice message transcription
# (messages.transcribeAudio): builds whisper.cpp's whisper-server from the
# official repository at a pinned tag, downloads a pinned official ggml model
# with a sha256 check, smoke-tests it, and runs it under pm2 next to
# owpengram-server (the same pattern: pm2 runs a bash script, see run.sh).
# whisper-server listens on 127.0.0.1 only.
#
# Run as the user that owns pm2 (onysd on prod), from anywhere:
#   deploy/whisper/install.sh              # small model (default)
#   WHISPER_MODEL=large-v3-turbo-q5_0 deploy/whisper/install.sh
#   deploy/whisper/install.sh --no-pm2     # build + download + test only
#
# Prerequisites (Ubuntu; install once as a sudoer, the script never sudoes):
#   sudo apt-get install -y build-essential cmake git curl ffmpeg
# ffmpeg is used by owpengram-server itself (TELESRV_ASR_FFMPEG) to decode
# OGG/Opus voice notes and MP4 round videos, which whisper.cpp cannot read.
#
# Then add to owpengram-server's .env and restart owpengram-server
# (./owpengram-server.sh restart):
#   TELESRV_ASR_URL=http://127.0.0.1:8178
# (the other TELESRV_ASR_* settings have working defaults; see .env.example).
#
# Re-running is safe: a finished build or a verified model is reused, and the
# pm2 process is restarted rather than duplicated.
set -euo pipefail

# --- pinned versions -------------------------------------------------------
# whisper.cpp v1.9.5 (2026-10-06): the release before the newest (v1.9.6,
# 2026-11-23), per our "previous release + its patches" rule. The tag object
# is verified against the commit it pointed to when this script was written.
WHISPER_REPO="https://github.com/ggml-org/whisper.cpp.git"
WHISPER_TAG="v1.9.5"
WHISPER_COMMIT="d1be6fde11ac6e0407606b4e42fe72d34add8037"
# Models come from the official ggerganov/whisper.cpp Hugging Face repository
# at a fixed revision; sha256 values are that revision's LFS object ids.
HF_REPO="https://huggingface.co/ggerganov/whisper.cpp"
HF_REVISION="5359861c739e955e79d9a303bcbc70fb988958b1"
WHISPER_MODEL="${WHISPER_MODEL:-small}"
case "$WHISPER_MODEL" in
  small)                # 488 MB, multilingual, ~1 GB RAM: the default
    MODEL_SHA256="1be3a9b2063867b937e64e2ec7483364a79917e157fa98c5d94b5c1fffea987b" ;;
  base)                 # 148 MB, ~3x faster than small, much weaker uk/ru
    MODEL_SHA256="60ed5bc3dd14eea856493d334349b405782ddcaf0028d4b5df4088345fba2efe" ;;
  large-v3-turbo-q5_0)  # 574 MB, best uk/ru, ~4-6x slower than small on CPU
    MODEL_SHA256="394221709cd5ad1f40c46e6031ca61bce88931e6e088c188294c6d5a55ffa7e2" ;;
  *) echo "[ERROR] unknown WHISPER_MODEL=$WHISPER_MODEL (small, base, large-v3-turbo-q5_0)" >&2; exit 1 ;;
esac
MODEL_FILE="ggml-${WHISPER_MODEL}.bin"

# --- layout ------------------------------------------------------------------
# Outside the owpengram-server checkout, so git status there stays clean.
WHISPER_HOME="${WHISPER_HOME:-$HOME/owpengram-whisper}"
PM2_NAME="${PM2_NAME:-owpengram-whisper}"
WHISPER_PORT="${WHISPER_PORT:-8178}"
# 8 of the 12 physical cores (Ryzen 9 5900X on prod): leaves room for
# telesrv/Postgres; whisper's ggml threads scale with physical cores only.
WHISPER_THREADS="${WHISPER_THREADS:-8}"
JOBS="${JOBS:-$(( $(nproc) > 8 ? 8 : $(nproc) ))}"
USE_PM2=1
[[ "${1:-}" == "--no-pm2" ]] && USE_PM2=0

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
SRC="$WHISPER_HOME/src/whisper.cpp-$WHISPER_TAG"
BUILD="$WHISPER_HOME/build/$WHISPER_TAG"
BIN_DIR="$WHISPER_HOME/bin"
MODELS="$WHISPER_HOME/models"

ok()  { echo "[ok] $*"; }
die() { echo "[ERROR] $*" >&2; exit 1; }

[[ "$(id -u)" -ne 0 ]] || die "do not run as root: whisper-server parses uploaded audio and must run unprivileged"

missing=()
for tool in git cmake make g++ curl sha256sum ffmpeg; do
  command -v "$tool" >/dev/null 2>&1 || missing+=("$tool")
done
if ((USE_PM2)) && ! command -v pm2 >/dev/null 2>&1; then missing+=(pm2); fi
if ((${#missing[@]})); then
  die "missing: ${missing[*]} -- as a sudoer run: sudo apt-get install -y build-essential cmake git curl ffmpeg (pm2: npm i -g pm2)"
fi
ok "prerequisites present ($(cmake --version | head -1), $(ffmpeg -version | head -1 | cut -d' ' -f1-3))"

mkdir -p "$WHISPER_HOME/src" "$WHISPER_HOME/build" "$BIN_DIR" "$MODELS"

# --- 1. source at the pinned tag -----------------------------------------------
if [[ ! -d "$SRC/.git" ]]; then
  echo "[..] cloning $WHISPER_REPO at $WHISPER_TAG"
  git clone --quiet --depth 1 --branch "$WHISPER_TAG" "$WHISPER_REPO" "$SRC"
fi
head_commit="$(git -C "$SRC" rev-parse 'HEAD^{commit}')"
[[ "$head_commit" == "$WHISPER_COMMIT" ]] || die "whisper.cpp $WHISPER_TAG is $head_commit, expected $WHISPER_COMMIT (tag moved? remove $SRC to re-clone, then investigate)"
[[ -z "$(git -C "$SRC" status --porcelain)" ]] || die "$SRC has local changes"
ok "whisper.cpp $WHISPER_TAG ($WHISPER_COMMIT)"

# --- 2. build whisper-server (static, CPU, native SIMD: AVX2/FMA on prod) -----
SERVER_BIN="$BIN_DIR/whisper-server-$WHISPER_TAG"
if [[ ! -x "$SERVER_BIN" ]]; then
  echo "[..] building whisper-server with $JOBS jobs (a few minutes)"
  cmake -S "$SRC" -B "$BUILD" -DCMAKE_BUILD_TYPE=Release \
    -DBUILD_SHARED_LIBS=OFF -DGGML_NATIVE=ON \
    -DWHISPER_BUILD_TESTS=OFF -DWHISPER_BUILD_EXAMPLES=ON -DWHISPER_BUILD_SERVER=ON \
    -DWHISPER_SDL2=OFF -DWHISPER_CURL=OFF >/dev/null
  cmake --build "$BUILD" --config Release --target whisper-server -j "$JOBS" >/dev/null
  install -m 0755 "$BUILD/bin/whisper-server" "$SERVER_BIN"
fi
ln -sfn "$(basename "$SERVER_BIN")" "$BIN_DIR/whisper-server"
ok "whisper-server: $SERVER_BIN"

# --- 3. model, verified -----------------------------------------------------------
MODEL_PATH="$MODELS/$MODEL_FILE"
verify_model() { echo "$MODEL_SHA256  $1" | sha256sum --check --status; }
if [[ -f "$MODEL_PATH" ]] && verify_model "$MODEL_PATH"; then
  ok "model $MODEL_FILE already verified"
else
  echo "[..] downloading $MODEL_FILE (revision $HF_REVISION)"
  curl -fL --retry 3 --proto '=https' --tlsv1.2 -o "$MODEL_PATH.part" \
    "$HF_REPO/resolve/$HF_REVISION/$MODEL_FILE"
  verify_model "$MODEL_PATH.part" || { rm -f "$MODEL_PATH.part"; die "sha256 mismatch for $MODEL_FILE"; }
  mv -f "$MODEL_PATH.part" "$MODEL_PATH"
  ok "model $MODEL_FILE sha256 $MODEL_SHA256"
fi

# --- 4. settings run.sh reads -------------------------------------------------------
cat >"$WHISPER_HOME/whisper.env" <<EOF
# Written by deploy/whisper/install.sh; read by deploy/whisper/run.sh.
WHISPER_BIN=$BIN_DIR/whisper-server
WHISPER_MODEL_PATH=$MODEL_PATH
WHISPER_HOST=127.0.0.1
WHISPER_PORT=$WHISPER_PORT
WHISPER_THREADS=$WHISPER_THREADS
EOF
ok "settings: $WHISPER_HOME/whisper.env"

# --- 5. smoke test on a spare port with the sample from the source tree -------------
SMOKE_PORT=$((WHISPER_PORT + 10000))
echo "[..] smoke test on 127.0.0.1:$SMOKE_PORT"
"$BIN_DIR/whisper-server" -m "$MODEL_PATH" -l auto -t "$WHISPER_THREADS" \
  --host 127.0.0.1 --port "$SMOKE_PORT" >"$WHISPER_HOME/smoke.log" 2>&1 &
smoke_pid=$!
trap 'kill "$smoke_pid" 2>/dev/null || true' EXIT
for _ in $(seq 1 60); do
  curl -fsS "http://127.0.0.1:$SMOKE_PORT/health" >/dev/null 2>&1 && break
  kill -0 "$smoke_pid" 2>/dev/null || die "whisper-server exited, see $WHISPER_HOME/smoke.log"
  sleep 1
done
# The same conversion owpengram-server does: OGG/Opus voice note -> 16 kHz WAV.
ffmpeg -nostdin -hide_banner -loglevel error -y -i "$SRC/samples/jfk.wav" -c:a libopus -b:a 24k "$WHISPER_HOME/smoke.ogg"
ffmpeg -nostdin -hide_banner -loglevel error -y -i "$WHISPER_HOME/smoke.ogg" -map 0:a:0 -ac 1 -ar 16000 -c:a pcm_s16le -f wav "$WHISPER_HOME/smoke.wav"
start_ns=$(date +%s%N)
reply="$(curl -fsS "http://127.0.0.1:$SMOKE_PORT/inference" \
  -F file=@"$WHISPER_HOME/smoke.wav" -F response_format=json -F language=auto -F temperature=0.0)"
elapsed_ms=$(( ($(date +%s%N) - start_ns) / 1000000 ))
kill "$smoke_pid" 2>/dev/null || true
wait "$smoke_pid" 2>/dev/null || true
trap - EXIT
rm -f "$WHISPER_HOME/smoke.ogg" "$WHISPER_HOME/smoke.wav"
grep -qi "country" <<<"$reply" || die "unexpected transcription: $reply"
ok "smoke test: 11 s sample transcribed in ${elapsed_ms} ms: $reply"

# --- 6. pm2, like owpengram-server ---------------------------------------------------
if ((USE_PM2)); then
  if pm2 describe "$PM2_NAME" >/dev/null 2>&1; then
    WHISPER_HOME="$WHISPER_HOME" pm2 restart "$PM2_NAME" --update-env >/dev/null
    ok "pm2: restarted $PM2_NAME"
  else
    WHISPER_HOME="$WHISPER_HOME" pm2 start "$SCRIPT_DIR/run.sh" --name "$PM2_NAME" --interpreter bash \
      --cwd "$WHISPER_HOME" --max-memory-restart 4G --time >/dev/null
    ok "pm2: started $PM2_NAME"
  fi
  pm2 save >/dev/null
  ok "pm2: process list saved"
  for _ in $(seq 1 60); do
    curl -fsS "http://127.0.0.1:$WHISPER_PORT/health" >/dev/null 2>&1 && break
    sleep 1
  done
  curl -fsS "http://127.0.0.1:$WHISPER_PORT/health" >/dev/null || die "pm2 $PM2_NAME is not healthy: pm2 logs $PM2_NAME"
  ok "whisper-server healthy on 127.0.0.1:$WHISPER_PORT"
fi

cat <<EOF

Done. To enable transcription, add to owpengram-server's .env:
  TELESRV_ASR_URL=http://127.0.0.1:$WHISPER_PORT
then restart owpengram-server (./owpengram-server.sh restart).
EOF
