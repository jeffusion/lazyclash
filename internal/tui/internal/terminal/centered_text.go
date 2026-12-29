package terminal

import (
	"bytes"
	"encoding/hex"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// Keep real text and its blank second row through cropping, overlay composition
// and color conversion. Only complete pairs can occupy physical 2x2 cells.
const (
	lineMark   = "\x1b]LC-line-"
	lineTop    = lineMark + "t\a"
	lineBottom = lineMark + "b\a"
	lineEnd    = lineMark + "/\a"
)

// CenteredText marks one plain label and reserves the same width below it.
func CenteredText(text string) (top, bottom string) {
	width := ansi.StringWidth(text)
	blank := strings.Repeat(" ", width)
	if width < 2 || text == blank {
		return text, blank
	}
	return lineTop + text + lineEnd, lineBottom + blank + lineEnd
}

// PrepareCenteredText runs on the final canvas. When a pinned heading, a
// tooltip or a viewport edge takes either half, retain ordinary text. Never
// let a multi-row glyph draw into an unrelated cell on the following row.
func PrepareCenteredText(screen string) string {
	if !strings.Contains(screen, lineMark) {
		return screen
	}
	var parts []string
	var prev map[int]int
	for row := range strings.SplitSeq(screen, "\n") {
		var current map[int]int
		x := 0
		for {
			before, rest, ok := strings.Cut(row, lineMark)
			parts = append(parts, before)
			if !ok {
				break
			}
			x += ansi.StringWidth(before)
			tag, tail, _ := strings.Cut(rest, "\a")
			row = tail
			if tag != "t" && tag != "b" {
				continue
			}
			// Each label is a plain span. An intervening control means it
			// was split by an overlay, even if both outer marks survived.
			end := strings.IndexByte(row, ansi.ESC)
			if end <= 0 || !strings.HasPrefix(row[end:], lineEnd) {
				continue
			}
			text := row[:end]
			row = row[end+len(lineEnd):]
			width := ansi.StringWidth(text)
			if tag == "t" {
				if current == nil {
					current = make(map[int]int)
				}
				current[x] = len(parts)
			} else if i, found := prev[x]; found && ansi.StringWidth(parts[i]) == width && strings.Trim(text, " ") == "" {
				parts[i], text = centerCells(parts[i], text)
			}
			parts = append(parts, text)
			x += width
		}
		prev = current
		parts = append(parts, "\n")
	}
	return strings.Join(parts[:len(parts)-1], "")
}

// Ultraviolet drops OSC strings. It does preserve a terminated APC with the
// following glyph. Use a two-column space as one atomic diff unit, and carry
// only ASCII inside the APC (a UTF-8 continuation byte can look like ST).
const (
	cellMark = "\x1b_LC-center;"
	cellEnd  = "\x1b\\\u3000"
	covered  = cellMark + cellEnd

	maxTextBytes = 4096 // OSC 66 limit per escape sequence.
)

// Use an available space to align an odd narrow prefix with the next wide
// glyph (" US2香港" -> " U", "S2", "香", "港"). Keeping scripts separate
// avoids variable spacing when the terminal picks a different fallback font.
func alignWideGlyph(text string) bool {
	odd := false
	for len(text) > 0 && text[0] != ' ' {
		cluster, cells := ansi.FirstGraphemeCluster(text, ansi.GraphemeWidth)
		if cells != 1 {
			return cells == 2 && odd
		}
		odd = !odd
		text = text[len(cluster):]
	}
	return false
}

func centerCells(text, blank string) (string, string) {
	if !utf8.ValidString(text) || strings.IndexFunc(text, unicode.IsControl) >= 0 {
		return text, blank
	}
	var top, bottom strings.Builder
	left := len(blank)
	body := strings.TrimRight(text, " ")
	// Reserve one marker per two columns of content. Padding stays plain.
	pairs := (left - (len(text) - len(body)) + 1) / 2
	top.Grow(left + pairs*(len(covered)+1) + hex.EncodedLen(len(body)))
	bottom.Grow(left + pairs*len(covered))
	var encoded [32]byte
	for len(body) > 0 {
		if body[0] == ' ' && !alignWideGlyph(body[1:]) {
			top.WriteByte(' ')
			bottom.WriteByte(' ')
			body, left = body[1:], left-1
			continue
		}
		// Prefer a single wide cluster or two narrow clusters. Keep an
		// intervening wide cluster whole (e.g. A中B). OSC 66 permits w<=7.
		n, width := 0, 0
		for n < len(body) {
			cluster, cells := ansi.FirstGraphemeCluster(body[n:], ansi.GraphemeWidth)
			if cells < 1 || cells > 2 {
				return text, blank
			}
			if width+cells > 14 {
				break
			}
			n, width = n+len(cluster), width+cells
			if width%2 == 0 {
				break
			}
		}
		width += width % 2
		if width > left || n > maxTextBytes {
			return text, blank
		}
		top.WriteString(cellMark)
		top.WriteByte('0' + byte(width/2))
		top.Write(hex.AppendEncode(encoded[:0], []byte(body[:n])))
		top.WriteString(cellEnd)
		bottom.WriteString(covered)
		for i := 2; i < width; i += 2 {
			top.WriteString(covered)
			bottom.WriteString(covered)
		}
		body, left = body[n:], left-width
	}
	if left < 0 {
		return text, blank
	}
	top.WriteString(blank[:left])
	bottom.WriteString(blank[:left])
	return top.String(), bottom.String()
}

// The upper-left cell paints the entire block. Printing spaces on its lower
// row would make the terminal skip the block, shifting all following text.
// Advance over covered cells explicitly, including incremental repaints.
func writeCenteredCell(buf *bytes.Buffer, rest []byte) int {
	end := bytes.IndexByte(rest[len(cellMark):], ansi.ESC) + len(cellMark)
	if end < len(cellMark) || !bytes.HasPrefix(rest[end:], []byte(cellEnd)) {
		return 0
	}
	body := rest[len(cellMark):end]
	if len(body) == 0 {
		buf.WriteString("\x1b[2C")
	} else {
		if body[0] < '1' || body[0] > '7' || len(body) < 3 || len(body) > 1+maxTextBytes*2 {
			return 0
		}
		var decoded [32]byte
		plain, err := hex.AppendDecode(decoded[:0], body[1:])
		if err != nil || !utf8.Valid(plain) || bytes.IndexFunc(plain, unicode.IsControl) >= 0 {
			return 0
		}
		buf.WriteString("\x1b]66;s=2:n=1:d=2:v=2:w=")
		buf.WriteByte(body[0])
		buf.WriteByte(';')
		buf.Write(plain)
		buf.WriteString("\x1b\\")
		if body[0] > '1' {
			buf.WriteString(ansi.CursorBackward(int(body[0]-'1') * 2))
		}
	}
	return end + len(cellEnd)
}
