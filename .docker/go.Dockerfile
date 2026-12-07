ARG GO_BUILDER_IMAGE=golang:1.26.4-alpine
ARG GO_RUNTIME_IMAGE=debian:trixie-slim

FROM node:24-alpine AS frontend
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/index.html web/vite.config.js ./
COPY web/src ./src
RUN npm run build

FROM ${GO_BUILDER_IMAGE} AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -o /out/merge-pipeline ./cmd/merge-pipeline

FROM ${GO_RUNTIME_IMAGE} AS runtime
ENV HOME=/home/merge-pipeline
RUN groupadd --gid 10001 merge-pipeline \
    && useradd --uid 10001 --gid 10001 --create-home --shell /usr/sbin/nologin merge-pipeline
COPY --from=build /out/merge-pipeline /usr/local/bin/merge-pipeline
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
ENTRYPOINT ["/usr/local/bin/merge-pipeline"]

FROM runtime AS web
COPY --from=frontend /web/dist /opt/merge-pipeline/web
ENV MERGE_PIPELINE_WEB_DIST=/opt/merge-pipeline/web
USER 10001:10001
CMD ["web"]

FROM runtime AS worker
ARG OPENCODE_VERSION=2.4.5
ARG GO_DEBIAN_MIRROR=https://deb.debian.org
RUN sed -i "s|http://deb.debian.org|${GO_DEBIAN_MIRROR}|g" /etc/apt/sources.list.d/debian.sources \
    && apt-get -o Acquire::https::CaInfo=/etc/ssl/certs/ca-certificates.crt -o Acquire::https::Timeout=30 update --error-on=any \
    && apt-get -o Acquire::https::CaInfo=/etc/ssl/certs/ca-certificates.crt -o Acquire::https::Timeout=30 \
        install -y --no-install-recommends ca-certificates curl git \
    && rm -rf /var/lib/apt/lists/*
RUN install -d -m 0700 -o 10001 -g 10001 /home/merge-pipeline/repository-cache
RUN install_home="$(mktemp -d)" \
    && curl -fsSLo "$install_home/install-opencode" --max-time 30 https://opencode.ai/v2/install \
    && HOME="$install_home" bash "$install_home/install-opencode" --version "${OPENCODE_VERSION}" --no-modify-path \
    && install -m 755 "$install_home/.opencode/bin/opencode" /usr/local/bin/opencode \
    && rm -rf "$install_home"
USER 10001:10001
CMD ["worker"]
