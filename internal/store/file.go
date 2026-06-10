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
	LookBack int64 `json:"lookBack"` // unix nanoseconds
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
	stored := time.Unix(0, s.LookBack).UTC()
	if stored.After(now) {
		f.logger.Warn(
			"stored lookback is in the future (clock change?), resetting to default",
			"stored", stored,
			"now", now,
			"default_look_back", f.defaultLookBack,
		)
		return now.Add(-f.defaultLookBack), nil
	}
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
	data, err := json.Marshal(stateFile{LookBack: t.UnixNano()})
	if err != nil {
		return fmt.Errorf("encode state: %w", err)
	}
	tmp := f.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write state %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, f.path); err != nil {
		return fmt.Errorf("rename state %s: %w", f.path, err)
	}
	return nil
}
