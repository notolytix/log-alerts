package clients

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/Rinsuind/log-alerts/pkg"
)

// statusError classifies a non-2xx response for the retry loop: 4xx (except
// 408 and 429) cannot succeed on retry and is marked permanent; 429 carries
// the server's Retry-After delay when present; everything else keeps the
// default retry behaviour.
func statusError(resp *http.Response, operation string) error {
	err := fmt.Errorf("%s returned status %s", operation, resp.Status)
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		if d := parseRetryAfter(resp.Header.Get("Retry-After")); d > 0 {
			return &pkg.RetryAfterError{Err: err, After: d}
		}
		return err
	case resp.StatusCode >= 400 && resp.StatusCode < 500 &&
		resp.StatusCode != http.StatusRequestTimeout:
		return &pkg.PermanentError{Err: err}
	default:
		return err
	}
}

func parseRetryAfter(header string) time.Duration {
	if header == "" {
		return 0
	}
	if secs, err := strconv.Atoi(header); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(header); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}
