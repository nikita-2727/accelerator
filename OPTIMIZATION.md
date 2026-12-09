# OPTIMIZATION

Ветка: `optimization/consumption` (от `fix`).

Цель: уложить весь пайплайн в **4 ГБ VRAM** на VPS, не тащить на хост OpenCode и не хранить локальную 9B-модель.

## 1. Что изменилось по стадиям

| Стадия | Было | Стало | VRAM |
|---|---|---|---:|
| denoise | BS-Roformer, отдельная GPU-модель | ffmpeg-нормализация в mono 16 кГц WAV | 0 |
| diarize | pyannote 3.1 на GPU | pyannote 3.1 на GPU, добавлен `DIARIZE_DEVICE` | ~2–3 ГБ |
| transcribe | Qwen3-ASR-1.7B | faster-whisper `large-v3-turbo`, int8 | ~1.5–2.5 ГБ |
| summarize | локальная Qwen 9B Q6_K | HTTP-запрос в контейнер `opencode` | 0 |

Итого пик VRAM — одна из двух GPU-стадий, потому что у diarize и transcribe `GPUPercent=100` и они идут последовательно. Ориентировочно **2.5–3 ГБ**, остаётся запас под CUDA-контекст.

RAM-квоты уменьшены: denoise 2 ГБ, diarize 4 ГБ, transcribe 3 ГБ, summarize 2 ГБ. Суммарно 11 ГБ, `TOTAL_RAM_GB=12`.

## 2. Denoise

Полноценный denoise убран, потому что на 4 ГБ VRAM он не помещается. Стадия и API остались прежними, меняется только реализация:

```bash
ffmpeg -i input -vn -ac 1 -ar 16000 -c:a pcm_s16le output.wav
```

Плюсы:
- GPU не нужен;
- на выходе лёгкий mono 16 кГц WAV, который удобен и для pyannote, и для Whisper;
- часовой файл занимает ~115 МБ вместо ~600 МБ.

Образ `denoise-worker` теперь на `python:3.12-slim` с ffmpeg, без torch и без модели. Скачивать для него ничего не нужно.

## 3. ASR: faster-whisper

`ai/transcribe` переведён с `qwen-asr` на `faster-whisper`:

- модель по умолчанию: `large-v3-turbo`;
- `ASR_DEVICE=cuda`;
- `ASR_COMPUTE_TYPE=int8_float16`;
- `ASR_LANGUAGE=ru`;
- модель скачивается автоматически entrypoint-ом при первом старте контейнера в volume `asr_models`; до первого запроса она уже готова.

Репозиторий модели: `mobiuslabsgmbh/faster-whisper-large-v3-turbo` (faster-whisper сам подставляет его для имени `large-v3-turbo`).

Предварительно скачать модель, чтобы не ждать на демо:

```bash
docker compose --env-file ../env/.env.prod.optimization run --rm asr-worker \
  python -c "from faster_whisper.utils import download_model; download_model('large-v3-turbo', cache_dir='/models/faster-whisper')"
```

Если качество Whisper на ваших записях окажется хуже, можно попробовать:
- `ASR_MODEL=large-v3` — тяжелее, но качество выше;
- `ASR_MODEL=medium` — легче и быстрее;
- GigaAM-v2 как отдельную интеграцию, но это больше работы.

## 4. Diarization

Остаётся `pyannote/speaker-diarization-3.1`. Модель маленькая, в 4 ГБ VRAM должна влезть. На всякий случай добавлен `DIARIZE_DEVICE`:

- `auto` — CUDA, если есть, иначе CPU;
- `cuda`;
- `cpu` — если на демо не хватит VRAM, диаризация будет медленнее, но пайплайн не встанет.

Модели pyannote скачиваются с Hugging Face. Нужен токен `DIARIZE_HF_TOKEN`, у которого есть доступ к:
- `pyannote/speaker-diarization-3.1`
- `pyannote/segmentation-3.0`
- `pyannote/wespeaker-voxceleb-resnet34-LM`

Прогрев:

```bash
docker compose --env-file ../env/.env.prod.optimization run --rm diarize-worker \
  python -c "import os; from pyannote.audio import Pipeline; Pipeline.from_pretrained('pyannote/speaker-diarization-3.1', use_auth_token=os.environ['HF_TOKEN'])"
```

## 5. Summarize через OpenCode

Локальная LLM и GGUF удалены. `summarize-worker` теперь:

1. скачивает транскрипт из S3;
2. подготавливает текст;
3. создаёт HTTP-сессию в контейнере `opencode`;
4. отправляет промпт;
5. ждёт завершения;
6. забирает ответ и кладёт его в S3.

