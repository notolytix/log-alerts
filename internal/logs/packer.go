package logs

import "strings"

const (
	codeFenceOpen  = "\n```\n"
	codeFenceClose = "```\n"
)

type packer struct {
	maxLen     int
	openRunes  int
	closeRunes int
	messages   []string
	cur        strings.Builder
	curLen     int
}

func newPacker(maxLen int) *packer {
	return &packer{
		maxLen:     maxLen,
		openRunes:  len([]rune(codeFenceOpen)),
		closeRunes: len([]rune(codeFenceClose)),
	}
}

func (p *packer) flush() {
	if p.cur.Len() == 0 {
		return
	}
	p.messages = append(p.messages, strings.TrimRight(p.cur.String(), "\n"))
	p.cur.Reset()
	p.curLen = 0
}

func (p *packer) writeBlock(blk LogBlock) {
	contSuffix := ""
	// Worst-case room for a single line: a fresh message holding only the
	// continued header and both code fences. Lines longer than that are
	// hard-split, otherwise writeLines would emit a message over maxLen and
	// Google Chat would reject it.
	capacity := p.maxLen - (len([]rune(blk.Header+" ++")) + p.openRunes + p.closeRunes)
	lines := splitLongLines(blk.Lines, capacity)
	lineIdx := 0
	for lineIdx < len(lines) {
		hdr := blk.Header + contSuffix
		hdrRunes := len([]rune(hdr))
		sectionOverhead := hdrRunes + p.openRunes + p.closeRunes
		firstLineRunes := len([]rune(lines[lineIdx]))
		// Start a new message unless the section header and at least its
		// first line fit into the current one; a header-only section would
		// otherwise force-write that line past maxLen.
		if p.curLen > 0 && p.curLen+sectionOverhead+firstLineRunes > p.maxLen {
			p.flush()
		}
		fresh := p.curLen == 0
		p.cur.WriteString(hdr)
		p.cur.WriteString(codeFenceOpen)
		p.curLen += hdrRunes + p.openRunes

		lineIdx = p.writeLines(lines, lineIdx, fresh)

		p.cur.WriteString(codeFenceClose)
		p.curLen += p.closeRunes
		if lineIdx < len(lines) {
			p.flush()
			contSuffix = " ++"
		}
	}
}

// splitLongLines hard-splits any line longer than capacity runes into
// newline-terminated chunks of at most capacity runes each.
func splitLongLines(lines []string, capacity int) []string {
	if capacity < 2 {
		return lines
	}
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		runes := []rune(line)
		for len(runes) > capacity {
			out = append(out, string(runes[:capacity-1])+"\n")
			runes = runes[capacity-1:]
		}
		out = append(out, string(runes))
	}
	return out
}

// writeLines appends lines until the message is full. force is set when the
// message holds nothing but this section's header: only then may the first
// line be written past maxLen, as a last-resort progress guarantee for lines
// that splitLongLines could not split (degenerate capacity).
func (p *packer) writeLines(lines []string, start int, force bool) int {
	wroteAny := false
	for i := start; i < len(lines); i++ {
		lineRunes := len([]rune(lines[i]))
		if p.curLen+lineRunes+p.closeRunes > p.maxLen {
			if !wroteAny && force {
				p.cur.WriteString(lines[i])
				p.curLen += lineRunes
				return i + 1
			}
			return i
		}
		p.cur.WriteString(lines[i])
		p.curLen += lineRunes
		wroteAny = true
	}
	return len(lines)
}
