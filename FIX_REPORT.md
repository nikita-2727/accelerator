# FIX_REPORT

Ветки:
- backend: `fix` (от `production`)
- frontend: `fix` (от `main`)

Ветки не пушились. Все изменения разбиты на отдельные коммиты, тесты проходят.

## 1. Что было с длинным аудио

Старый баг с обрезанием, скорее всего, уже был исправлен до этой работы: раньше длительность считали кастомные парсеры прямо по потоку, который потом уходил в S3, и поток оказывался уже прочитанным. Сейчас файл сначала целиком пишется в `tmpFile`, `ffprobe` читает его по пути, затем `Seek(0)` и `PutObject(..., written)`.

Но остались length-dependent места, которые давали похожие симптомы:

- `denoise` писал результат в `/dev/shm`, а в Docker это по умолчанию 64 МБ. Длинный WAV не влезал, denoise падал, `denoised.wav` не появлялся в S3. Теперь по умолчанию `/tmp`, путь настраивается через `DENOISE_OUTPUT_DIR`.
- `summarize` имел `n_ctx=16384` без чанкинга. Длинная стенограмма обрезалась llama.cpp или роняла запрос. Теперь map-reduce: текст режется на перекрывающиеся части, каждая суммируется, потом собирается итог.
- фоновая загрузка в S3 имела таймаут 30 минут, а статус после ошибки обновлялся уже отменённым контекстом. Задача навсегда оставалась в `processing_upload`. Теперь статус обновляется отдельным контекстом, таймаут по умолчанию 120 минут.
- `transcribe` молча проглатывал ошибки ASR. Теперь ошибки считаются, и если не распознан ни один чанк — задача падает, а не отдаёт пустую стенограмму.
- лимит 4096 МБ на файл и лимиты nginx остаются. Если провайдер VPS режет тело запроса раньше, длинные файлы нужно грузить напрямую в S3 по presigned URL.

## 2. Коммиты backend

1. `fix(tasks): correct diarize quota and refresh result links`
   - ключ квоты диаризации `pending_diarize` → `processing_diarize`;
   - защита от деления на ноль в оценке времени;
   - ссылки на transcript/summary пересобираются при каждом чтении задачи, поэтому старые задачи больше не открываются с пустым результатом.

2. `fix(pipeline): retry worker calls and recover interrupted tasks`
   - общий HTTP-клиент с таймаутом и контекстом;
   - ретраи сетевых ошибок и 5xx (`AI_WORKERS_MAX_ATTEMPTS`);
   - recover внутри обработки одной задачи;
   - возврат задачи в pending при отмене контекста;
   - `result_json` и `done` одной SQL-операцией;
   - восстановление `processing_*` при старте;
   - fail-fast при недоступных MinIO/PostgreSQL;
   - таймаут S3-загрузки 120 минут по умолчанию.

3. `fix(upload): harden background upload and audio detection`
   - отдельный контекст для обновления статуса после S3;
   - `DetectAudioMIME`: поддержка MP3 `0xFFF3` и M4A, которые раньше отваливались.

4. `fix(storage): respect public URL scheme for presigned links`
   - публичный MinIO-клиент больше не форсирует https;
   - схема берётся из `PRESIGNED_PUBLIC_HOST_NAME`.

5. `fix(deploy): make compose startup and nginx tls coherent`
   - healthcheck MinIO, ожидание healthy AI-воркеров;
   - `shm_size` и `/tmp` для denoise;
   - убраны наружу порты postgres и app;
   - nginx: 80 для ACME, 443 с сертификатами certbot;
   - certbot: `--non-interactive`, автоперезапуск renew;
   - s3 на 443 сохраняет Host для presigned-подписи.

6. `chore(env): add safe environment template and prod overlay`
   - `.env.example` без секретов;
   - `.env.prod` с реальными паролями и доменами `stenograph.timkoffy.ru` / `s3.stenograph.timkoffy.ru` создан локально и добавлен в `.gitignore`.

7. `fix(ai): handle long audio and add worker healthchecks`
   - denoise: `/tmp` по умолчанию;
   - summarize: чанкинг, env для `n_ctx`/`max_tokens`, поиск `.gguf`;
   - transcribe: учёт ошибок ASR;
   - Content-Type при PUT в MinIO;
   - таймауты requests;
   - HEALTHCHECK в Dockerfile, исправлен CMD summarize.

