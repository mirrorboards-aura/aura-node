FROM ubuntu:noble
LABEL "org.opencontainers.image.source"="https://github.com/mirrorboards-aura/aura-node"

RUN \
    apt update \
 && apt install -y \
        curl \
 && apt-get clean \
 && rm -rf /var/lib/apt/lists/\* /tmp/\* /var/tmp/*

COPY ./aura /bin/

EXPOSE 26656 26657 26658
