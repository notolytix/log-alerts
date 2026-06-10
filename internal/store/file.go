package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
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

// Init creates the state directory if needed and verifies it is writable.
// The store is only written at the end of a cycle, after notifications have
// gone out; without this check an unwritable path surfaces only then, and
// the uncommitted state makes every later cycle re-send the same alerts.
func (f *JsonFileStore) Init() error {
	dir := filepath.Dir(f.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create state dir %s: %w", dir, err)
	}
	probe := f.path + ".probe"
	if err := os.WriteFile(probe, []byte{}, 0o600); err != nil {
		return fmt.Errorf("state dir %s is not writable: %w", dir, err)
	}
	if err := os.Remove(probe); err != nil {
		return fmt.Errorf("remove probe file %s: %w", probe, err)
	}
	return nil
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
