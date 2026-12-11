# SPDX-License-Identifier: Apache-2.0
# Both images are pinned by digest as well as by tag, so a build starts from
# the same files until Dependabot proposes newer ones. Alpine's packages are
# not pinned: its repository keeps only the newest of each, and a pin would
# break the build on the day a fix lands. The release tests and scans the
# image it publishes instead (docs/releases.md).
FROM golang:1.27.5-alpine@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1 AS go

WORKDIR /src

COPY go.mod go.sum ./

# The modules stay in this layer, which the server and the CLI share: a
# cache mount over them would hide them whenever the layer comes from a
# cache and the mount is empty.
RUN go mod download

# The server and the CLI build in stages of their own, which BuildKit runs
# side by side; each names the version it was given. Go's build cache is a
# cache mount: empty on a fresh builder such as CI's, and a rebuild on ws04
# or a laptop compiles only what changed.
FROM go AS server

COPY . .

ARG VERSION=dev
ARG COMMIT=none
ARG DATE=unknown

RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.date=${DATE}" \
    -o /out/framy ./cmd/framy

# The framy CLI for every system the site serves it to, listed in
# internal/agentapi/cli-targets.txt (agentapi.CLITargets), from the same
# source and with the same version as the server, and their SHA256SUMS
# (docs/agents.md, Install and updates). The stage copies only the folders
# of the CLI's own packages and the skill it embeds (a test of internal/web
# compares them with go list -deps and .dockerignore), so a change of the
# server's alone leaves it cached.
FROM go AS cli

COPY cmd/framy-cli ./cmd/framy-cli
COPY internal/agentapi ./internal/agentapi
COPY internal/cli ./internal/cli
COPY skill ./skill

ARG VERSION=dev
ARG COMMIT=none
ARG DATE=unknown

RUN --mount=type=cache,target=/root/.cache/go-build \
    set -eu; \
    mkdir -p /out/cli; \
    grep -v '^#' internal/agentapi/cli-targets.txt > /tmp/targets; \
    pids=""; \
    while read -r os arch name; do \
      CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath \
        -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.date=${DATE}" \
        -o "/out/cli/${name}" ./cmd/framy-cli & \
      pids="$pids $!"; \
    done < /tmp/targets; \
    for pid in $pids; do wait "$pid"; done; \
    cd /out/cli && sha256sum $(cut -d' ' -f3 /tmp/targets) > SHA256SUMS && cat SHA256SUMS

FROM alpine:3.24@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf AS final

# ffmpeg normalizes the photos people bring: HEIC, AVIF, WebP, JPEG, PNG, and
# encodes the loops of internal/anim with libx264.
# Alpine 3.24 ships FFmpeg 8.1, whose scale filter converts Display P3.
# The upgrade brings the packages of the pinned base up to the fixes Alpine
# has published since, as the added ones are.
RUN apk upgrade --no-cache \
    && apk add --no-cache ca-certificates tzdata ffmpeg \
    && adduser -D -H -u 10001 framy \
    && install -d -o framy -g framy /var/lib/framy/work /var/lib/framy/anim

# Where a stack mounts its volumes for WORK_DIR and ANIM_CACHE_DIR. Owned by
# framy here, so a new named volume mounted on them is framy's too; a
# volume mounted on a path the image lacks would be root's, and the service
# could not write to it.

WORKDIR /app

# Migrations and the catalog files are embedded in the binary; there is
# nothing else to copy.
COPY --from=server /out/framy /app/framy

# The CLI the site serves under /cli/ (CLI_DIR). Root's and read-only to
# the service, which checks each file against SHA256SUMS at the start.
COPY --from=cli /out/cli /usr/share/framy/cli

# docker inspect answers which build is running without starting it.
ARG VERSION=dev
ARG COMMIT=none
LABEL org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${COMMIT}" \
      org.opencontainers.image.source="https://github.com/asterfield-dev/framy"
USER framy

EXPOSE 8080

ENTRYPOINT ["/app/framy"]
