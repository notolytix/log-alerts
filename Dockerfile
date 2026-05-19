FROM golang:1.25-alpine AS builder

WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY . .
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -trimpath -o log-alerts ./cmd/main.go

FROM alpine:3.22.4

RUN apk add --no-cache tini ca-certificates && \
    adduser -D -H -s /sbin/nologin log-alerts

COPY --from=builder /build/log-alerts /usr/local/bin/log-alerts

RUN mkdir -p /var/lib/log-alerts/data && \
    chown -R log-alerts:log-alerts /var/lib/log-alerts

USER log-alerts

ENTRYPOINT ["/sbin/tini", "--", "/usr/local/bin/log-alerts"]
CMD ["-config", "/etc/log-alerts/config.toml"]
