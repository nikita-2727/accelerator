#!/bin/sh
set -e

mkdir -p /home/opencode/work /home/opencode/.local/share/opencode

# Креды OpenCode Go импортируются из секрета при старте. Файл готовится
# на машине, где уже выполнен `opencode auth export`, и не коммитится.
if [ -f /run/secrets/opencode-auth.json ]; then
    opencode auth import /run/secrets/opencode-auth.json
else
    echo "[WARN] /run/secrets/opencode-auth.json не найден: будут доступны только бесплатные модели" >&2
fi

exec opencode serve --hostname 0.0.0.0 --port 4096
