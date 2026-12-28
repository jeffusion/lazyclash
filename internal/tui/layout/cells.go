package layout

import (
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

// Crop and Wrap operate on display cells rather than bytes or runes.
// Hard wrapping also keeps unbroken URLs and CJK text inside their container.
func Crop(s string, w int) string {
	if w <= 0 {
		return ""
	}
	return ansi.Truncate(s, w, "…")
}
func Pad(s string, w int) string {
	if w <= 0 {
		return ""
	}
	width := ansi.StringWidth(s)
	if width > w {
		s = Crop(s, w)
		width = ansi.StringWidth(s)
	}
	return s + strings.Repeat(" ", max(0, w-width))
}
func Wrap(s string, w int) string {
	if w <= 0 {
		return ""
	}
	lines := strings.Split(ansi.Wrap(s, w, "/"), "\n")
	for i := range lines {
		lines[i] = Crop(lines[i], w)
	}
	return strings.Join(lines, "\n")
}

// overlay places an ANSI-styled box on an existing terminal-sized canvas.
// Negative coordinates and partial wide characters are clipped by cell width.
// width/height describe the resulting canvas, not the size of the box.
func Overlay(base, box string, x, y, width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	rows := strings.Split(base, "\n")
	result := make([]string, height)
	for i := range result {
		if i < len(rows) {
			result[i] = Pad(rows[i], width)
		} else {
			result[i] = strings.Repeat(" ", width)
		}
	}
	PutRows(result, x, y, box, width)
	return strings.Join(result, "\n")
}

func PutRows(rows []string, x, y int, s string, width int) {
	row := y - 1
	for line := range strings.SplitSeq(s, "\n") {
		row++
		if row < 0 || row >= len(rows) || x >= width {
			continue
		}
		start := max(0, x)
		lineWidth := ansi.StringWidth(line)
		end := min(width, x+lineWidth)
		if end <= start {
			continue
		}
		fragment := line
		if start != x || end-x != lineWidth {
			fragment = Slice(line, start-x, end-x)
		}
		left := Slice(rows[row], 0, start)
		right := Slice(rows[row], end, width)
		rows[row] = left + fragment + right
	}
}

// Slice preserves the exact cell coordinates of a styled line. A wide
// grapheme cut by either edge becomes spaces in the cells that remain visible.
func Slice(s string, start, end int) string {
	if end <= start {
		return ""
	}
	fragment := ansi.Cut(s, start, end)
	// Cut keeps a glyph crossing the left edge and drops one crossing the
	// right. Replace either glyph inside its original style so a partial
	// cell keeps the background of the card underneath an overlay.
	n := ansi.StringWidth(fragment)
	if start > 0 && ansi.StringWidth(ansi.Cut(s, 0, start)) < start ||
		n < end-start && ansi.StringWidth(s) > end {
		fragment = ansi.Cut(blankCrossingGlyphs(s, start, end), start, end)
	} else if n == end-start {
		return fragment
	}
	return Pad(fragment, end-start)
}

func blankCrossingGlyphs(s string, start, end int) string {
	var out strings.Builder
	var state byte
	x, from := 0, 0
	for i := 0; i < len(s) && x < end; {
		_, width, consumed, next := ansi.DecodeSequence(s[i:], state, nil)
		if x < start && x+width > start || x+width > end {
			out.WriteString(s[from:i])
			out.WriteString(strings.Repeat(" ", width))
			from = i + consumed
		}
		x, i, state = x+width, i+consumed, next
	}
	if from == 0 {
		return s
	}
	out.WriteString(s[from:])
	return out.String()
}

func Clean(s string) string {
	// Hosts, ports and identifiers are usually already printable ASCII.
	for i := range len(s) {
		if s[i] < ' ' || s[i] > '~' {
			return cleanControls(s)
		}
	}
	return s
}

func cleanControls(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, ansi.Strip(s))
}

// The right-hand value shares the card controls' right margin.
func Pair(left, right string, width int) string {
	if right == "" {
		return Crop(left, width)
	}
	right = Crop(right, width)
	available := width - ansi.StringWidth(right)
	return Pad(Crop(left, max(0, available-1)), available) + right
}

// CleanMultiline preserves line breaks and indentation in text displayed in the terminal.
func CleanMultiline(value string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' {
			return r
		}
		if r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, ansi.Strip(value))
}
