#!/bin/sh
set -e

# Прогреваем pyannote до старта uvicorn. Это скачивает segmentation/embedding
# модели в HF_HOME и проверяет, что HF_TOKEN вообще имеет к ним доступ.
if [ "${WARMUP_MODELS:-true}" = "true" ]; then
    if [ -z "${HF_TOKEN}" ]; then
        echo "[ERROR] HF_TOKEN не задан: модель pyannote не скачать" >&2
        exit 1
    fi
    echo "[INFO] Прогрев pyannote speaker-diarization-3.1..."
    python - <<'PY'
import os
# diarize.py применяет патчи совместимости torchaudio до импорта pyannote;
# без этого Pipeline.from_pretrained может упасть на свежем torchaudio.
import diarize  # noqa: F401
from pyannote.audio import Pipeline

token = os.environ.get("HF_TOKEN")
print("[INFO] Downloading pyannote/speaker-diarization-3.1")
Pipeline.from_pretrained(
    "pyannote/speaker-diarization-3.1",
    use_auth_token=token,
)
print("[INFO] Модели диаризации готовы")
PY
fi

if [ "$#" -gt 0 ]; then
    exec "$@"
fi
exec uvicorn diarize:app --host 0.0.0.0 --port "${DIARIZE_PORT:-8002}"
