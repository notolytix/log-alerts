package logs

import (
	"log/slog"
	"strings"
	"testing"

	"github.com/Rinsuind/log-alerts/internal/types"
)

func TestNoMessageExceedsLimit(t *testing.T) {
	long := strings.Repeat("x", 12000)
	entries := []types.LogEntry{
		{Host: "h1", Service: "svc", Level: "ERROR", Msg: long},
		{Host: "h1", Service: "svc", Level: "WARN", Msg: "short"},
	}
	for i := 0; i < 200; i++ {
		entries = append(entries, types.LogEntry{Host: "h2", Service: "api", Level: "ERROR", Msg: strings.Repeat("y", 50) + string(rune('a'+i%26))})
	}
	grafana := "https://grafana.example.com/d/abcdef1234567890/logs-dashboard?orgId=1&from=now-1h&to=now"
	l := NewLogs(entries, slog.Default(), 0, 0, grafana)
	msgs := l.Format()
	if len(msgs) == 0 {
		t.Fatal("no messages")
	}
	for i, m := range msgs {
		if n := len([]rune(m)); n > googleChatMaxBoxLength {
			t.Errorf("message %d has %d runes, exceeds %d", i, n, googleChatMaxBoxLength)
		}
	}
	joined := strings.Join(msgs, "")
	if !strings.Contains(joined, "View in Grafana") {
		t.Error("grafana link missing")
	}
	// all content preserved
	total := 0
	for _, m := range msgs {
		total += strings.Count(m, "x")
	}
	if total < 12000 {
		t.Errorf("long line content lost: only %d of 12000 x runes present", total)
	}
}

func TestCapWithGrafana(t *testing.T) {
	var entries []types.LogEntry
	for i := 0; i < 500; i++ {
		entries = append(entries, types.LogEntry{Host: "h", Service: "s", Level: "ERROR", Msg: strings.Repeat("z", 100) + string(rune('a'+i%26)) + string(rune('a'+(i/26)%26))})
	}
	l := NewLogs(entries, slog.Default(), 0, 2, "https://grafana.example.com/d/x")
	msgs := l.Format()
	for i, m := range msgs {
		if n := len([]rune(m)); n > googleChatMaxBoxLength {
			t.Errorf("message %d has %d runes, exceeds %d", i, n, googleChatMaxBoxLength)
		}
	}
}
