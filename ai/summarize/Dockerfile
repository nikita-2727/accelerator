FROM python:3.12-slim

ENV DEBIAN_FRONTEND=noninteractive
ENV PYTHONUNBUFFERED=1

RUN apt-get update && apt-get install -y --no-install-recommends \
    curl \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app

COPY requirements.txt .
RUN pip install --no-cache-dir -r requirements.txt

COPY . .

HEALTHCHECK --interval=30s --timeout=5s --start-period=30s \
    CMD curl -f http://localhost:8004/ready || exit 1

# shell-форма нужна, чтобы ${SUMMARY_PORT} реально подставился из окружения:
# exec-форма не раскрывает переменные
CMD uvicorn summarize:app --host 0.0.0.0 --port ${SUMMARY_PORT}