Схема:

```
summarize-worker ──HTTP Basic──▶ opencode:4096 ──▶ OpenCode Go
```

Контейнер `opencode`:
- публикует порт только на `127.0.0.1`; снаружи доступен только через VPS nginx;
- внутри Docker доступен как `opencode:4096`;
- работает не от root (UID 10001);
- использует агента `meeting-summary` с полным запретом tools;
- хранит сессии в volume `opencode_data`; ключ OpenCode Go приходит из `.env`.

### Модель суммаризации

Модель задаётся в `.env.prod.optimization`:

```dotenv
SUMMARY_MODEL="opencode-go/deepseek-v4.1-flash"
```

Формат: `provider/model`, как в выводе `opencode models`.

Варианты:
- `opencode-go/deepseek-v4.1-flash` — по умолчанию, быстрый и дешёвый;
- `opencode-go/qwen3.8-max` — если нужно максимальное качество;
- `opencode-go/deepseek-v4-pro` — запасной сильный вариант.

Модель не скачивается локально: запрос уходит в OpenCode Go.

### Авторизация OpenCode

Никаких файлов и установки OpenCode на хост: ключ OpenCode Go хранится прямо в `.env` и передаётся контейнеру как `OPENCODE_GO_KEY`.

На машине, где OpenCode Go уже авторизован, достать ключ:

```bash
opencode auth export | python3 -c "import sys,json; print(json.load(sys.stdin)[0]['value']['key'])"
```

Полученную строку положить в `.env.prod.optimization`:

```dotenv
OPENCODE_GO_KEY="..."
```

`entrypoint.sh` контейнера `opencode` при старте собирает из этого ключа JSON, делает `opencode auth import` и запускает `opencode serve`. Импорт выполняется только если в volume `opencode_data` ещё нет OpenCode Go; повторные рестарты ключ не дублируют.

Если ключ нужно заменить, удалить volume:

```bash
docker compose --env-file ../env/.env.prod.optimization rm -f opencode
docker volume rm accelerator_opencode_data
```

Если ключа нет, контейнер запустится, но будут доступны только бесплатные модели, и `SUMMARY_MODEL` может не найтись.

## 6. Переменные окружения

Файлы:
- `backend/.env.example` — шаблон без секретов, закоммичен;
- `backend/.env.prod` — локальный прод-файл с секретами, в `.gitignore`;
- `env/.env.prod` — копия для запуска;
- `env/.env.prod.optimization` — оптимизированный вариант под 4 ГБ.

Ключевые новые переменные:

```dotenv
TOTAL_VRAM_GB="4"
TOTAL_RAM_GB="12"
MAX_UPLOAD_WORKERS="5"
HOST_BIND_IP="127.0.0.1"
FRONTEND_HOST_PORT="8080"
OPENCODE_PORT="4096"

ASR_MODEL="large-v3-turbo"
ASR_DEVICE="cuda"
ASR_COMPUTE_TYPE="int8_float16"
ASR_LANGUAGE="ru"
WARMUP_MODELS="true"

DIARIZE_DEVICE="auto"

OPENCODE_PASSWORD="change-me"
OPENCODE_GO_KEY="change-me"
SUMMARY_MODEL="opencode-go/deepseek-v4.1-flash"
SUMMARY_AGENT="meeting-summary"
SUMMARY_TIMEOUT_SECONDS="1800"
SUMMARY_CHUNK_CHARS="100000"
```

`OPENCODE_PASSWORD` в оптимизированном `.env.prod` уже сгенерирован случайно. Он используется и сервером `opencode`, и `summarize-worker`, и healthcheck. `OPENCODE_GO_KEY` — ключ OpenCode Go из `opencode auth export`; он уже подставлен в оптимизированный env. При смене ключа удалить volume `opencode_data`, иначе старый ключ останется в auth-базе.

`TOTAL_RAM_GB` подстроить под VPS: для 16 ГБ RAM оставить 12–14, для 32 ГБ — 28–30.

## 7. Запуск

```bash
cd backend

# 1. проверить подстановку
docker compose --env-file ../env/.env.prod.optimization config -q

# 2. собрать и поднять
docker compose --env-file ../env/.env.prod.optimization up -d --build

# 3. проверить
docker compose ps
docker compose logs -f opencode summarize-worker denoise-worker asr-worker diarize-worker
```

При первом запуске entrypoint'ы ASR и diarize скачивают модели в `asr_models` и `diarize_models`. Это происходит до старта uvicorn, поэтому `docker compose up` может занять несколько минут; healthcheck ждёт до 300 секунд. Повторные запуски используют volume и проходят быстро.

