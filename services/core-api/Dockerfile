# Build stage
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS builder

ARG TARGETOS TARGETARCH
WORKDIR /app

RUN apk add --no-cache git

COPY go.mod go.sum* ./
RUN go mod download

COPY . .
# The release this binary is (docs/development/RELEASES.md): set by build.yml,
# "dev" for a local build.
ARG VERSION=dev
ARG COMMIT=
ARG BUILD_DATE=
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -ldflags="-X github.com/ralph/industrial-edge-middleware/internal/version.Version=${VERSION} -X github.com/ralph/industrial-edge-middleware/internal/version.Commit=${COMMIT} -X github.com/ralph/industrial-edge-middleware/internal/version.Date=${BUILD_DATE}" -a -installsuffix cgo -o core-api ./services/core-api
# The licenses of the Go modules in the images: this one carries them for all.
RUN go run ./scripts/notices -o THIRD_PARTY_NOTICES.txt

# Runtime stage
# Deliberately held at 3.24 while the other images move to 3.25.
#
# The runtime stage installs postgresql16-client for pg_dump, and 16 is not a
# free choice: docker-compose runs TimescaleDB on PostgreSQL 16, and a
# pg_dump older than the server refuses to run. Checked against the Alpine
# package indexes (APKINDEX, community/x86_64): 3.24 carries
# postgresql16-client, 3.25 only postgresql17-client. A 17 client would dump a
# 16 server, but its plain-SQL output starts with `SET transaction_timeout`,
# which a 16 server rejects on restore — so the bump waits for the database
# itself to move past 16.
#
# Staying here costs nothing in security terms: `apk upgrade --no-cache` below
# pulls 3.24's current patches on every build.
FROM alpine:3.24

# The release this image was built from, set by build.yml. The edge installer
# pins every box it generates to it; a local build has none and says "latest".
ARG VERSION=latest
ENV OPENEDGE_VERSION=${VERSION}

# Pick up OS security patches published since the base tag was last rebuilt.
#
# A base tag is a moving pointer, and it moves on the registry's schedule, not
# on the security one: the nightly scan found openssl 3.5.7-r0 (CVE-2026-14456,
# HIGH) in the Alpine bases while Alpine itself had already published 3.5.8-r0.
# Without this line the image we ship carries whatever the base happened to hold
# on the day it was built, and the only remedy is waiting for somebody else to
# rebuild a tag we do not control.
#
# --no-cache leaves no index behind, so the layer does not grow the image.
RUN apk upgrade --no-cache

WORKDIR /app

RUN apk add --no-cache ca-certificates tzdata wget postgresql16-client age && \
    addgroup -S openedge && adduser -S -G openedge openedge && \
    chown openedge:openedge /app && \
    mkdir -p /backups && chown openedge:openedge /backups

COPY --from=builder --chown=openedge:openedge /app/core-api .
COPY --chown=openedge:openedge migrations ./migrations
COPY --from=builder /app/LICENSE /app/THIRD_PARTY_NOTICES.txt ./

USER openedge

EXPOSE 8081

HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 \
    CMD wget --no-verbose --tries=1 --spider http://localhost:8081/health || exit 1

CMD ["./core-api"]
