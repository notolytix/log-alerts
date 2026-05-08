FROM golang:1.25-alpine AS builder

WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY . .
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -trimpath -o log-alerts ./cmd/main.go

FROM alpine:3.22.4

RUN apk add --no-cache tini su-exec && \
    adduser -D -H -s /sbin/nologin log-alerts

COPY --from=builder /build/log-alerts /usr/local/bin/log-alerts

RUN mkdir -p /var/lib/log-alerts/data && \
    chown -R log-alerts:log-alerts /var/lib/log-alerts

RUN echo "*/5 * * * * su-exec log-alerts /usr/local/bin/log-alerts -config /etc/log-alerts/config.toml >> /proc/1/fd/1 2>> /proc/1/fd/2" \
    > /etc/crontabs/root

ENTRYPOINT ["/sbin/tini", "--"]
CMD ["crond", "-f", "-l", "2"]