8–12. Тесты:
   - `test(config): cover stage quotas, object keys and task statuses`
   - `test(tools): cover audio detection, prompts and ffprobe duration`
   - `test(auth): cover password hashing and jwt round-trip`
   - `test(tasks): cover upload dto and uuid path validation`
   - `test(worker): cover resource manager acquire and cancel`

13. `chore(git): ignore python caches`
   - `__pycache__/` и `*.pyc` не попадают в git.

14. `fix(deploy): use modern nginx http2 directive`
   - `listen ... http2` заменён на отдельную директиву `http2 on`, чтобы nginx не сыпал warning при старте.

15. `fix(deploy): switch nginx and certbot to stenograph.timkoffy.ru`
   - основной домен `stenograph.timkoffy.ru`, MinIO — `s3.stenograph.timkoffy.ru`;
   - TLS полностью на nginx: 80 для ACME, 443 для сайта и s3, 8080 убран;
   - certbot выпускает сертификат на оба домена, путь самоподписанного сертификата обновлён.

## 3. Коммит frontend

`fix(deploy): use pnpm lockfile when building frontend image`

Dockerfile теперь копирует `pnpm-lock.yaml` и использует `--frozen-lockfile`, иначе сборка могла поставить другие версии зависимостей.

## 4. Тесты

Запуск:

```bash
cd backend
go test ./...
go vet ./...
```

Покрыто:
- ключи MinIO и конфиг стадий (включая квоту диаризации);
- жизненный цикл статусов задачи;
- определение MP3/M4A/WAV/AAC/FLAC;
- валидация additional_prompt и сборка промпта;
- ffprobe на сгенерированном WAV (скипается, если ffprobe нет);
- bcrypt, JWT access/refresh, хеш токена;
- DTO загрузки и UUID-валидация;
- resource manager: acquire/release и отмена контекста.

## 5. Развёртывание

```bash
cd backend

# 1. окружение
cp ../env/.env.prod .env
# или: docker compose --env-file ../env/.env.prod ...

# 2. модель summarize
mkdir -p ai/summarize/models
# положить Qwen3.5-9B-Uncensored-HauhauCS-Aggressive-Q6_K.gguf
# в ai/summarize/models/

# 3. проверка подстановки переменных
docker compose --env-file ../env/.env.prod config

# 4. сборка и запуск
docker compose --env-file ../env/.env.prod up -d --build

# 5. статусы
docker compose ps
docker compose logs -f app nginx denoise-worker diarize-worker asr-worker summarize-worker
```

Перед демо:
1. Открыть `/setup`, создать креатора, группу и шаблон.
2. Прогнать короткий файл, затем 20 минут, затем 1–1.5 часа.
3. Проверить, что размер объекта в MinIO совпадает с исходником, `ffprobe` показывает ту же длительность, конец конспекта не обрезан.
4. Проверить аудио в браузере и скачивание summary/transcript. Ссылки теперь пересобираются при каждом чтении задачи.
5. Убедиться, что `DIARIZE_HF_TOKEN` валиден и модели diarize/ASR уже скачаны в volumes. Иначе первый запрос на демо будет долгим или упадёт.
6. TLS полностью на nginx: 80-й порт нужен для ACME, 443-й — для сайта и s3. Сертификаты выпускает certbot.

Важно: `certbot-init` при каждом `docker compose up` удаляет и заново выпускает сертификаты. Не перезапускайте compose много раз подряд — упрётесь в rate limit Let's Encrypt. Для демо лучше один запуск.

## 6. Что осталось за рамками

- Файл GGUF для summarize не лежит в репозитории; его нужно положить на сервер.
- `tasks.user_id`, `groups.owner_id/created_by`, `patterns.created_by` не имеют `ON DELETE`. Удаление пользователя/шаблона, на которые ссылаются задачи, может упасть по FK. Для демо лучше не чистить такие сущности.
- Удаление задачи/группы не удаляет объекты из S3. Диск будет расти.
- Провайдер VPS может иметь свой лимит на тело запроса. Если длинные файлы не доходят до backend — грузить напрямую в S3.
- `MINIO_BROWSER_CORS` в compose — не документированная переменная MinIO; работает `MINIO_API_CORS_ALLOW_ORIGIN`.
- Скачивание аудио на фронте тянет весь файл в blob; для очень длинных записей это память браузера.
