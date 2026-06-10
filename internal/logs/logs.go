// Package logs turns raw VictoriaLogs entries into Google-Chat-ready messages.
package logs

import (
	"fmt"
	"log/slog"
	"sort"
	"strings"

	"github.com/Rinsuind/log-alerts/internal/types"
)

const googleChatMaxBoxLength = 4050

type LogBlock struct {
	Header string
	Lines  []string
}

type Logs struct {
	entries            []types.LogEntry
	logger             *slog.Logger
	maxLogLength       int
	maxGoogleChatBoxes int
	grafanaURL         string
}

type dedupEntry struct {
	level string
	msg   string
	count int
}

func NewLogs(entries []types.LogEntry, logger *slog.Logger, maxLogLength, maxGoogleChatBoxes int, grafanaURL string) *Logs {
	return &Logs{
		entries:            entries,
		logger:             logger,
		maxLogLength:       maxLogLength,
		maxGoogleChatBoxes: maxGoogleChatBoxes,
		grafanaURL:         grafanaURL,
	}
}

func (l *Logs) Format() []string {
	grouped := l.group()
	blocks := l.buildBlocks(grouped)
	messages := l.packMessages(blocks)
	messages = l.capMessages(messages)
	if l.grafanaURL != "" && len(messages) > 0 {
		link := fmt.Sprintf("<%s|View in Grafana>", l.grafanaURL)
		// The packer fills messages up to the box limit, so appending the
		// link unconditionally could push the last message over it and get
		// the whole batch rejected. Fall back to a separate message.
		candidate := messages[len(messages)-1] + "\n" + link
		if len([]rune(candidate)) <= googleChatMaxBoxLength {
			messages[len(messages)-1] = candidate
		} else if len([]rune(link)) <= googleChatMaxBoxLength {
			messages = append(messages, link)
		} else {
			l.logger.Warn("grafana link exceeds message size limit; dropping it",
				"link_length", len([]rune(link)))
		}
	}
	return messages
}

func (l *Logs) capMessages(messages []string) []string {
	if l.maxGoogleChatBoxes <= 0 || len(messages) <= l.maxGoogleChatBoxes {
		return messages
	}
	dropped := len(messages) - l.maxGoogleChatBoxes
	l.logger.Warn("notification exceeded message cap; truncating",
		"total", len(messages),
		"cap", l.maxGoogleChatBoxes,
		"dropped", dropped,
	)
	kept := messages[:l.maxGoogleChatBoxes]
	note := fmt.Sprintf("_%d more message(s) dropped to stay within the %d-box cap._", dropped, l.maxGoogleChatBoxes)
	candidate := kept[len(kept)-1] + "\n" + note
	if len([]rune(candidate)) <= googleChatMaxBoxLength {
		kept[len(kept)-1] = candidate
		return kept
	}
	if len(kept) > 0 {
		kept = kept[:len(kept)-1]
		dropped++
		note = fmt.Sprintf("_%d more message(s) dropped to stay within the %d-box cap._", dropped, l.maxGoogleChatBoxes)
	}
	if runes := []rune(note); len(runes) > googleChatMaxBoxLength {
		note = string(runes[:googleChatMaxBoxLength])
	}
	return append(kept, note)
}

func (l *Logs) group() map[string]map[string][]types.LogEntry {
	grouped := make(map[string]map[string][]types.LogEntry)
	for _, entry := range l.entries {
		if grouped[entry.Host] == nil {
			grouped[entry.Host] = make(map[string][]types.LogEntry)
		}
		grouped[entry.Host][entry.Service] = append(grouped[entry.Host][entry.Service], entry)
	}
	return grouped
}

func (l *Logs) buildBlocks(grouped map[string]map[string][]types.LogEntry) []LogBlock {
	hosts := make([]string, 0, len(grouped))
	for h := range grouped {
		hosts = append(hosts, h)
	}
	sort.Strings(hosts)

	var blocks []LogBlock
	for _, host := range hosts {
		services := make([]string, 0, len(grouped[host]))
		for s := range grouped[host] {
			services = append(services, s)
		}
		sort.Strings(services)

		for _, svc := range services {
			header := fmt.Sprintf("*%s - %s:*", host, strings.ToUpper(svc))
			lines := l.dedupLines(grouped[host][svc])
			blocks = append(blocks, LogBlock{Header: header, Lines: lines})
		}
	}
	return blocks
}

func (l *Logs) dedupLines(entries []types.LogEntry) []string {
	var deduped []dedupEntry
	seen := make(map[struct{ level, msg string }]int)
	for _, entry := range entries {
		key := struct{ level, msg string }{entry.Level, entry.Msg}
		if idx, ok := seen[key]; ok {
			deduped[idx].count++
			continue
		}
		seen[key] = len(deduped)
		deduped = append(deduped, dedupEntry{
			level: entry.Level,
			msg:   trimMessage(entry.Msg, l.maxLogLength),
			count: 1,
		})
	}

	lines := make([]string, 0, len(deduped))
	for _, d := range deduped {
		if d.count > 1 {
			lines = append(lines, fmt.Sprintf("%-5s %s => %d\n", d.level, d.msg, d.count))
		} else {
			lines = append(lines, fmt.Sprintf("%-5s %s\n", d.level, d.msg))
		}
	}
	return lines
}

func (l *Logs) packMessages(blocks []LogBlock) []string {
	p := newPacker(googleChatMaxBoxLength)
	for _, blk := range blocks {
		if len(blk.Lines) == 0 {
			continue
		}
		p.writeBlock(blk)
	}
	p.flush()
	return p.messages
}

func trimMessage(msg string, maxLen int) string {
	if maxLen <= 0 {
		return msg
	}
	runes := []rune(msg)
	if len(runes) > maxLen {
		return string(runes[:maxLen]) + "..."
	}
	return msg
}
