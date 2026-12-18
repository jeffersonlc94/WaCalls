# syntax=docker/dockerfile:1

# ---- client (React) ----
FROM node:22-alpine AS client
WORKDIR /src/client
COPY client/package.json client/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY client/ ./
RUN npm run build

# ---- server (Go, pure Go: no cgo) ----
FROM golang:1.26-alpine AS server
WORKDIR /src
ENV CGO_ENABLED=0 GOTOOLCHAIN=local
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
ARG VERSION=dev
RUN go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/wacalls ./cmd/server

# ---- runtime ----
FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata && adduser -D -u 10001 wacalls
WORKDIR /app
COPY --from=server /out/wacalls /app/wacalls
COPY --from=client /src/client/dist /app/client/dist
RUN mkdir -p /data && chown wacalls /data
USER wacalls
VOLUME ["/data"]
EXPOSE 8080 40000-40100/udp
ENTRYPOINT ["/app/wacalls", "-addr", ":8080", "-db", "/data/wacalls.db", "-static", "/app/client/dist"]
