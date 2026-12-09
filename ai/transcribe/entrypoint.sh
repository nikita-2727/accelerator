#!/bin/sh
set -e

# Модель нужна до первого запроса, иначе демо будет ждать скачивание.
# download_model идемпотентен: если файлы уже лежат в volume, он ничего не качает.
if [ "${WARMUP_MODELS:-true}" = "true" ]; then
    echo "[INFO] Прогрев ASR-модели ${ASR_MODEL:-large-v3-turbo}..."
    python - <<'PY'
import os
from faster_whisper.utils import download_model

model = os.getenv("ASR_MODEL", "large-v3-turbo")
root = os.getenv("ASR_DOWNLOAD_ROOT", "/models/faster-whisper")
print(f"[INFO] Downloading faster-whisper model {model} to {root}")
download_model(model, cache_dir=root)
print("[INFO] ASR-модель готова")
PY
fi

if [ "$#" -gt 0 ]; then
    exec "$@"
fi
exec uvicorn transcribe:app --host 0.0.0.0 --port "${TRANSCRIBE_PORT:-8003}"
