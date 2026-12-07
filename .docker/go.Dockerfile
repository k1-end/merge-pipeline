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
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/merge-pipeline ./cmd/merge-pipeline

FROM scratch AS web
COPY --from=build /out/merge-pipeline /usr/local/bin/merge-pipeline
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=frontend /web/dist /opt/merge-pipeline/web
ENV MERGE_PIPELINE_WEB_DIST=/opt/merge-pipeline/web
USER 10001:10001
ENTRYPOINT ["/usr/local/bin/merge-pipeline"]
CMD ["web"]

FROM ${GO_RUNTIME_IMAGE} AS worker
ARG GO_DEBIAN_MIRROR=https://deb.debian.org
ARG TARGETARCH
ENV HOME=/home/merge-pipeline
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
RUN sed -i "s|http://deb.debian.org|${GO_DEBIAN_MIRROR}|g" /etc/apt/sources.list.d/debian.sources \
    && apt-get -o Acquire::https::CaInfo=/etc/ssl/certs/ca-certificates.crt -o Acquire::https::Timeout=30 update --error-on=any \
    && apt-get -o Acquire::https::CaInfo=/etc/ssl/certs/ca-certificates.crt -o Acquire::https::Timeout=30 \
        install -y --no-install-recommends ca-certificates curl git \
    && rm -rf /var/lib/apt/lists/*
RUN groupadd --gid 10001 merge-pipeline \
    && useradd --uid 10001 --gid 10001 --create-home --shell /usr/sbin/nologin merge-pipeline \
    && install -d -m 0700 -o 10001 -g 10001 /home/merge-pipeline/repository-cache
# Version and integrity digests are from the corresponding npm release metadata.
RUN set -eu; \
    version=2.4.5; \
    case "$TARGETARCH" in \
      amd64) target=linux-x64-baseline; digest=b099fbd70476b9ef9d6d89e6ca49fcc90f020890a9fb3446400f53d2523974888d283a03e350900b0c705c4a58c7c4e78cba19e32bb278c14d5f145d6def59d8 ;; \
      arm64) target=linux-arm64; digest=16663ccc8c8f7fd0f64ba5dea429993d6c64226e9feca4782608fc0f92765ca5f8247d40fa96f1833143c972ccfa1689389588ba43a0ed7a88457a20d3e86a88 ;; \
      *) echo "Unsupported OpenCode architecture: $TARGETARCH" >&2; exit 1 ;; \
    esac; \
    archive="$(mktemp)"; \
    curl --fail --silent --show-error --location --retry 3 --retry-all-errors --retry-max-time 210 \
        --connect-timeout 15 --max-time 180 -o "$archive" \
        "https://registry.npmjs.org/@opencode/cli-${target}/-/cli-${target}-${version}.tgz"; \
    echo "$digest  $archive" | sha512sum --check; \
    tar -xOzf "$archive" package/bin/opencode > /usr/local/bin/opencode; \
    chmod 0755 /usr/local/bin/opencode; \
    rm "$archive"
COPY --from=build /out/merge-pipeline /usr/local/bin/merge-pipeline
USER 10001:10001
ENTRYPOINT ["/usr/local/bin/merge-pipeline"]
CMD ["worker"]
