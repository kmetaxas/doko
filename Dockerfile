# syntax=docker/dockerfile:1
#
# Doko container image.
#
# Multi-stage build: the Go binary is compiled statically (CGO_ENABLED=0, see
# the Makefile and AGENTS.md), while the runtime stage is glibc-based
# (debian:12-slim) because doko OCR execs `tesseract` and `pdftoppm` as
# subprocesses and those are dynamically linked (see helm/doko/values.yaml).
#
# The binary embeds the Web UI and the SQL migrations, so no extra assets are
# copied into the image. Configuration is expected at /etc/doko/doko.yaml
# (mount or render it, as the Helm chart does) and `server.listen` must be
# 0.0.0.0:<port> inside the container.

ARG GO_VERSION=1.26
ARG DEBIAN_VERSION=12-slim

# ---------------------------------------------------------------- build stage
FROM golang:${GO_VERSION} AS build

ARG VERSION=0.1.0-dev

WORKDIR /src

# Cache module downloads: copy manifests first.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

# Mirrors the Makefile build target: static, reproducible, no CGO.
RUN CGO_ENABLED=0 go build \
    -trimpath \
    -ldflags="-s -w -X github.com/kmetaxas/doko/internal/transport/cli.version=${VERSION}" \
    -o /out/doko \
    ./cmd/doko

# -------------------------------------------------------------- runtime stage
FROM debian:${DEBIAN_VERSION}

# OCR tooling doko execs at runtime:
#   - tesseract-ocr        the OCR engine itself
#   - poppler-utils        pdftoppm (rasterize PDF pages for OCR) and
#                         pdftotext (embedded text-layer inspection)
#   - tesseract-ocr-*     language data matching ocr.languages in doko.yaml
#                         (eng, deu, fra, ell; add more as needed)
# curl is only used by the container HEALTHCHECK.
RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        ca-certificates \
        curl \
        poppler-utils \
        tesseract-ocr \
        tesseract-ocr-eng \
        tesseract-ocr-deu \
        tesseract-ocr-fra \
        tesseract-ocr-ell \
    && rm -rf /var/lib/apt/lists/*

# Non-root runtime user. UID/GID 1000 matches the fsGroup suggestion in the
# Helm chart so PVCs are writable in Kubernetes too.
RUN groupadd --gid 1000 doko \
    && useradd --uid 1000 --gid 1000 --create-home --home-dir /var/lib/doko doko

COPY --from=build /out/doko /usr/local/bin/doko

# Default data root (config storage.root); make it a mount point.
RUN mkdir -p /var/lib/doko/data /etc/doko && chown -R doko:doko /var/lib/doko /etc/doko
VOLUME /var/lib/doko

ENV TESSDATA_PREFIX=/usr/share/tesseract-ocr/5/tessdata

EXPOSE 8080
USER doko:doko

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD curl -fsS http://localhost:8080/healthz || exit 1

ENTRYPOINT ["doko"]
CMD ["serve", "--config", "/etc/doko/doko.yaml"]
