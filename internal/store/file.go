package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"
)

type JsonFileStore struct {
	path            string
	logger          *slog.Logger
	defaultLookBack time.Duration
	maxLookBack     time.Duration
}

type stateFile struct {
	LookBack int64 `json:"lookBack"` // unix seconds
}

func NewJsonFileStore(path string, logger *slog.Logger, defaultLookBack, maxLookBack time.Duration) *JsonFileStore {
	return &JsonFileStore{
		path:            path,
		logger:          logger,
		defaultLookBack: defaultLookBack,
		maxLookBack:     maxLookBack,
	}
}

func (f *JsonFileStore) Read() (time.Time, error) {
	now := time.Now().UTC()
	data, err := os.ReadFile(f.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return now.Add(-f.defaultLookBack), nil
		}
		return time.Time{}, fmt.Errorf("read state %s: %w", f.path, err)
	}
	var s stateFile
	if err := json.Unmarshal(data, &s); err != nil {
		return time.Time{}, fmt.Errorf("decode state %s: %w", f.path, err)
	}
	if s.LookBack == 0 {
		return now.Add(-f.defaultLookBack), nil
	}
	stored := time.Unix(s.LookBack, 0).UTC()
	// Guard against unbounded ranges (container stopped for days):
	// if the stored offset exceeds maxLookBack, fall back to defaultLookBack.
	if f.maxLookBack > 0 && now.Sub(stored) > f.maxLookBack {
		f.logger.Warn(
			"stored lookback exceeds cap, resetting to default; logs in the gap will be skipped",
			"stored", stored,
			"age", now.Sub(stored),
			"max_look_back", f.maxLookBack,
			"default_look_back", f.defaultLookBack,
		)
		return now.Add(-f.defaultLookBack), nil
	}
	return stored, nil
}

func (f *JsonFileStore) Write(t time.Time) error {
	data, err := json.Marshal(stateFile{LookBack: t.Unix()})
	if err != nil {
		return fmt.Errorf("encode state: %w", err)
	}
	tmp := f.path + ".tmp"
	// 0o600: state may carry timing info about the deployment; keep it readable
	// only by the owning user.
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write state %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, f.path); err != nil {
		return fmt.Errorf("rename state %s: %w", f.path, err)
	}
	return nil
}
