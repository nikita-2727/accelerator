import os
import json
import uuid
import asyncio
import requests
from fastapi import FastAPI, HTTPException
from pydantic import BaseModel
from contextlib import asynccontextmanager


# Суммаризация больше не грузит локальную LLM. Отправляем запрос в отдельный
# контейнер opencode по HTTP, он уже ходит в OpenCode Go. GPU не используется.
OPENCODE_API_URL = os.getenv("OPENCODE_API_URL", "http://opencode:4096").rstrip("/")
OPENCODE_PASSWORD = os.getenv("OPENCODE_PASSWORD", "")
SUMMARY_AGENT = os.getenv("SUMMARY_AGENT", "meeting-summary")
SUMMARY_MODEL = os.getenv("SUMMARY_MODEL", "opencode-go/deepseek-v4.1-flash")
SUMMARY_WORKDIR = os.getenv("SUMMARY_WORKDIR", "/home/opencode")
SUMMARY_TIMEOUT_SECONDS = int(os.getenv("SUMMARY_TIMEOUT_SECONDS", "1800"))
SUMMARY_CHUNK_CHARS = int(os.getenv("SUMMARY_CHUNK_CHARS", "100000"))
SUMMARY_CHUNK_OVERLAP = int(os.getenv("SUMMARY_CHUNK_OVERLAP", "2000"))

CHUNK_PROMPT = (
    "Ниже часть стенограммы встречи. Кратко выпиши все факты, решения, задачи, "
    "имена, сроки и договорённости. Ничего не придумывай и не теряй детали."
)


@asynccontextmanager
async def lifespan(app: FastAPI):
    print(
        f"[INFO] Сервер саммаризации запущен. opencode={OPENCODE_API_URL}, "
        f"model={SUMMARY_MODEL}, agent={SUMMARY_AGENT}"
    )
    yield

app = FastAPI(lifespan=lifespan)


class SummarizeRequest(BaseModel):
    input_url: str   # Presigned GET на JSON стенограммы
    prompt: str      # Системный промпт (инструкция для LLM)
    output_url: str  # Presigned PUT для итогового JSON-отчёта


def parse_model_ref(ref: str) -> tuple[str, str]:
    """opencode-go/deepseek-v4.1-flash -> (opencode-go, deepseek-v4.1-flash)."""
    if "/" not in ref:
        raise RuntimeError(
            f"SUMMARY_MODEL должен быть в формате provider/model, получено: {ref}"
        )
    provider, model_id = ref.split("/", 1)
    if not provider or not model_id:
        raise RuntimeError(f"Некорректный SUMMARY_MODEL: {ref}")
    return provider, model_id


def split_text(text: str, max_chars: int, overlap: int) -> list[str]:
    """Режет текст на перекрывающиеся куски, чтобы не потерять стыки."""
    if len(text) <= max_chars:
        return [text]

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


def prepare_transcript(json_filepath: str) -> str:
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


class OpenCodeClient:
    """Минимальный HTTP-клиент к opencode serve с Basic Auth."""

    def __init__(self) -> None:
        if not OPENCODE_PASSWORD:
            raise RuntimeError("OPENCODE_PASSWORD не задан")
        self.session = requests.Session()
        self.session.auth = ("opencode", OPENCODE_PASSWORD)

    def close(self) -> None:
        self.session.close()

    def _request(self, method: str, path: str, timeout: tuple[int, int] = (10, 60), **kwargs):
        response = self.session.request(
            method,
            f"{OPENCODE_API_URL}{path}",
            timeout=timeout,
            **kwargs,
        )
        response.raise_for_status()
        return response

    def create_session(self, title: str) -> str:
        provider, model_id = parse_model_ref(SUMMARY_MODEL)
        response = self._request(
            "POST",
            "/api/session",
            json={
                "title": title,
                "agent": SUMMARY_AGENT,
                "model": {"providerID": provider, "id": model_id},
                "location": {"directory": SUMMARY_WORKDIR},
            },
        )
        return response.json()["data"]["id"]

    def prompt(self, session_id: str, text: str) -> None:
        self._request(
            "POST",
            f"/api/session/{session_id}/prompt",
            json={"text": text},
        )

    def wait(self, session_id: str) -> None:
        # Этот запрос блокируется, пока агент не закончит. Отдельный таймаут,
        # потому что генерация конспекта может идти несколько минут.
        self._request(
            "POST",
            f"/api/experimental/session/{session_id}/wait",
            timeout=(10, SUMMARY_TIMEOUT_SECONDS),
        )

    def assistant_text(self, session_id: str) -> str:
        response = self._request(
            "GET",
            f"/api/session/{session_id}/message",
            params={"type": "assistant", "order": "desc", "limit": "1"},
        )
        data = response.json().get("data", [])
        if not data:
            return ""
        parts = []
        for item in data[0].get("content", []):
            if item.get("type") == "text":
                parts.append(item.get("text", ""))
        return "\n".join(part for part in parts if part.strip()).strip()

    def delete(self, session_id: str) -> None:
        try:
            self._request("DELETE", f"/api/session/{session_id}", timeout=(5, 30))
        except Exception as e:
            print(f"[WARN] Не удалось удалить сессию {session_id}: {e}")

    def interrupt(self, session_id: str) -> None:
        try:
            self._request("POST", f"/api/session/{session_id}/interrupt", timeout=(5, 30))
        except Exception as e:
            print(f"[WARN] Не удалось прервать сессию {session_id}: {e}")

    def run(self, text: str, title: str) -> str:
        session_id = self.create_session(title)
        try:
            self.prompt(session_id, text)
            self.wait(session_id)
            result = self.assistant_text(session_id)
            if not result:
                raise RuntimeError("opencode вернул пустой ответ")
            return result
        except requests.exceptions.Timeout:
            self.interrupt(session_id)
            raise RuntimeError("opencode не успел ответить за отведённый таймаут")
        finally:
            self.delete(session_id)


