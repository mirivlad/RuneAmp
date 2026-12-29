FROM node:22-trixie-slim AS web
WORKDIR /src
COPY web/package*.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build
FROM golang:1.26-trixie AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/runeamp ./cmd/runeamp
FROM golang:1.26-trixie AS archive
RUN apt-get update && apt-get install -y --no-install-recommends libarchive-dev && rm -rf /var/lib/apt/lists/*
COPY third_party/archive/read.c /src/read.c
RUN gcc -O2 -Wall -Wextra /src/read.c -larchive -o /runeamp-archive-reader
FROM debian:trixie-slim
RUN apt-get update && apt-get install -y --no-install-recommends ffmpeg ca-certificates libarchive13t64 && rm -rf /var/lib/apt/lists/* \
 && groupadd -g 10001 runeamp && useradd -u 10001 -g 10001 -M -s /usr/sbin/nologin runeamp \
 && mkdir -p /data /uploads /music /app/web && chown -R 10001:10001 /data /uploads
COPY --from=build /out/runeamp /usr/local/bin/runeamp
COPY --from=archive /runeamp-archive-reader /usr/local/bin/runeamp-archive-reader
COPY --from=web /src/dist /app/web
COPY LICENSE /app/LICENSE
COPY third_party/captcha/LICENSE /app/LICENSE-captcha
COPY third_party/x-net/LICENSE /app/LICENSE-x-net
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/runeamp"]
