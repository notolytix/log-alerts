package clients

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	"github.com/Rinsuind/log-alerts/pkg"
)

type Notifier struct {
	client     *http.Client
	logger     *slog.Logger
	webhookURL string
	retryOpts  pkg.RetryOptions
}

func NewNotifier(client *http.Client, logger *slog.Logger, webhookURL string, retryOpts pkg.RetryOptions) *Notifier {
	return &Notifier{client: client, logger: logger, webhookURL: webhookURL, retryOpts: retryOpts}
}

func (n *Notifier) Send(ctx context.Context, msg string) error {
	payload := map[string]string{"text": msg}
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshalling payload: %w", err)
	}
	reader := bytes.NewReader(body)
	return pkg.Retry(ctx, n.logger, "google chat webhook", n.retryOpts, func() error {
		if _, err := reader.Seek(0, io.SeekStart); err != nil {
			return fmt.Errorf("rewinding request body: %w", err)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.webhookURL, reader)
		if err != nil {
			return pkg.RedactURLError(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := n.client.Do(req)
		if err != nil {
			return pkg.RedactURLError(err)
		}
		defer func() {
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("webhook returned status %s", resp.Status)
		}
		return nil
	})
}
