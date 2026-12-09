# The passive OT sensor (docs/modules/OT_IDS.md): optional, compose profile
# "ot-sensor". Pure Go (gopacket's AF_PACKET reader, no libpcap, no cgo).
FROM golang:1.27-alpine AS builder

WORKDIR /app
RUN apk add --no-cache git
COPY go.mod go.sum* ./
RUN go mod download
COPY . .

ARG VERSION=dev
ARG COMMIT=
ARG BUILD_DATE=
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-X github.com/ralph/industrial-edge-middleware/internal/version.Version=${VERSION} -X github.com/ralph/industrial-edge-middleware/internal/version.Commit=${COMMIT} -X github.com/ralph/industrial-edge-middleware/internal/version.Date=${BUILD_DATE}" -o ot-sensor ./services/ot-sensor

FROM alpine:3.24

# OS security patches published since the base tag was built.
RUN apk upgrade --no-cache && apk add --no-cache ca-certificates tzdata

WORKDIR /app
COPY --from=builder /app/ot-sensor .

# The queue survives a restart in a volume.
VOLUME ["/var/lib/ot-sensor"]

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD pgrep ot-sensor || exit 1

# Capturing needs CAP_NET_RAW (and CAP_NET_ADMIN for promiscuous mode),
# granted by the compose file, not root in general.
CMD ["./ot-sensor"]
