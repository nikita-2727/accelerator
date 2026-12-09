import os
import uuid
import subprocess
import asyncio
from fastapi import FastAPI, HTTPException
from pydantic import BaseModel
from contextlib import asynccontextmanager
import requests

# Для демо на 4 ГБ VRAM полноценный denoise (BS-Roformer) слишком тяжёлый.
# Оставляем ту же стадию и тот же API, но вместо модели делаем нормализацию:
# mono 16 кГц WAV. Для diarize/ASR это даже удобнее, а GPU не занимается.
DENOISE_TIMEOUT_SECONDS = int(os.getenv("DENOISE_TIMEOUT_SECONDS", "600"))

@asynccontextmanager
async def lifespan(app: FastAPI):
    print("[INFO] Сервер нормализации аудио запущен. GPU не используется.")
    yield

app = FastAPI(lifespan=lifespan)

class ProcessRequest(BaseModel):
    input_url: str
    output_url: str

@app.get("/ready")
async def check_ready():
    return {"status": "ready"}

def process_normalize(input_url: str, output_url: str, task_id: str):
    local_input = f"/tmp/{task_id}_input"
    local_output = f"/tmp/{task_id}_normalized.wav"

    try:
        print(f"[INFO] Скачивание аудио {input_url}")
        r = requests.get(input_url, stream=True, timeout=(10, 300))
        r.raise_for_status()
        with open(local_input, 'wb') as f:
            for chunk in r.iter_content(chunk_size=8192):
                f.write(chunk)

        print("[INFO] Нормализация в mono 16 кГц WAV через ffmpeg...")
        subprocess.run(
            [
                "ffmpeg", "-y",
                "-i", local_input,
                "-vn",
                "-ac", "1",
                "-ar", "16000",
                "-c:a", "pcm_s16le",
                local_output,
            ],
            check=True,
            capture_output=True,
            text=True,
            timeout=DENOISE_TIMEOUT_SECONDS,
        )

        print("[INFO] Отправка нормализованного файла в хранилище...")
        with open(local_output, 'rb') as fout:
            resp = requests.put(
                output_url,
                data=fout,
                headers={"Content-Type": "audio/wav"},
                timeout=(10, 1800),
            )
            resp.raise_for_status()
        print("[SUCCESS] Нормализация завершена.")

    finally:
        for f in [local_input, local_output]:
            if f and os.path.exists(f):
                os.remove(f)

@app.post("/denoise")
async def denoise(request: ProcessRequest):
    task_id = str(uuid.uuid4())[:8]
    try:
        await asyncio.to_thread(process_normalize, request.input_url, request.output_url, task_id)
        return {"status": "ok"}
    except subprocess.CalledProcessError as e:
        detail = (e.stderr or "").strip()[-1000:]
        raise HTTPException(status_code=500, detail=f"ffmpeg error: {detail}")
    except Exception as e:
        raise HTTPException(status_code=500, detail=str(e))
