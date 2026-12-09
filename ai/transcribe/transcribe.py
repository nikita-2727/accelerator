import os
import sys
import json
import uuid
import warnings
import gc
import asyncio
import requests
from pydub import AudioSegment
from contextlib import asynccontextmanager
from fastapi import FastAPI, HTTPException
from pydantic import BaseModel
from faster_whisper import WhisperModel


warnings.filterwarnings("ignore")

# Модель для 4 ГБ VRAM: large-v3-turbo в int8 занимает примерно 1.5–2.5 ГБ
# и по качеству на русском близка к large-v3. При первом запросе скачается
# в ASR_DOWNLOAD_ROOT, поэтому volume asr_models должен быть подключён.
ASR_MODEL = os.getenv("ASR_MODEL", "large-v3-turbo")
ASR_DEVICE = os.getenv("ASR_DEVICE", "cuda")
ASR_COMPUTE_TYPE = os.getenv("ASR_COMPUTE_TYPE", "int8_float16")
ASR_LANGUAGE = os.getenv("ASR_LANGUAGE", "ru")
ASR_BEAM_SIZE = int(os.getenv("ASR_BEAM_SIZE", "5"))
ASR_DOWNLOAD_ROOT = os.getenv("ASR_DOWNLOAD_ROOT", "/models/faster-whisper")


@asynccontextmanager
async def lifespan(app: FastAPI):
    print(
        f"[INFO] Сервер транскрипции запущен. model={ASR_MODEL}, "
        f"device={ASR_DEVICE}, compute={ASR_COMPUTE_TYPE}"
    )
    yield

app = FastAPI(lifespan=lifespan)


class TranscribeRequest(BaseModel):
    input_url: str         # Presigned GET на JSON диаризации
    denoised_url: str      # Presigned GET на аудио (denoised.wav)
    output_url: str        # Presigned PUT для результата (JSON с текстом)


@app.get("/ready")
async def check_ready():
    return {"status": "ready"}


def run_transcription(input_url: str, denoised_url: str, output_url: str, task_id: str):
    audio_path = f"/tmp/{task_id}_audio.wav"
    diar_json_path = f"/tmp/{task_id}_diar.json"
    result_path = f"/tmp/{task_id}_result.json"
    temp_chunk = f"/tmp/{task_id}_chunk.wav"

    asr_model = None

    try:
        # 1. Скачиваем нормализованное аудио и диаризацию
        print(f"[INFO] Скачивание аудио {denoised_url}")
        r = requests.get(denoised_url, stream=True, timeout=(10, 300))
        r.raise_for_status()
        with open(audio_path, 'wb') as f:
            for chunk in r.iter_content(chunk_size=8192):
                f.write(chunk)

        print(f"[INFO] Скачивание диаризации {input_url}")
        r = requests.get(input_url, timeout=(10, 120))
        r.raise_for_status()
        with open(diar_json_path, 'wb') as f:
            f.write(r.content)

        with open(diar_json_path, 'r', encoding='utf-8') as f:
            segments = json.load(f)

        # 2. Загрузка модели в VRAM. Модель небольшая, но при первом запросе
        # скачивается из Hugging Face.
        print(f"[INFO] Загрузка ASR-модели {ASR_MODEL}...")
        asr_model = WhisperModel(
            ASR_MODEL,
            device=ASR_DEVICE,
            compute_type=ASR_COMPUTE_TYPE,
            download_root=ASR_DOWNLOAD_ROOT,
        )

        full_audio = AudioSegment.from_file(audio_path)

        print(f"[INFO] Транскрибация {len(segments)} сегментов...")

        total_chunks = 0
        failed_chunks = 0

        for i, segment in enumerate(segments):
            start_ms = int(segment["start"] * 1000)
            end_ms = int(segment["end"] * 1000)

            if end_ms <= start_ms:
                segment["text"] = ""
                continue

            chunk = full_audio[start_ms:end_ms]
            duration_ms = len(chunk)

            # Увеличиваем короткие чанки до 500 мс
            if duration_ms < 500:
                chunk = chunk + AudioSegment.silent(
                    duration=500 - duration_ms,
                    frame_rate=chunk.frame_rate
                )

            full_text = ""
            MAX_CHUNK_MS = 30000  # 30 секунд

            for offset_ms in range(0, max(len(chunk), 1), MAX_CHUNK_MS):
                sub_chunk = chunk[offset_ms : offset_ms + MAX_CHUNK_MS]
                sub_chunk.export(temp_chunk, format="wav")

                total_chunks += 1
                try:
                    # condition_on_previous_text=False убирает зацикливание
                    # на длинных паузах, VAD не нужен: сегменты уже нарезаны.
                    whisper_segments, _ = asr_model.transcribe(
                        temp_chunk,
                        language=ASR_LANGUAGE or None,
                        beam_size=ASR_BEAM_SIZE,
                        vad_filter=False,
                        condition_on_previous_text=False,
                        without_timestamps=True,
                    )
                    text = " ".join(s.text.strip() for s in whisper_segments).strip()
                    if text:
                        full_text += text + " "
                except Exception as e:
                    failed_chunks += 1
                    print(f"\n[ERROR] Ошибка на сегменте {i}: {e}")

            segment["text"] = full_text.strip()

            sys.stdout.write(f"\rОбработано: {i+1}/{len(segments)}   ")
            sys.stdout.flush()

        if total_chunks > 0 and failed_chunks == total_chunks:
            raise RuntimeError("ASR не смогла распознать ни одного чанка")
        if failed_chunks > 0:
            print(f"[WARN] Не удалось распознать {failed_chunks} из {total_chunks} чанков")

        # 3. Сохранение и загрузка результата
        with open(result_path, 'w', encoding='utf-8') as f:
            json.dump(segments, f, ensure_ascii=False, indent=2)

        print(f"\n[INFO] Загрузка результата в {output_url}")
        with open(result_path, 'rb') as fout:
            resp = requests.put(
                output_url,
                data=fout,
                headers={"Content-Type": "application/json"},
                timeout=(10, 300),
            )
            resp.raise_for_status()

        print("[SUCCESS] Транскрипция завершена успешно")

    finally:
        print("\n[INFO] Выгрузка ASR-модели из VRAM...")
        if asr_model is not None:
            del asr_model
            gc.collect()
            print("[INFO] VRAM успешно освобождена.")

        for f in [audio_path, diar_json_path, result_path, temp_chunk]:
            if os.path.exists(f):
                os.remove(f)


@app.post("/transcribe")
async def transcribe(req: TranscribeRequest):
    task_id = str(uuid.uuid4())[:8]
    try:
        await asyncio.to_thread(
            run_transcription,
            req.input_url,
            req.denoised_url,
            req.output_url,
            task_id,
        )
        return {"status": "ok"}
    except Exception as e:
        raise HTTPException(status_code=500, detail=str(e))