def summarize_text(client: OpenCodeClient, transcript_text: str, final_prompt: str) -> str:
    chunks = split_text(transcript_text, SUMMARY_CHUNK_CHARS, SUMMARY_CHUNK_OVERLAP)
    if len(chunks) == 1:
        return client.run(
            f"{final_prompt}\n\nТранскрипт встречи:\n{transcript_text}",
            "meeting-summary",
        )

    partials = []
    for i, chunk in enumerate(chunks, 1):
        print(f"[INFO] Суммаризация части {i}/{len(chunks)} через opencode")
        partials.append(
            client.run(f"{CHUNK_PROMPT}\n\nЧасть {i}:\n{chunk}", f"meeting-summary-part-{i}")
        )

    combined = "\n\n".join(partials)
    # Если частичные конспекты всё ещё огромные, сжимаем их ещё раз
    for _ in range(2):
        if len(combined) <= SUMMARY_CHUNK_CHARS:
            break
        reduce_chunks = split_text(combined, SUMMARY_CHUNK_CHARS, SUMMARY_CHUNK_OVERLAP)
        reduced = []
        for i, chunk in enumerate(reduce_chunks, 1):
            reduced.append(
                client.run(f"{CHUNK_PROMPT}\n\nЧасть {i}:\n{chunk}", f"meeting-summary-reduce-{i}")
            )
        combined = "\n\n".join(reduced)

    return client.run(
        f"{final_prompt}\n\nНиже конспекты частей встречи. Собери единый итоговый отчёт:\n\n{combined}",
        "meeting-summary",
    )


@app.get("/ready")
def check_ready():
    # Проверяем, что opencode действительно отвечает: иначе summarize
    # будет принимать задачи и падать на первой же.
    if not OPENCODE_PASSWORD:
        raise HTTPException(status_code=503, detail="OPENCODE_PASSWORD не задан")
    try:
        requests.get(
            f"{OPENCODE_API_URL}/api/info",
            auth=("opencode", OPENCODE_PASSWORD),
            timeout=3,
        ).raise_for_status()
    except Exception as e:
        raise HTTPException(status_code=503, detail=f"opencode недоступен: {e}")
    return {"status": "ready"}


def run_summarization(input_url: str, output_url: str, prompt: str, task_id: str):
    local_input = f"/tmp/{task_id}_transcript.json"
    local_output = f"/tmp/{task_id}_summary.json"

    try:
        # 1. Скачиваем стенограмму
        print(f"[INFO] Скачивание стенограммы {input_url}")
        r = requests.get(input_url, stream=True, timeout=(10, 300))
        r.raise_for_status()
        with open(local_input, 'wb') as f:
            for chunk in r.iter_content(chunk_size=8192):
                f.write(chunk)

        transcript_text = prepare_transcript(local_input)
        print(f"[INFO] Транскрипт подготовлен, символов: {len(transcript_text)}")

        # 2. Отправляем в opencode и получаем конспект
        client = OpenCodeClient()
        try:
            report_text = summarize_text(client, transcript_text, prompt)
        finally:
            client.close()

        # 3. Сохранение и загрузка результата
        result_data = {
            "status": "success",
            "analysis_report": report_text,
        }
        with open(local_output, 'w', encoding='utf-8') as f:
            json.dump(result_data, f, ensure_ascii=False, indent=2)

        print("[INFO] Отправка саммари в хранилище...")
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
        for f in [local_input, local_output]:
            if os.path.exists(f):
                os.remove(f)


@app.post("/summarize")
async def summarize(request: SummarizeRequest):
    task_id = str(uuid.uuid4())[:8]
    try:
        await asyncio.to_thread(
            run_summarization,
            request.input_url,
            request.output_url,
            request.prompt,
            task_id,
        )
        return {"status": "ok"}
    except Exception as e:
        raise HTTPException(status_code=500, detail=str(e))
