# --- Build ---
FROM golang:1.27-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/media ./cmd/media

# --- Run ---
FROM alpine:3.25@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc
COPY --from=builder /out/media /usr/local/bin/media
# Templates, translations, theme and player files and migrations are built
# into the binary, so nothing else is copied. Compose overrides the user with
# the host user, so files in the media folder belong to them; this default
# only keeps a plain `docker run` from running as root.
USER 1000:1000
EXPOSE 8080
CMD ["media"]
