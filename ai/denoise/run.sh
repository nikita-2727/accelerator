# для одноразового запуска
#!/bin/bash
echo "Сборка Docker-образа нормализации..."
docker build -t denoise-worker .

echo "Запуск ffmpeg-нормализации..."
docker run --rm -p 8001:8001 \
    -e DENOISE_PORT=8001 \
    denoise-worker
