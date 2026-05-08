# log-alerts

A lightweight Go tool that queries [VictoriaLogs](https://docs.victoriametrics.com/victorialogs/) for log entries and forwards a formatted summary to a **Google Chat** space via incoming webhook. Designed to run on a schedule (every 5 minutes by default) inside a Docker container using `crond`.

## How it works

1. Reads the last query timestamp from a JSON state file (default: `/var/lib/log-alerts/data/time_position.json`). If absent or stale, falls back to a **5-minute** look-back window (capped at **1 hour**).
2. Queries VictoriaLogs using a [LogsQL](https://docs.victoriametrics.com/victorialogs/logsql/) query starting from that timestamp.
3. Persists the new timestamp back to the state file so subsequent runs only fetch new entries.
4. Groups results by **host** and **service**.
5. Deduplicates identical log messages, appending a repeat count where applicable.
6. Splits the output into messages of at most ~4000 characters. If a host/service block is too large to fit in one message, it is continued in the next message with `++` appended to the header.
7. If `maxGoogleChatBoxes` is set, truncates the message list to that limit.
8. Appends a **View in Grafana** link to the last message (if `grafanaLogsDashboardURL` is configured).
9. Sends each message to a Google Chat space via webhook.

All HTTP calls (VictoriaLogs query and webhook posts) are retried up to **2 times** with a **5-second** delay between attempts. A `WARN` is logged on each failed attempt; after all retries are exhausted an `ERROR` is logged and the process exits with code 1.

## Configuration

Configuration is loaded from a TOML file (default: `config.toml`).

```toml
[application]
logger = "text"                                                # "text" (default) or "json"
logLevel = "info"                                              # "debug", "info", "warn", or "error"
victoriaLogsURL = "http://your-victoria-logs-host:9428"        # required
victoriaLogsQuery = '''level:~"ERROR|WARN"'''                  # required — LogsQL query
grafanaLogsDashboardURL = "https://grafana.example.com/d/x"    # optional — appended as link to last message
logLength = 300                                                # truncate individual log messages to this many characters (0 = no limit)
maxGoogleChatBoxes = 6                                         # max number of messages sent to Google Chat (0 = no limit)

[receivers]
googleChatWebHookUrl = "https://chat.googleapis.com/v1/spaces/..."  # required
```

### `[application]`

| Field                     | Required | Description                                                                   |
|---------------------------|----------|-------------------------------------------------------------------------------|
| `victoriaLogsURL`         | yes      | Base URL of the VictoriaLogs instance                                         |
| `victoriaLogsQuery`       | yes      | LogsQL query string                                                           |
| `grafanaLogsDashboardURL` | no       | Grafana dashboard URL appended as a clickable link to the last message        |
| `logLength`               | no       | Max length per log message before truncation (default 0 = no limit)           |
| `logger`                  | no       | Log format: `text` or `json` (default `text`)                                 |
| `logLevel`                | no       | Minimum log level: `debug`, `info`, `warn`, `error` (default `info`)          |
| `maxGoogleChatBoxes`      | no       | Max number of messages sent to Google Chat; extras are skipped (0 = no limit) |

### `[receivers]`

| Field                  | Required | Description                      |
|------------------------|----------|----------------------------------|
| `googleChatWebHookUrl` | yes      | Google Chat incoming webhook URL |

## State persistence

The tool tracks the timestamp of the last successful query in a JSON file so that consecutive runs only fetch new log entries. The default path is `/var/lib/log-alerts/data/time_position.json`. In the Docker setup this directory is backed by a named volume (`log-alerts_data`) and owned by the unprivileged `log-alerts` user.

If the file is missing, unreadable, or contains a timestamp older than 1 hour, the tool falls back to a 5-minute look-back window.

## Running locally

**Prerequisites:** Go 1.25+

```bash
go build -o log-alerts ./cmd/main.go
./log-alerts -config config.toml
```

## Running with Docker

```bash
docker compose up -d --build
```

The `compose.yml` mounts `./config.toml` into the container at `/etc/log-alerts/config.toml` (read-only) and provisions a named volume `log-alerts_data` at `/var/lib/log-alerts/data` for state persistence. The container runs `crond` (via `tini`) and executes `log-alerts` every 5 minutes as the unprivileged `log-alerts` user (via `su-exec`), forwarding stdout/stderr to the container log.

To change the schedule, update the cron expression in the `Dockerfile`:

```
*/5 * * * * su-exec log-alerts /usr/local/bin/log-alerts -config /etc/log-alerts/config.toml
```

## CLI flags

| Flag      | Default       | Description                    |
|-----------|---------------|--------------------------------|
| `-config` | `config.toml` | Path to the configuration file |

## Project layout

```
cmd/main.go                    # entrypoint: wiring, CLI flags, top-level orchestration
internal/clients/              # HTTP client, VictoriaLogs query client, Google Chat notifier
internal/logs/                 # log grouping, deduplication, and Google Chat message formatting
internal/store/                # JSON file-backed state store for the last query timestamp
internal/types/                # shared types
pkg/config.go                  # TOML configuration loader
pkg/logger.go                  # slog logger factory
pkg/redact.go                  # secret redaction helpers for logs
pkg/retry.go                   # generic retry helper with context cancellation
Dockerfile                     # multi-stage build, alpine + tini + crond + su-exec
compose.yml                    # docker compose service + state volume
config.toml                    # example configuration
```
