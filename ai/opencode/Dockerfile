FROM debian:bookworm-slim

ENV DEBIAN_FRONTEND=noninteractive

ARG OPENCODE_VERSION=2.5.0

RUN apt-get update && apt-get install -y --no-install-recommends \
    bash \
    ca-certificates \
    curl \
    git \
    tar \
    && rm -rf /var/lib/apt/lists/*

# Ставим именно OpenCode 2: /install отдаёт первую версию, /v2/install — вторую.
RUN curl -fsSL https://opencode.ai/v2/install | bash -s -- \
        --version "${OPENCODE_VERSION}" --no-modify-path \
    && cp /root/.opencode/bin/opencode /usr/local/bin/opencode \
    && chmod 755 /usr/local/bin/opencode

RUN useradd --create-home --uid 10001 opencode

COPY config/opencode.json /home/opencode/.config/opencode/opencode.json
COPY agents/ /home/opencode/.config/opencode/agents/
COPY entrypoint.sh /usr/local/bin/opencode-entrypoint

RUN chmod +x /usr/local/bin/opencode-entrypoint \
    && mkdir -p /home/opencode/work /home/opencode/.local/share/opencode \
    && chown -R opencode:opencode /home/opencode

USER opencode
ENV HOME=/home/opencode

WORKDIR /home/opencode/work
EXPOSE 4096

ENTRYPOINT ["/usr/local/bin/opencode-entrypoint"]
