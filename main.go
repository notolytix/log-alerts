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
		MaxGoogleChatBoxes      int    `yaml:"MaxGoogleChatBoxes"`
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

	if cfg.App.VictoriaLogsURL == "" || cfg.App.Query == "" {
		logger.Error("missing required configuration", "required", "app.victoriaLogsURL, app.query")
		os.Exit(1)
	}

	qURL := cfg.App.VictoriaLogsURL + "/select/logsql/query?" + url.Values{"query": {cfg.App.Query}}.Encode()
	logger.Info("querying logs", "url", qURL)

	resp := queryVictoriaLogs(qURL)
	defer resp.Body.Close()

	logger.Info("query completed", "status", resp.Status)

	var allLogs []LogEntry
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		var entry LogEntry
		if err := json.Unmarshal(scanner.Bytes(), &entry); err != nil {
			logger.Warn("failed to parse log entry", "error", err)
			continue
		}
		allLogs = append(allLogs, entry)
	}
	if err := scanner.Err(); err != nil {
		logger.Error("reading query response failed", "error", err)
		os.Exit(1)
	}

	logger.Info("logs fetched", "count", len(allLogs))

	blocks := buildBlocks(groupLogs(allLogs), cfg.App.LogLength)

	messages := splitMessages(blocks, 4000)
	if cfg.App.MaxGoogleChatBoxes > 0 && len(messages) > cfg.App.MaxGoogleChatBoxes {
		logger.Info("max Google Chat boxes reached, truncating", "total", len(messages), "sending", cfg.App.MaxGoogleChatBoxes, "skipped", len(messages)-cfg.App.MaxGoogleChatBoxes)
		messages = messages[:cfg.App.MaxGoogleChatBoxes]
	}
	if cfg.App.GrafanaLogsDashboardURL != "" && len(messages) > 0 {
		messages[len(messages)-1] += fmt.Sprintf("\n<%s|View in Grafana>", cfg.App.GrafanaLogsDashboardURL)
	}
	for i, msg := range messages {
		logger.Info("sending message to chat", "index", i+1, "total", len(messages), "chars", len(msg))
		sendToGoogleChat(cfg.App.GoogleWebHookURL, msg)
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
	if maxLen > 0 && len(msg) > maxLen {
		return msg[:maxLen] + "..."
	}
	return msg
}

func splitMessages(blocks []string, maxLen int) []string {
	var messages []string
	var current strings.Builder

	for _, block := range blocks {
		if current.Len()+len(block) > maxLen && current.Len() > 0 {
			messages = append(messages, strings.TrimRight(current.String(), "\n")+"\n...")
			current.Reset()
		}
		current.WriteString(block)
	}
	if current.Len() > 0 {
		messages = append(messages, strings.TrimRight(current.String(), "\n"))
	}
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

func buildBlocks(grouped map[string]map[string][]LogEntry, logLength int) []string {
	hosts := make([]string, 0, len(grouped))
	for h := range grouped {
		hosts = append(hosts, h)
	}
	sort.Strings(hosts)

	var blocks []string
	for _, host := range hosts {
		services := make([]string, 0, len(grouped[host]))
		for s := range grouped[host] {
			services = append(services, s)
		}
		sort.Strings(services)
		for _, svc := range services {
			var b strings.Builder
			b.WriteString(fmt.Sprintf("*%s - %s:*\n```\n", host, strings.ToUpper(svc)))

			var deduped []dedupEntry
			seen := make(map[string]int)
			for _, entry := range grouped[host][svc] {
				msg := trimLogMessage(entry.Msg, logLength)
				key := entry.Level + "|" + msg
				if idx, ok := seen[key]; ok {
					deduped[idx].count++
				} else {
					seen[key] = len(deduped)
					deduped = append(deduped, dedupEntry{level: entry.Level, msg: msg, count: 1})
				}
			}
			for _, d := range deduped {
				if d.count > 1 {
					b.WriteString(fmt.Sprintf("%-5s %s => %d\n", d.level, d.msg, d.count))
				} else {
					b.WriteString(fmt.Sprintf("%-5s %s\n", d.level, d.msg))
				}
			}
			b.WriteString("```\n")
			blocks = append(blocks, b.String())
		}
	}
	return blocks
}

func queryVictoriaLogs(qURL string) *http.Response {
	var resp *http.Response
	withRetry("victoria logs query", func() error {
		var err error
		resp, err = httpClient.Get(qURL)
		return err
	})
	return resp
}

func sendToGoogleChat(webhookURL, text string) {
	if webhookURL == "" {
		logger.Warn("no webhook URL configured, skipping send")
		return
	}
	payload := map[string]string{"text": text}
	body, err := json.Marshal(payload)
	if err != nil {
		logger.Error("marshalling payload failed", "error", err)
		os.Exit(1)
	}

	withRetry("google chat webhook", func() error {
		resp, err := httpClient.Post(webhookURL, "application/json", bytes.NewReader(body))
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

func withRetry(operation string, fn func() error) {
	for attempt := 0; ; attempt++ {
		err := fn()
		if err == nil {
			return
		}
		if attempt >= 3 {
			logger.Error("operation failed after retries", "operation", operation, "error", err)
			os.Exit(1)
		}
		logger.Warn("operation failed, retrying", "operation", operation, "attempt", attempt+1, "error", err, "retry_in", "5s")
		time.Sleep(5 * time.Second)
	}
}
