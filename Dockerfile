# syntax=docker/dockerfile:1

FROM node:20-bookworm-slim AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.24-bookworm AS gobuild
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/harnessd ./cmd/harnessd \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/harnessctl ./cmd/harnessctl \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/harness-tsec ./cmd/harness-tsec \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/harness-worker ./cmd/harness-worker

FROM debian:bookworm-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates \
 && rm -rf /var/lib/apt/lists/* \
 && groupadd --gid 10001 harness \
 && useradd --uid 10001 --gid 10001 --create-home --home-dir /home/harness harness \
 && mkdir -p /app /data \
 && chown -R 10001:10001 /app /data

COPY --from=gobuild /out/harnessd /out/harnessctl /out/harness-tsec /out/harness-worker /usr/local/bin/
COPY --from=web /src/web/dist /app/web/dist

WORKDIR /app
USER 10001:10001
VOLUME ["/data"]
EXPOSE 8080

ENTRYPOINT ["/usr/local/bin/harnessd"]
CMD ["--db", "/data/platform-v6.db", "--addr", "0.0.0.0:8080", "--token-file", "/data/tokens.json", "--web", "/app/web/dist"]
