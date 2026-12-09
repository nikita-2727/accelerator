import os
import re          # Добавлен модуль для регулярных выражений
import json
import uuid
import requests
import gc          # Сборщик мусора
import asyncio     # Асинхронность
import glob        # Для поиска .gguf файлов
from fastapi import FastAPI, HTTPException
from pydantic import BaseModel
from contextlib import asynccontextmanager
from llama_cpp import Llama


# ---------- Настройки контекста ----------
# 16k токенов хватает не на каждую встречу, поэтому длинный текст режем на
# части и сначала суммируем каждую часть, а потом собираем итоговый отчёт.
SUMMARY_N_CTX = int(os.getenv("SUMMARY_N_CTX", "16384"))
SUMMARY_MAX_TOKENS = int(os.getenv("SUMMARY_MAX_TOKENS", "4096"))
SUMMARY_CHUNK_CHARS = int(os.getenv("SUMMARY_CHUNK_CHARS", "24000"))
SUMMARY_CHUNK_OVERLAP = int(os.getenv("SUMMARY_CHUNK_OVERLAP", "1000"))

CHUNK_SYSTEM_PROMPT = (
    "Ниже часть стенограммы встречи. Кратко выпиши все факты, решения, задачи, "
    "имена, сроки и договорённости. Ничего не придумывай и не теряй детали."
)


# ---------- Вспомогательные функции ----------
def clean_llm_text(text: str) -> str:
    """Убирает служебный блок  thinking...</think> и лишние пробелы."""
    return re.sub(r' thinking.*?</think>', '', text, flags=re.DOTALL).strip()


