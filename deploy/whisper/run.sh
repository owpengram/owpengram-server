#!/usr/bin/env bash
# Runs whisper-server in the foreground for pm2 (started by install.sh:
#   pm2 start deploy/whisper/run.sh --name owpengram-whisper --interpreter bash
# the same way pm2 runs owpengram-server.sh). Settings come from
# $WHISPER_HOME/whisper.env, written by install.sh.
#
# Loopback only: telesrv is the only client (TELESRV_ASR_URL). -l auto lets
# whisper detect the language per message; telesrv also sends language=auto.
# nice keeps transcription from competing with telesrv and Postgres.
set -euo pipefail
WHISPER_HOME="${WHISPER_HOME:-$HOME/owpengram-whisper}"
[[ -f "$WHISPER_HOME/whisper.env" ]] || { echo "[ERROR] $WHISPER_HOME/whisper.env missing: run deploy/whisper/install.sh" >&2; exit 1; }
# shellcheck source=/dev/null
source "$WHISPER_HOME/whisper.env"
cd "$WHISPER_HOME"
exec nice -n 10 "$WHISPER_BIN" \
  -m "$WHISPER_MODEL_PATH" \
  -l auto \
  -t "${WHISPER_THREADS:-8}" \
  --host "${WHISPER_HOST:-127.0.0.1}" \
  --port "${WHISPER_PORT:-8178}"
