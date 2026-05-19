package pkg

import (
	"errors"
	"net/url"
	"strings"
)

func RedactURLError(err error) error {
	if err == nil {
		return nil
	}
	var ue *url.Error
	if !errors.As(err, &ue) {
		return err
	}
	redacted := *ue
	redacted.URL = redactRawURL(ue.URL)
	return &redacted
}

func redactRawURL(raw string) string {
	if parsed, perr := url.Parse(raw); perr == nil {
		parsed.RawQuery = ""
		if parsed.User != nil {
			parsed.User = url.UserPassword("***", "***")
		}
		return parsed.String()
	}
	if i := strings.IndexByte(raw, '?'); i >= 0 {
		return raw[:i]
	}
	return raw
}
