FROM golang:1.26-bookworm AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/taog ./cmd/server

FROM debian:bookworm-slim

RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates \
    curl \
    ffmpeg \
    tesseract-ocr \
    poppler-utils \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd --gid 1000 taog \
    && useradd --uid 1000 --gid 1000 --create-home --shell /usr/sbin/nologin taog \
    && mkdir -p /data/thumbs /data/quarantine \
    && chown -R taog:taog /data

COPY --from=builder /out/taog /usr/local/bin/taog

USER taog
WORKDIR /data
EXPOSE 8115

ENTRYPOINT ["/usr/local/bin/taog"]
