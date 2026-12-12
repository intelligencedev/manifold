FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends chromium chromium-sandbox nodejs ca-certificates && useradd -m probe
USER probe
WORKDIR /home/probe
