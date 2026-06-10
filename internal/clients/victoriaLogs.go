package clients

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Rinsuind/log-alerts/internal/store"
	"github.com/Rinsuind/log-alerts/internal/types"
	"github.com/Rinsuind/log-alerts/pkg"
)

type VictoriaLogsClient struct {
	client     *http.Client
	logger     *slog.Logger
	baseURL    string
	query      string
	store      store.LookBackStore
	retryOpts  pkg.RetryOptions
	maxResults int
}

func NewVictoriaLogsClient(
	client *http.Client,
	logger *slog.Logger,
	baseURL string,
	query string,
	store store.LookBackStore,
	retryOpts pkg.RetryOptions,
	maxResults int,
) *VictoriaLogsClient {
	return &VictoriaLogsClient{
		client:     client,
		logger:     logger,
		baseURL:    baseURL,
		query:      query,
		store:      store,
		retryOpts:  retryOpts,
		maxResults: maxResults,
	}
}

func (v *VictoriaLogsClient) QueryLogs(ctx context.Context) ([]types.LogEntry, time.Time, error) {
	start, err := v.store.Read()
	if err != nil {
		return nil, time.Time{}, err
	}
	end := time.Now().UTC()
	resp, err := v.fetch(ctx, v.buildQuery(v.baseURL, v.query, start, end))
	if err != nil {
		return nil, time.Time{}, err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}()

	entries, err := v.parseEntries(resp.Body)
	if err != nil {
		return nil, time.Time{}, err
	}
	if v.maxResults > 0 && len(entries) >= v.maxResults {
		v.logger.Warn("result limit reached; window may contain more entries than reported",
			"limit", v.maxResults)
	}
	return entries, end, nil
}

func (v *VictoriaLogsClient) Commit(end time.Time) error {
	return v.store.Write(end)
}

func (v *VictoriaLogsClient) parseEntries(r io.Reader) ([]types.LogEntry, error) {
	dec := json.NewDecoder(r)
	var entries []types.LogEntry
	for {
		var entry types.LogEntry
		if err := dec.Decode(&entry); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("decoding log entry: %w", err)
		}
		entry.Msg = strings.Join(strings.Fields(entry.Msg), " ")
		entries = append(entries, entry)
	}
	return entries, nil
}

func (v *VictoriaLogsClient) fetch(ctx context.Context, url string) (*http.Response, error) {
	var resp *http.Response
	err := pkg.Retry(ctx, v.logger, "victoria logs query", v.retryOpts, func() error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return pkg.RedactURLError(err)
		}
		r, err := v.client.Do(req)
		if err != nil {
			return pkg.RedactURLError(err)
		}
		if r.StatusCode < 200 || r.StatusCode >= 300 {
			r.Body.Close()
			return fmt.Errorf("unexpected status %s", r.Status)
		}
		resp = r
		return nil
	})
	return resp, err
}

func (v *VictoriaLogsClient) buildQuery(baseURL, query string, start, end time.Time) string {
	q := fmt.Sprintf("_time:[%s, %s) %s",
		start.UTC().Format(time.RFC3339Nano),
		end.UTC().Format(time.RFC3339Nano),
		query,
	)
	base := strings.TrimSuffix(baseURL, "/")
	values := url.Values{"query": {q}}
	if v.maxResults > 0 {
		// Without a limit a log storm can return an arbitrarily large
		// response, which is parsed fully into memory.
		values.Set("limit", strconv.Itoa(v.maxResults))
	}
	return fmt.Sprintf("%s/select/logsql/query?%s", base, values.Encode())
}
