# log-alerts

A lightweight Go tool that queries [VictoriaLogs](https://docs.victoriametrics.com/victorialogs/) for log entries and forwards a formatted summary to a **Google Chat** space via incoming webhook. Runs as a long-lived process that polls on a configurable interval (default 5 minutes).

## How it works

1. On startup runs an initial cycle, then ticks on the configured `interval`.
2. Reads the last query timestamp from a JSON state file (default: `/var/lib/log-alerts/data/time_position.json`). If absent or stale, falls back to a **5-minute** look-back window (capped at **1 hour**).
3. Queries VictoriaLogs using a [LogsQL](https://docs.victoriametrics.com/victorialogs/logsql/) query starting from that timestamp.
4. Persists the new timestamp back to the state file so subsequent runs only fetch new entries.
5. Groups results by **host** and **service**.
6. Deduplicates identical log messages, appending a repeat count where applicable.
7. Splits the output into messages of at most ~4050 characters. If a host/service block is too large to fit in one message, it is continued in the next message with `++` appended to the header.
8. Truncates the message list to `maxGoogleChatBoxes` (default 15, hard-capped at 15 to stay within the per-cycle HTTP budget).
9. Appends a **View in Grafana** link to the last message (if `grafanaLogsDashboardURL` is configured).
10. Sends each message to a Google Chat space via webhook.

Each cycle runs with a context timeout equal to the configured `interval`; if the cycle exceeds its budget it is cancelled and a `WARN` is logged. HTTP calls (VictoriaLogs query and webhook posts) use a **30s** per-request timeout and are retried up to **3 attempts** with a **5-second** delay between attempts. A `WARN` is logged on each failed attempt; if all retries are exhausted the cycle fails (an `ERROR` is logged) and the process continues to the next tick. The process exits non-zero only on fatal startup errors; on `SIGINT`/`SIGTERM` it shuts down cleanly.

## Configuration

Configuration is loaded from a TOML file (default: `config.toml`).

```toml
[application]
logger = "text"                                                # "text" (default) or "json"
logLevel = "info"                                              # "debug", "info", "warn", or "error"
interval = "5m"                                                # poll interval as a Go duration (default "5m")
victoriaLogsURL = "http://your-victoria-logs-host:9428"        # required
victoriaLogsQuery = '''level:~"ERROR|WARN"'''                  # required — LogsQL query
grafanaLogsDashboardURL = "https://grafana.example.com/d/x"    # optional — appended as link to last message
logLength = 300                                                # truncate individual log messages to this many characters (0 = no limit)
maxGoogleChatBoxes = 6                                         # max number of messages sent to Google Chat (default/cap: 15)
maxQueryResults = 10000                                        # max log entries fetched per query (default 10000)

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
| `interval`                | no       | Poll interval as a Go duration string, e.g. `30s`, `5m`, `1h` (default `5m`)  |
| `maxGoogleChatBoxes`      | no       | Max number of messages sent to Google Chat; extras are skipped. Defaults to 15 and is clamped to at most 15 so a cycle stays within its HTTP-call budget |
| `maxQueryResults`         | no       | Max log entries fetched from VictoriaLogs per query, passed as the `limit` parameter (default 10000). A `WARN` is logged when the limit is hit |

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

The process runs until it receives `SIGINT` or `SIGTERM`, at which point it shuts down cleanly.

## Running with Docker

```bash
docker compose up -d --build
```

The `compose.yml` mounts `./config.toml` into the container at `/etc/log-alerts/config.toml` (read-only) and provisions a named volume `log-alerts_data` at `/var/lib/log-alerts/data` for state persistence. The container runs the `log-alerts` binary directly under `tini` as the unprivileged `log-alerts` user, forwarding stdout/stderr to the container log. To change the poll frequency, update `interval` in `config.toml` and restart the container.

## CLI flags

| Flag      | Default       | Description                    |
|-----------|---------------|--------------------------------|
| `-config` | `config.toml` | Path to the configuration file |
