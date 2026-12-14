# The server, Chromium and the screen the local browser is shown on, in one
# image. Everything that belongs to one owner is in the volume at /data and
# in the environment.

# The binary. CGO is off: SQLite comes from modernc.org/sqlite, which is Go,
# so the binary is one static file.
FROM docker.io/library/golang:1.27-trixie AS build
WORKDIR /src

# The modules are copied first so a source change does not download them again.
COPY go.mod go.sum ./
RUN go mod download

COPY . .
ARG COMMIT=dev
ENV CGO_ENABLED=0 GOFLAGS=-trimpath
RUN go build -ldflags "-s -w -X main.commit=${COMMIT}" -o /out/errata-agent ./cmd/errata-agent

# The runtime. Chromium runs with a window on Xvfb, as it does outside a
# container (internal/browser/local.go).
FROM docker.io/library/debian:trixie-slim AS runtime

# apt drops to the user `_apt`. A rootless build with one uid cannot, and
# sets this to `root`. The file it writes is deleted in the same layer.
ARG APT_SANDBOX_USER=_apt
ARG PLAYWRIGHT_VERSION=1.56.0

ENV DEBIAN_FRONTEND=noninteractive \
    PLAYWRIGHT_BROWSERS_PATH=/opt/playwright

# Chromium's libraries and fonts, Xvfb, the live view (x11vnc, websockify,
# noVNC), npx for the browser driver, git for the memory tree, bubblewrap for
# the memory writer's shell, poppler for PDFs, the CA store and zoneinfo.
RUN printf 'APT::Sandbox::User "%s";\n' "$APT_SANDBOX_USER" > /etc/apt/apt.conf.d/00errata-sandbox \
 && apt-get update -qq \
 && apt-get install -y -qq --no-install-recommends \
      ca-certificates tzdata xvfb x11vnc websockify novnc \
      fonts-noto-core fonts-noto-color-emoji fonts-liberation \
      libnss3 libnspr4 libdbus-1-3 libatk1.0-0 libatk-bridge2.0-0 libcups2 \
      libdrm2 libxkbcommon0 libatspi2.0-0 libxcomposite1 libxdamage1 libxfixes3 \
      libxrandr2 libgbm1 libpango-1.0-0 libcairo2 libasound2 libxshmfence1 \
      libx11-6 libxcb1 libxext6 libxi6 libglib2.0-0 \
      nodejs npm git bubblewrap poppler-utils \
 && npx --yes playwright@${PLAYWRIGHT_VERSION} install chromium \
 && apt-get autoremove -y -qq \
 && rm -rf /var/lib/apt/lists/* /root/.npm /etc/apt/apt.conf.d/00errata-sandbox

COPY --from=build /out/errata-agent /app/errata-agent
COPY docker/entrypoint.sh /app/entrypoint.sh

# The server runs as uid 10001 in group 0, not root. Directories are made
# group-readable and /data group-writable with chmod, not chown: a rootless
# build with one uid cannot chown, and group 0 lets a runtime start the image
# as any uid.
RUN useradd --system --uid 10001 --gid 0 --no-create-home --home-dir /data/home errata \
 && mkdir -p /data \
 && chmod 0775 /data \
 && chmod -R g+rX /opt/playwright /app \
 && chmod +x /app/entrypoint.sh
USER 10001:0
WORKDIR /data

# The server listens on every address of the container, so it needs
# ERRATA_AGENT_TOKEN or makes a token in /data/token.
ENV ERRATA_AGENT_DATA=/data \
    ERRATA_AGENT_HOST=0.0.0.0 \
    ERRATA_AGENT_PORT=3839 \
    ERRATA_AGENT_BROWSER=local \
    ERRATA_AGENT_LOCAL_NOVNC=/usr/share/novnc \
    HOME=/data/home
VOLUME ["/data"]
EXPOSE 3839

ENTRYPOINT ["/app/entrypoint.sh"]
CMD ["serve"]
