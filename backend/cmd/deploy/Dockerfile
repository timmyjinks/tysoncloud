FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
RUN CGO_ENABLED=0 go build -trimpath \
    github.com/cloudnative-pg/cloudnative-pg/api/v1 \
    github.com/jackc/pgx/v5/pgxpool \
    sigs.k8s.io/gateway-api/pkg/client/clientset/versioned
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/deploy ./cmd/registry-cleanup

FROM debian:bookworm-slim AS tools
ARG RAILPACK_VERSION=0.40.1
ARG RAILPACK_SHA256=2842de93e68713af9037e0bc0a398d7da78f3b96aa4804303a638db2bc69bd30
ADD --checksum=sha256:${RAILPACK_SHA256} \
    https://github.com/railwayapp/railpack/releases/download/v${RAILPACK_VERSION}/railpack-v${RAILPACK_VERSION}-x86_64-unknown-linux-musl.tar.gz \
    /tmp/railpack.tar.gz
RUN tar -xzf /tmp/railpack.tar.gz -C /usr/local/bin railpack

FROM debian:bookworm-slim
RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        ca-certificates \
        git \
    && rm -rf /var/lib/apt/lists/*
RUN groupadd -r appuser && useradd -r -m -g appuser appuser
COPY --from=tools /usr/local/bin/railpack /usr/local/bin/railpack
COPY --from=moby/buildkit:v0.35.2@sha256:806a47f64ca083ba5729962932a9a5221cce2caf09948e20e671161835091f0c /usr/bin/buildctl /usr/local/bin/buildctl
COPY --from=build /out/deploy /out/registry-cleanup /usr/local/bin/
USER appuser
EXPOSE 8080
ENTRYPOINT ["deploy"]
