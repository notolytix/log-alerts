FROM golang:1.25-alpine AS builder

WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o log-alerts .

FROM alpine:3.21

RUN apk add --no-cache tini

COPY --from=builder /build/log-alerts /usr/local/bin/log-alerts

RUN echo "*/5 * * * * /usr/local/bin/log-alerts -config /etc/log-alerts/config.yml >> /proc/1/fd/1 2>> /proc/1/fd/2" \
    > /etc/crontabs/root

WORKDIR /app

ENTRYPOINT ["/sbin/tini", "--"]
CMD ["crond", "-f", "-l", "2"]
