package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	App struct {
		VictoriaLogsURL         string `yaml:"victoriaLogsURL"`
		Query                   string `yaml:"query"`
		GoogleWebHookURL        string `yaml:"googleWebHookUrl"`
		GrafanaLogsDashboardURL string `yaml:"grafanaLogsDashboardURL"`
		LogLength               int    `yaml:"logLength"`
		Logger                  string `yaml:"logger"`
		LogLevel                string `yaml:"logLevel"`
		MaxGoogleChatBoxes      int    `yaml:"maxGoogleChatBoxes"`
	} `yaml:"app"`
}

type LogEntry struct {
	Attributes           string `json:"Attributes"`
	InstrumentationScope string `json:"InstrumentationScope"`
	ObservedTimestamp    string `json:"ObservedTimestamp"`
	Resource             string `json:"Resource"`
	SeverityNumber       string `json:"SeverityNumber"`
	Timestamp            string `json:"Timestamp"`
	Msg                  string `json:"_msg"`
	Stream               string `json:"_stream"`
	StreamID             string `json:"_stream_id"`
	Time                 string `json:"_time"`
	Container            string `json:"container"`
	Host                 string `json:"host"`
	Level                string `json:"level"`
	Logstream            string `json:"logstream"`
	Service              string `json:"service"`
}

type dedupEntry struct {
	level string
	msg   string
	count int
}

type logBlock struct {
	header string
	lines  []string
}

var logger = slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
var httpClient = &http.Client{Timeout: 30 * time.Second}

func main() {
	configPath := flag.String("config", "config.yml", "Path to config file")
	flag.Parse()

	cfg, err := loadConfig(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error loading config file %q: %v\n", *configPath, err)
		os.Exit(1)
	}

	logger = newLogger(cfg.App.Logger, cfg.App.LogLevel)
	logger.Info("starting log-alerts", "configPath", *configPath, "logger", cfg.App.Logger, "logLevel", cfg.App.LogLevel)

	if cfg.App.VictoriaLogsURL == "" || cfg.App.Query == "" || cfg.App.GoogleWebHookURL == "" {
		logger.Error("missing required configuration", "required", "app.victoriaLogsURL, app.query, app.googleWebHookUrl")
		os.Exit(1)
	}

	qURL := strings.TrimSuffix(cfg.App.VictoriaLogsURL, "/") + "/select/logsql/query?" + url.Values{"query": {cfg.App.Query}}.Encode()
	logger.Info("querying logs", "url", qURL)

	resp, err := queryVictoriaLogs(qURL)
	if err != nil {
		logger.Error("querying logs failed", "error", err)
		os.Exit(1)
	}
	defer resp.Body.Close()

	logger.Info("query completed", "status", resp.Status)

	var allLogs []LogEntry
	const maxScanBuffer = 1 << 20 // 1 MiB per line
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, bufio.MaxScanTokenSize), maxScanBuffer)
	for scanner.Scan() {
		var entry LogEntry
		if err := json.Unmarshal(scanner.Bytes(), &entry); err != nil {
			logger.Warn("failed to parse log entry", "error", err)
			continue
		}
		entry.Msg = strings.Join(strings.Fields(entry.Msg), " ")
		allLogs = append(allLogs, entry)
	}
	if err := scanner.Err(); err != nil {
		if err == bufio.ErrTooLong {
			logger.Warn("log line exceeded scan buffer limit, skipping remainder of response", "limit_bytes", maxScanBuffer)
		} else {
			logger.Error("reading query response failed", "error", err)
			os.Exit(1)
		}
	}

	logger.Info("logs fetched", "count", len(allLogs))
	if len(allLogs) == 0 {
		logger.Info("no log entries matched the query, nothing to send")
		return
	}

	blocks := buildLogBlocks(groupLogs(allLogs), cfg.App.LogLength)

	messages := packMessages(blocks, 4000)
	if cfg.App.MaxGoogleChatBoxes > 0 && len(messages) > cfg.App.MaxGoogleChatBoxes {
		logger.Info("max Google Chat boxes reached, truncating", "total", len(messages), "sending", cfg.App.MaxGoogleChatBoxes, "skipped", len(messages)-cfg.App.MaxGoogleChatBoxes)
		messages = messages[:cfg.App.MaxGoogleChatBoxes]
	}
	if cfg.App.GrafanaLogsDashboardURL != "" && len(messages) > 0 {
		messages[len(messages)-1] += fmt.Sprintf("\n<%s|View in Grafana>", cfg.App.GrafanaLogsDashboardURL)
	}
	for i, msg := range messages {
		logger.Info("sending message to chat", "index", i+1, "total", len(messages), "chars", len([]rune(msg)))
		if err := sendToGoogleChat(cfg.App.GoogleWebHookURL, msg); err != nil {
			logger.Error("sending message failed", "index", i+1, "error", err)
			os.Exit(1)
		}
	}
}