Проверка OpenCode из контейнера:

```bash
docker compose exec summarize-worker python -c "
import os, requests
url=os.environ['OPENCODE_API_URL']
r=requests.get(url+'/api/info', auth=('opencode', os.environ['OPENCODE_PASSWORD']), timeout=5)
print(r.status_code, r.text[:200])
"
```

Проверка модели:

```bash
docker compose exec opencode opencode models | grep opencode-go
```

## 8. VPS nginx вместо контейнера

Контейнеров `nginx`, `certbot-init`, `certbot-renew` и `reload-nginx` больше нет. Все сервисы публикуются на localhost VPS, а TLS, ACME и маршрутизацию делает nginx на хосте.

Порты по умолчанию:

| Сервис | Порт на VPS |
|---|---:|
| frontend | 8080 |
| app (Go API) | 8000 |
| minio S3 | 9000 |
| minio console | 9001 |
| postgres | 5432 |
| denoise | 8001 |
| diarize | 8002 |
| asr | 8003 |
| summarize | 8004 |
| opencode | 4096 |

Все они биндятся на `HOST_BIND_IP=127.0.0.1`, поэтому снаружи доступны только через nginx.

`backend/nginx.conf.template` — готовый конфиг для хоста:
- 80 — ACME и редирект на HTTPS;
- 443 `stenograph.timkoffy.ru` — frontend `127.0.0.1:8080`, `/api/` — `127.0.0.1:8000`;
- 443 `s3.stenograph.timkoffy.ru` — MinIO `127.0.0.1:9000`;
- `client_max_body_size 4096M` для загрузки аудио и `0` для S3.

Установка на VPS:

```bash
sudo cp backend/nginx.conf.template /etc/nginx/sites-available/stenograph.conf
sudo rm -f /etc/nginx/sites-enabled/default
sudo ln -s /etc/nginx/sites-available/stenograph.conf /etc/nginx/sites-enabled/stenograph.conf
sudo nginx -t
sudo systemctl reload nginx
```

Сертификат выпускается certbot уже на хосте, например:

```bash
sudo certbot certonly --webroot -w /var/www/certbot \
  -d stenograph.timkoffy.ru -d s3.stenograph.timkoffy.ru
```

Если `SIZE_LIMIT_AUDIO_MB` меняется, поправить `client_max_body_size` в скопированном nginx-конфиге.

## 9. Тесты

```bash
cd backend
go test ./...
go vet ./...
python3 -m py_compile ai/denoise/denoise.py ai/diarize/diarize.py ai/transcribe/transcribe.py ai/summarize/summarize.py
```

Добавлены тесты:
- `TestOptimizedStageQuotas` — denoise/summarize не занимают GPU, diarize/transcribe влезают в 4 ГБ, сумма RAM-квот ≤ 12;
- `TestOptimizedProcessingRates` — у всех стадий есть положительная оценка скорости;
- `TestOptimizationEnvTemplate` — в `.env.example` есть все новые переменные.

## 10. Проверка OpenCode

В контейнере `opencode` проверены:
- `GET /api/info` с Basic Auth;
- `POST /api/session` с агентом `meeting-summary` и моделью `opencode-go/deepseek-v4.1-flash`;
- `POST /api/session/{id}/prompt`;
- `POST /api/experimental/session/{id}/wait`;
- `GET /api/session/{id}/message?type=assistant`;
- `DELETE /api/session/{id}`.

Важно: `SUMMARY_WORKDIR` указывает на `/home/opencode`, а не на пустой `/home/opencode/work`. Для пустого каталога API может вернуть пустой список моделей; в домашнем каталоге конфиг и auth видны корректно.

## 11. Ограничения

- OpenCode HTTP API помечен экспериментальным. В образе зафиксирована версия 2.5.0; при обновлении проверить `/api/session`, `/api/session/{id}/prompt`, `/api/experimental/session/{id}/wait`.
- `summarize-worker` зависит от доступности `opencode` по сети; healthcheck `/ready` пингует `/api/info`.
- Агент без tools обязателен: транскрипт — недоверенный текст.
- Если на 4 ГБ не хватит диаризации, поставить `DIARIZE_DEVICE=cpu` — медленнее, но без OOM.
- Denoise больше не удаляет шум, а только нормализует звук. Для демо это осознанный компромисс.
- Сессии OpenCode удаляются после каждого запроса, но БД может расти; при необходимости чистить volume `opencode_data`.
