#!/usr/bin/env bash
# Runs llama-server in the foreground for pm2 (started by install.sh:
#   pm2 start deploy/llm/run.sh --name owpengram-llm --interpreter bash
# the same way pm2 runs owpengram-server.sh and deploy/whisper/run.sh).
# Settings come from $LLM_HOME/llm.env, written by install.sh.
#
# Loopback only: telesrv is the only client (TELESRV_AI_LLM_BASE_URL).
# CPU use is bounded three ways:
#   - LLM_THREADS ggml threads (12 = all physical cores on prod);
#   - nice 10, so telesrv, Postgres and whisper win when they need the CPU;
#   - LLM_PARALLEL slots (1: on CPU, parallel slots were slower than a
#     queue); telesrv admits at most TELESRV_AI_LLM_MAX_CONCURRENCY requests
#     with a bounded queue (TELESRV_AI_LLM_MAX_QUEUE), so work never piles up.
# Thinking is off: --reasoning-budget 0 plus enable_thinking=false for the
# chat template. Without the template switch Gemma 4 sometimes writes its
# reasoning ("The user wants me to translate...") into the answer itself.
set -euo pipefail
LLM_HOME="${LLM_HOME:-$HOME/owpengram-llm}"
[[ -f "$LLM_HOME/llm.env" ]] || { echo "[ERROR] $LLM_HOME/llm.env missing: run deploy/llm/install.sh" >&2; exit 1; }
# shellcheck source=/dev/null
source "$LLM_HOME/llm.env"
cd "$LLM_HOME"
# Each slot gets LLM_CONTEXT/LLM_PARALLEL tokens of context.
exec nice -n 10 "$LLM_BIN" \
  -m "$LLM_MODEL_PATH" \
  --alias "${LLM_ALIAS:-owpengram-llm}" \
  -t "${LLM_THREADS:-12}" -tb "${LLM_THREADS:-12}" \
  -c "${LLM_CONTEXT:-8192}" \
  --parallel "${LLM_PARALLEL:-1}" \
  --jinja \
  --reasoning-budget 0 \
  --chat-template-kwargs '{"enable_thinking":false}' \
  --no-webui \
  --host "${LLM_HOST:-127.0.0.1}" \
  --port "${LLM_PORT:-8179}"
