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
	lineIdx := 0
	for lineIdx < len(blk.Lines) {
		hdr := blk.Header + contSuffix
		hdrRunes := len([]rune(hdr))
		sectionOverhead := hdrRunes + p.openRunes + p.closeRunes
		if p.curLen+sectionOverhead > p.maxLen && p.curLen > 0 {
			p.flush()
		}
		p.cur.WriteString(hdr)
		p.cur.WriteString(codeFenceOpen)
		p.curLen += hdrRunes + p.openRunes

		lineIdx = p.writeLines(blk.Lines, lineIdx)

		p.cur.WriteString(codeFenceClose)
		p.curLen += p.closeRunes
		if lineIdx < len(blk.Lines) {
			p.flush()
			contSuffix = " ++"
		}
	}
}

func (p *packer) writeLines(lines []string, start int) int {
	wroteAny := false
	for i := start; i < len(lines); i++ {
		lineRunes := len([]rune(lines[i]))
		if p.curLen+lineRunes+p.closeRunes > p.maxLen {
			if !wroteAny {
				// force-write to avoid an infinite loop on an oversized line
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
