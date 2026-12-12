# OpenEdge protocol servers: a BACnet/IP device and an OPC UA server per
# organization (docs/modules/PROTOCOL_SERVERS.md). Optional: compose profile
# "servers".
FROM golang:1.27-alpine AS builder

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY internal/ internal/
COPY services/protocol-server/ services/protocol-server/

WORKDIR /app/services/protocol-server
# The release this binary is (docs/development/RELEASES.md): set by build.yml,
# "dev" for a local build.
ARG VERSION=dev
ARG COMMIT=
ARG BUILD_DATE=
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-X github.com/ralph/industrial-edge-middleware/internal/version.Version=${VERSION} -X github.com/ralph/industrial-edge-middleware/internal/version.Commit=${COMMIT} -X github.com/ralph/industrial-edge-middleware/internal/version.Date=${BUILD_DATE}" -o /protocol-server

FROM alpine:3.25

# OS security patches published since the base tag was built (see
# services/driver-bacnet/Dockerfile).
RUN apk upgrade --no-cache

WORKDIR /app
COPY --from=builder /protocol-server .

RUN adduser -D -u 1000 appuser
USER appuser

# BACnet/IP (one UDP port per organization's device) and OPC UA (one TCP
# port per organization's endpoint): the defaults of the first.
EXPOSE 47808/udp 4840/tcp

HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:8091/health || exit 1

CMD ["./protocol-server"]
