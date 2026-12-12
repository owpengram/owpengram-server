#!/usr/bin/env bash
# Health check for the self-hosted model server: exits 0 when llama-server
# answers /health and a tiny chat completion, 1 otherwise. Safe for cron or
# a monitoring agent; prints one line.
#   deploy/llm/health.sh            # port from $LLM_HOME/llm.env, else 8179
#   deploy/llm/health.sh 8179
set -uo pipefail
LLM_HOME="${LLM_HOME:-$HOME/owpengram-llm}"
# shellcheck source=/dev/null
[[ -f "$LLM_HOME/llm.env" ]] && source "$LLM_HOME/llm.env"
PORT="${1:-${LLM_PORT:-8179}}"
BASE="http://127.0.0.1:$PORT"

if ! curl -fsS --max-time 5 "$BASE/health" >/dev/null 2>&1; then
  echo "[FAIL] llama-server on 127.0.0.1:$PORT: /health does not answer"
  exit 1
fi
start_ns=$(date +%s%N)
reply="$(curl -fsS --max-time 120 "$BASE/v1/chat/completions" \
  -H 'Content-Type: application/json' \
  -d '{"model":"'"${LLM_ALIAS:-owpengram-llm}"'","max_tokens":8,"temperature":0,"messages":[{"role":"user","content":"Reply with the single word: ok"}]}' 2>/dev/null)"
elapsed_ms=$(( ($(date +%s%N) - start_ns) / 1000000 ))
if ! grep -qi '"content"' <<<"$reply"; then
  echo "[FAIL] llama-server on 127.0.0.1:$PORT: chat completion failed"
  exit 1
fi
slots="$(curl -fsS --max-time 5 "$BASE/slots" 2>/dev/null | grep -o '"is_processing":true' | wc -l)"
echo "[ok] llama-server on 127.0.0.1:$PORT: chat completion in ${elapsed_ms} ms, busy slots: ${slots:-?}"