def split_text(text: str, max_chars: int, overlap: int) -> list[str]:
    """Режет текст на перекрывающиеся куски, чтобы не потерять стыки."""
    if len(text) <= max_chars:
        return [text]

    # защита от бесконечного цикла, если overlap случайно больше окна
    overlap = min(overlap, max_chars // 4)
    chunks = []
    start = 0
    while start < len(text):
        end = min(start + max_chars, len(text))
        chunks.append(text[start:end])
        if end == len(text):
            break
        start = max(0, end - overlap)
    return chunks


def generate(llm: Llama, system_prompt: str, user_content: str, max_tokens: int) -> str:
    output = llm.create_chat_completion(
        messages=[
            {"role": "system", "content": system_prompt},
            {"role": "user", "content": user_content},
        ],
        max_tokens=max_tokens,
        temperature=0.2,
    )
    return clean_llm_text(output['choices'][0]['message']['content'])


def summarize_long_text(llm: Llama, transcript_text: str, final_prompt: str) -> str:
    """Map-reduce суммаризация: длинный текст сначала жмём по частям."""
    chunks = split_text(transcript_text, SUMMARY_CHUNK_CHARS, SUMMARY_CHUNK_OVERLAP)
    if len(chunks) == 1:
        return generate(llm, final_prompt, f"Транскрипция:\n{transcript_text}", SUMMARY_MAX_TOKENS)

    partials = []
    for i, chunk in enumerate(chunks, 1):
        print(f"[INFO] Суммаризация части {i}/{len(chunks)}")
        partials.append(
            generate(llm, CHUNK_SYSTEM_PROMPT, f"Часть {i}:\n{chunk}", 1024)
        )

    combined = "\n\n".join(partials)
    # на всякий случай повторяем reduce, если частичные конспекты всё ещё не влезли
    for _ in range(2):
        if len(combined) <= SUMMARY_CHUNK_CHARS:
            break
        reduce_chunks = split_text(combined, SUMMARY_CHUNK_CHARS, SUMMARY_CHUNK_OVERLAP)
        reduced = []
        for i, chunk in enumerate(reduce_chunks, 1):
            print(f"[INFO] Сжатие промежуточного конспекта {i}/{len(reduce_chunks)}")
            reduced.append(
                generate(llm, CHUNK_SYSTEM_PROMPT, f"Часть {i}:\n{chunk}", 1024)
            )
        combined = "\n\n".join(reduced)

    return generate(
        llm,
        final_prompt,
        f"Ниже конспекты частей встречи. Собери из них единый итоговый отчёт:\n\n{combined}",
        SUMMARY_MAX_TOKENS,
    )


# ---------- Вспомогательные функции ----------
def prepare_transcript(json_filepath):
    """Склеивает реплики одного спикера из сырого JSON стенограммы."""
    with open(json_filepath, 'r', encoding='utf-8') as f:
        data = json.load(f)

    transcript_lines = []
    current_speaker = None
    current_text = []

    for entry in data:
        speaker = entry.get("speaker", "UNKNOWN")
        text = entry.get("text", "").strip()

        if not text or "[ОШИБКА ПОДКЛЮЧЕНИЯ" in text:
            continue

        if speaker == current_speaker:
            current_text.append(text)
        else:
            if current_speaker is not None:
                transcript_lines.append(f"{current_speaker}: {' '.join(current_text)}")
            current_speaker = speaker
            current_text = [text]

    if current_speaker is not None:
        transcript_lines.append(f"{current_speaker}: {' '.join(current_text)}")

    return "\n".join(transcript_lines)

# ---------- Жизненный цикл ----------
@asynccontextmanager
async def lifespan(app: FastAPI):
    # Модель больше не грузим при старте
    print("[INFO] Сервер саммаризации запущен. VRAM свободна. Ожидание запросов...")
    yield

app = FastAPI(lifespan=lifespan)

# ---------- Модель запроса ----------
class SummarizeRequest(BaseModel):
    input_url: str   # Presigned GET на JSON стенограммы
    prompt: str      # Системный промпт (инструкция для LLM)
    output_url: str  # Presigned PUT для итогового JSON-отчёта

@app.get("/ready")
async def check_ready():
    return {"status": "ready"}

# ---------- Логика обработки (с работой в VRAM) ----------
def run_summarization(input_url: str, output_url: str, prompt: str, task_id: str):
    local_input = f"/tmp/{task_id}_transcript.json"
    local_output = f"/tmp/{task_id}_summary.json"
    
    llm = None

    try:
        # 1. Скачиваем стенограмму
        print(f"[INFO] Скачивание стенограммы {input_url}")
        r = requests.get(input_url, stream=True, timeout=(10, 300))
        r.raise_for_status()
        with open(local_input, 'wb') as f:
            for chunk in r.iter_content(chunk_size=8192):
                f.write(chunk)

        # 2. Подготовка текста
        transcript_text = prepare_transcript(local_input)
        print("[INFO] Текст подготовлен.")

        # 3. Динамический поиск модели .gguf (заменяет логику start.sh)
        model_path = os.environ.get("LOCAL_MODEL_PATH", "./models")

        # Если точного файла нет — ищем .gguf рядом с ним или в переданной папке
        if not os.path.isfile(model_path):
            search_dir = model_path if os.path.isdir(model_path) else (os.path.dirname(model_path) or "./models")
            gguf_files = sorted(glob.glob(os.path.join(search_dir, "*.gguf")))
            if not gguf_files:
                raise RuntimeError(f"ОШИБКА: Ни один файл .gguf не найден в папке {search_dir}!")
            model_path = gguf_files[0]
            print(f"[INFO] Автоматически найдена модель: {model_path}")

        # 4. Загрузка LLM в VRAM
        print(f"[INFO] Загрузка LLM из {model_path} в VRAM...")
        llm = Llama(
            model_path=model_path,
            n_ctx=SUMMARY_N_CTX,
            n_gpu_layers=-1,      # Все слои отправляем на GPU
            flash_attn=True,
            chat_format="chatml",
            verbose=False
        )
        print("[INFO] Модель в памяти. Генерация отчета...")


        # 5. Инференс: длинный текст режем на части, иначе llama.cpp
        # обрежет промпт и конспект потеряет конец встречи
        report_text = summarize_long_text(llm, transcript_text, prompt)

        # 6. Сохранение результата в JSON
        result_data = {
            "status": "success",
            "analysis_report": report_text
        }
        with open(local_output, 'w', encoding='utf-8') as f:
            json.dump(result_data, f, ensure_ascii=False, indent=2)

        # 7. Загрузка результата
        print(f"[INFO] Отправка саммари...")
        with open(local_output, 'rb') as fout:
            resp = requests.put(
                output_url,
                data=fout,
                headers={"Content-Type": "application/json"},
                timeout=(10, 300),
            )
            resp.raise_for_status()
        print("[SUCCESS] Суммаризация завершена.")

    finally:
        # ---------- ВЫГРУЗКА ИЗ VRAM И ОЧИСТКА ----------
        print("[INFO] Выгрузка LLM из VRAM...")
        if llm is not None:
            # 1. Закрываем контекст llama (освобождает основную память)
            try:
                llm.close()
            except Exception as e:
                print(f"[WARN] llm.close() failed: {e}")
            # 2. Удаляем объект
            del llm
            # 3. Сборка мусора Python
            gc.collect()
            # 4. Очистка кэша CUDA (на случай, если llama.cpp использовал внутренний аллокатор)
            try:
                import torch
                torch.cuda.empty_cache()
                torch.cuda.synchronize()
            except ImportError:
                pass
            print("[INFO] VRAM успешно освобождена.")

        # Удаление временных файлов
        for f in [local_input, local_output]:
            if os.path.exists(f):
                os.remove(f)

@app.post("/summarize")
async def summarize(request: SummarizeRequest):
    task_id = str(uuid.uuid4())[:8]
    try:
        # Запускаем в отдельном потоке, дожидаясь полного завершения
        await asyncio.to_thread(run_summarization, request.input_url, request.output_url, request.prompt, task_id)
        return {"status": "ok"}
    except Exception as e:
        raise HTTPException(status_code=500, detail=str(e))