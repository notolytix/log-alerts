# log-alerts

A lightweight Go tool that queries [VictoriaLogs](https://docs.victoriametrics.com/victorialogs/) for log entries and forwards a formatted summary to a **Google Chat** space via incoming webhook. Designed to run on a schedule (every 5 minutes by default) inside a Docker container using `crond`.

## How it works

1. Queries VictoriaLogs using a [LogsQL](https://docs.victoriametrics.com/victorialogs/logsql/) query.
2. Groups results by **host** and **service**.
3. Deduplicates identical log messages, appending a repeat count where applicable.
4. Splits the output into messages of at most 4000 characters. If a host/service block is too large to fit in one message, it is continued in the next message with `++` appended to the header.
5. If `MaxGoogleChatBoxes` is set, truncates the message list to that limit.
6. Appends a **View in Grafana** link to the last message (if `grafanaLogsDashboardURL` is configured).
7. Sends each message to a Google Chat space via webhook.

All HTTP calls (VictoriaLogs query and webhook posts) are retried up to **3 times** with a **5-second** delay between attempts. A `WARN` is logged on each failed attempt; after all retries are exhausted an `ERROR` is logged and the process exits with code 1.

## Configuration

Configuration is loaded from a YAML file (default: `config.yml`).

```yaml
app:
  victoriaLogsURL: http://your-victoria-logs-host:9428        # required
  query: '_time:5m level:~"ERROR|WARN"'                       # required — LogsQL query
  googleWebHookUrl: "https://chat.googleapis.com/..."         # required — Google Chat incoming webhook URL
  grafanaLogsDashboardURL: "https://grafana.example.com/d/x"  # optional — appended as link to last message
  logLength: 350          # truncate individual log messages to this many characters (0 = no limit)
  logger: "text"          # "text" (default) or "json"
  logLevel: "info"        # "debug", "info", "warn", or "error"
  maxGoogleChatBoxes: 6   # max number of messages sent to Google Chat (0 = no limit)
```

| Field                    | Required | Description                                                              |
|--------------------------|----------|--------------------------------------------------------------------------|
| `victoriaLogsURL`        | yes      | Base URL of the VictoriaLogs instance                                    |
| `query`                  | yes      | LogsQL query string                                                      |
| `googleWebHookUrl`       | yes      | Google Chat incoming webhook URL                                         |
| `grafanaLogsDashboardURL`| no       | Grafana dashboard URL appended as a clickable link to the last message   |
| `logLength`              | no       | Max length per log message before truncation (default 0)                 |
| `logger`                 | no       | Log format: `text` or `json` (default `text`)                            |
| `logLevel`               | no       | Minimum log level (default `info`)                                       |
| `maxGoogleChatBoxes`     | no       | Max number of messages sent to Google Chat; extras are skipped (0 = no limit) |

## Running locally

**Prerequisites:** Go 1.25+

```bash
go build -o log-alerts .
./log-alerts -config config.yml
```

## Running with Docker

```bash
docker compose up -d
```

The `compose.yml` mounts `./config.yml` into the container at `/etc/log-alerts/config.yml` (read-only). The container runs `crond` and executes `log-alerts` every 5 minutes, forwarding stdout/stderr to the container log.

To change the schedule, update the cron expression in the `Dockerfile`:

```
*/5 * * * * /usr/local/bin/log-alerts -config /etc/log-alerts/config.yml
```

## CLI flags

| Flag       | Default      | Description                  |
|------------|--------------|------------------------------|
| `-config`  | `config.yml` | Path to the configuration file |
