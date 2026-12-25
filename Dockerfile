# --- Build ---
FROM golang:1.27-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/media ./cmd/media

# --- Run ---
FROM alpine:3.25@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e
COPY --from=builder /out/media /usr/local/bin/media
# Templates, translations, theme and player files and migrations are built
# into the binary, so nothing else is copied. Compose overrides the user with
# the host user, so files in the media folder belong to them; this default
# only keeps a plain `docker run` from running as root.
USER 1000:1000
EXPOSE 8080
CMD ["media"]