func loadConfig(path string) (Config, error) {
	var cfg Config
	f, err := os.ReadFile(path)
	if err != nil {
		return cfg, err
	}
	if err := yaml.Unmarshal(f, &cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func newLogger(format, level string) *slog.Logger {
	logLevel := parseLogLevel(level)
	h := &slog.HandlerOptions{Level: logLevel}

	switch strings.ToLower(strings.TrimSpace(format)) {
	case "json":
		return slog.New(slog.NewJSONHandler(os.Stdout, h))
	case "plantext", "plaintext", "text", "":
		return slog.New(slog.NewTextHandler(os.Stdout, h))
	default:
		fallback := slog.New(slog.NewTextHandler(os.Stdout, h))
		fallback.Warn("unknown logger format, defaulting to plaintext", "logger", format)
		return fallback
	}
}

func parseLogLevel(level string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	case "info", "":
		return slog.LevelInfo
	default:
		return slog.LevelInfo
	}
}

func trimLogMessage(msg string, maxLen int) string {
	if maxLen <= 0 {
		return msg
	}
	runes := []rune(msg)
	if len(runes) > maxLen {
		return string(runes[:maxLen]) + "..."
	}
	return msg
}

func packMessages(blocks []logBlock, maxLen int) []string {
	const codeOpen = "\n```\n"
	const codeClose = "```\n"
	openRunes := len([]rune(codeOpen))
	closeRunes := len([]rune(codeClose))

	var messages []string
	var cur strings.Builder
	curLen := 0

	flush := func() {
		if cur.Len() > 0 {
			messages = append(messages, strings.TrimRight(cur.String(), "\n"))
			cur.Reset()
			curLen = 0
		}
	}

	for _, blk := range blocks {
		if len(blk.lines) == 0 {
			continue
		}
		contSuffix := ""
		lineIdx := 0
		for lineIdx < len(blk.lines) {
			hdr := blk.header + contSuffix
			hdrRunes := len([]rune(hdr))
			sectionOverhead := hdrRunes + openRunes + closeRunes
			if curLen+sectionOverhead > maxLen && curLen > 0 {
				flush()
			}
			cur.WriteString(hdr)
			cur.WriteString(codeOpen)
			curLen += hdrRunes + openRunes
			wroteAny := false
			for lineIdx < len(blk.lines) {
				lineRunes := len([]rune(blk.lines[lineIdx]))
				if curLen+lineRunes+closeRunes > maxLen {
					if !wroteAny {
						// force-write to avoid infinite loop on an oversized single line
						cur.WriteString(blk.lines[lineIdx])
						curLen += lineRunes
						lineIdx++
						wroteAny = true
					}
					break
				}
				cur.WriteString(blk.lines[lineIdx])
				curLen += lineRunes
				lineIdx++
				wroteAny = true
			}
			cur.WriteString(codeClose)
			curLen += closeRunes
			if lineIdx < len(blk.lines) {
				flush()
				contSuffix = " ++"
			}
		}
	}

	flush()
	return messages
}

func groupLogs(logs []LogEntry) map[string]map[string][]LogEntry {
	grouped := make(map[string]map[string][]LogEntry)
	for _, entry := range logs {
		if grouped[entry.Host] == nil {
			grouped[entry.Host] = make(map[string][]LogEntry)
		}
		grouped[entry.Host][entry.Service] = append(grouped[entry.Host][entry.Service], entry)
	}
	return grouped
}

func buildLogBlocks(grouped map[string]map[string][]LogEntry, logLength int) []logBlock {
	hosts := make([]string, 0, len(grouped))
	for h := range grouped {
		hosts = append(hosts, h)
	}
	sort.Strings(hosts)

	var blocks []logBlock
	for _, host := range hosts {
		services := make([]string, 0, len(grouped[host]))
		for s := range grouped[host] {
			services = append(services, s)
		}
		sort.Strings(services)
		for _, svc := range services {
			header := fmt.Sprintf("*%s - %s:*", host, strings.ToUpper(svc))

			var deduped []dedupEntry
			seen := make(map[struct{ level, msg string }]int)
			for _, entry := range grouped[host][svc] {
				key := struct{ level, msg string }{entry.Level, entry.Msg}
				if idx, ok := seen[key]; ok {
					deduped[idx].count++
				} else {
					seen[key] = len(deduped)
					deduped = append(deduped, dedupEntry{level: entry.Level, msg: trimLogMessage(entry.Msg, logLength), count: 1})
				}
			}

			lines := make([]string, 0, len(deduped))
			for _, d := range deduped {
				if d.count > 1 {
					lines = append(lines, fmt.Sprintf("%-5s %s => %d\n", d.level, d.msg, d.count))
				} else {
					lines = append(lines, fmt.Sprintf("%-5s %s\n", d.level, d.msg))
				}
			}
			blocks = append(blocks, logBlock{header: header, lines: lines})
		}
	}
	return blocks
}

func queryVictoriaLogs(qURL string) (*http.Response, error) {
	var resp *http.Response
	err := withRetry("victoria logs query", func() error {
		var err error
		resp, err = httpClient.Get(qURL)
		if err != nil {
			return err
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			resp.Body.Close()
			return fmt.Errorf("unexpected status %s", resp.Status)
		}
		return nil
	})
	return resp, err
}

func sendToGoogleChat(webhookURL, text string) error {
	if webhookURL == "" {
		logger.Warn("no webhook URL configured, skipping send")
		return nil
	}
	payload := map[string]string{"text": text}
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshalling payload: %w", err)
	}

	reader := bytes.NewReader(body)
	return withRetry("google chat webhook", func() error {
		reader.Seek(0, 0)
		resp, err := httpClient.Post(webhookURL, "application/json", reader)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("webhook returned status %s", resp.Status)
		}
		logger.Info("sent to Google Chat", "status", resp.Status)
		return nil
	})
}

func withRetry(operation string, fn func() error) error {
	for attempt := 0; ; attempt++ {
		err := fn()
		if err == nil {
			return nil
		}
		if attempt >= 3 {
			return fmt.Errorf("%s failed after %d attempts: %w", operation, attempt+1, err)
		}
		logger.Warn("operation failed, retrying", "operation", operation, "attempt", attempt+1, "error", err, "retry_in", "5s")
		time.Sleep(5 * time.Second)
	}
}
