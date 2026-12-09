#!/bin/sh
set -e

mkdir -p /home/opencode/work /home/opencode/.local/share/opencode

# Ключ OpenCode Go приходит из .env и импортируется при первом старте.
# Так на хосте не нужен ни opencode, ни файл с кредами.
if [ -n "${OPENCODE_GO_KEY}" ]; then
    if ! opencode auth list 2>/dev/null | grep -q "OpenCode Go"; then
        KEY_ESCAPED=$(printf '%s' "${OPENCODE_GO_KEY}" | sed 's/\\/\\\\/g; s/"/\\"/g')
        cat > /tmp/opencode-auth.json <<EOF
[
  {
    "id": "cred_env_opencode_go",
    "integrationID": "opencode-go",
    "label": "OpenCode Go",
    "active": true,
    "value": {"type": "key", "key": "${KEY_ESCAPED}"}
  }
]
EOF
        opencode auth import /tmp/opencode-auth.json
        rm -f /tmp/opencode-auth.json
    fi
else
    echo "[WARN] OPENCODE_GO_KEY не задан: будут доступны только бесплатные модели" >&2
fi

exec opencode serve --hostname 0.0.0.0 --port 4096
