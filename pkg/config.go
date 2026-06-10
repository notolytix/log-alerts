package pkg

import (
	"strings"

	"github.com/BurntSushi/toml"
)

type Config struct {
	Application Application `toml:"application"`
	Receivers   Receivers   `toml:"receivers"`
}

type Application struct {
	Logger                  string `toml:"logger"`
	LogLevel                string `toml:"logLevel"`
	Interval                string `toml:"interval"`
	VictoriaLogsURL         string `toml:"victoriaLogsURL"`
	GrafanaLogsDashboardURL string `toml:"grafanaLogsDashboardURL"`
	LogLength               int    `toml:"logLength"`
	MaxGoogleChatBoxes      int    `toml:"maxGoogleChatBoxes"`
	MaxQueryResults         int    `toml:"maxQueryResults"`
	VictoriaLogsQuery       string `toml:"victoriaLogsQuery"`
}

type Receivers struct {
	GoogleChatWebHookUrl string `toml:"googleChatWebHookUrl"`
}

func Load(path string) (*Config, error) {
	var cfg Config
	if _, err := toml.DecodeFile(path, &cfg); err != nil {
		return nil, err
	}
	cfg.Application.VictoriaLogsQuery = sanitizeQuery(cfg.Application.VictoriaLogsQuery)
	return &cfg, nil
}

func sanitizeQuery(q string) string {
	return strings.Join(strings.Fields(q), " ")
}
