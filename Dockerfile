# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM debian:trixie-slim AS tools
ARG TARGETARCH
ARG YTDLP_VERSION=2026.12.12
ARG YTDLP_SHA256_AMD64=37490532c844b62736f0625b355ef7af7f9006ffc7a7fcb51a4a0edd07294367
ARG YTDLP_SHA256_ARM64=e8d0d7891d24b558aa8d99bcd159b0bc9673c07c85c3fb3ba492df8ebae08d16
ARG DENO_VERSION=2.9.10
ARG DENO_SHA256_AMD64=8ce63c0f2940d01c56d01c24669876398f2308ace98791f0648e882e09cb2b63
ARG DENO_SHA256_ARM64=1bd35139f9c0834e9b79d251584109cbe645954262f6378de313dae527d98e2c
RUN apt-get update && apt-get install -y --no-install-recommends curl ca-certificates unzip && rm -rf /var/lib/apt/lists/*
RUN set -eu; mkdir -p /out/yt-dlp /out/bin /out/licenses; \
    case "$TARGETARCH" in \
      amd64) y=yt-dlp_linux ys=$YTDLP_SHA256_AMD64 d=x86_64 ds=$DENO_SHA256_AMD64 ;; \
      arm64) y=yt-dlp_linux_aarch64 ys=$YTDLP_SHA256_ARM64 d=aarch64 ds=$DENO_SHA256_ARM64 ;; \
      *) echo "unsupported architecture $TARGETARCH" >&2; exit 1 ;; esac; \
    curl -fsSL --retry 3 -o /tmp/y.zip "https://github.com/yt-dlp/yt-dlp/releases/download/$YTDLP_VERSION/$y.zip"; \
    curl -fsSL --retry 3 -o /tmp/d.zip "https://github.com/denoland/deno/releases/download/v$DENO_VERSION/deno-$d-unknown-linux-gnu.zip"; \
    echo "$ys  /tmp/y.zip" | sha256sum -c; echo "$ds  /tmp/d.zip" | sha256sum -c; \
    unzip -q /tmp/y.zip -d /out/yt-dlp; mv "/out/yt-dlp/$y" /out/yt-dlp/yt-dlp; echo "$YTDLP_VERSION" > /out/yt-dlp/VERSION; \
    unzip -q /tmp/d.zip -d /out/bin; chmod 755 /out/bin/deno /out/yt-dlp/yt-dlp; \
    curl -fsSL --retry 3 -o /out/licenses/yt-dlp-THIRD_PARTY_LICENSES.txt "https://raw.githubusercontent.com/yt-dlp/yt-dlp/$YTDLP_VERSION/THIRD_PARTY_LICENSES.txt"; \
    curl -fsSL --retry 3 -o /out/licenses/deno-LICENSE.md "https://raw.githubusercontent.com/denoland/deno/v$DENO_VERSION/LICENSE.md"

FROM --platform=$BUILDPLATFORM node:24-trixie-slim AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27-trixie AS build
ARG TARGETOS TARGETARCH VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd cmd
COPY internal internal
COPY web/embed.go web/embed.go
COPY --from=web /src/web/dist web/dist
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /out/vidkomora ./cmd/vidkomora

FROM debian:trixie-slim AS runtime
ARG TARGETARCH
# The VA-API and QSV drivers make a mounted /dev/dri useful.
RUN apt-get update && apt-get install -y --no-install-recommends ffmpeg ca-certificates tini tzdata mesa-va-drivers \
      $([ "$TARGETARCH" = amd64 ] && echo intel-media-va-driver libmfx-gen1.2) \
    && rm -rf /var/lib/apt/lists/*
COPY --from=tools /out/yt-dlp /opt/yt-dlp
COPY --from=tools /out/bin/deno /usr/local/bin/deno
COPY --from=tools /out/licenses /usr/share/licenses/vidkomora

FROM runtime AS final
ARG VERSION=dev
LABEL org.opencontainers.image.title="VidKomora" \
      org.opencontainers.image.description="Self-hosted video downloader with honest quality" \
      org.opencontainers.image.licenses="AGPL-3.0-only AND GPL-3.0-or-later AND GPL-2.0-or-later AND MIT" \
      org.opencontainers.image.version="$VERSION"
COPY --from=build /out/vidkomora /usr/local/bin/vidkomora
COPY LICENSE THIRD_PARTY.md /usr/share/licenses/vidkomora/
RUN mkdir -p /config /downloads /tmp-downloads
VOLUME ["/config", "/downloads", "/tmp-downloads"]
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=10s --start-period=20s CMD ["vidkomora", "healthcheck"]
STOPSIGNAL SIGTERM
# The program starts as root only to apply PUID and PGID, then gives root up.
ENTRYPOINT ["tini", "--", "vidkomora"]
