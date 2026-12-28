package widget

import (
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Decorations belongs to a single layout pass. Pages may measure, wrap,
// reposition or discard a control before its final position is known.
// These spans travel with the text without entering mouse and focus lists.
type Decorations struct {
	SquareSwitches bool
	ReducedMotion  bool
	BusyFrame      string
	Icons          *IconSet
	entries        []decoration
}

type decoration struct {
	text  string
	place func(*Painted, int, int)
}

type Painted struct {
	Icons    []IconFace
	Corners  []GridCorner
	Frames   []FieldFrame
	Switches []SwitchFace
	Meters   []Meter
	Faces    []ButtonFace
	rails    []segmentRail
}

type Meter struct {
	Progress
	Fraction float64
	X, Y     int
	tab      tabMark
}

// Resolve consumes these private, zero-width layout marks, including orphans
// left by clipping, before handing the clean text layer to Bubble Tea.
const drawMark = "\x1b]lazyclash-draw="

func (d *Decorations) mark(face string, place func(*Painted, int, int)) string {
	id := strconv.Itoa(len(d.entries)) + "\a"
	d.entries = append(d.entries, decoration{ansi.Strip(face), place})
	return drawMark + id + face + drawMark + "/" + id
}

func (d *Decorations) meter(m Meter, face string) string {
	if d == nil {
		return face
	}
	m.Decorations = nil
	return d.mark(face, func(out *Painted, x, y int) {
		placed := m
		placed.X, placed.Y = x, y
		out.Meters = append(out.Meters, placed)
	})
}

func (d *Decorations) Resolve(screen string) (string, Painted) {
	var visible Painted
	if d == nil || !strings.Contains(screen, drawMark) {
		return screen, visible
	}
	rows := strings.Split(screen, "\n")
	for y, line := range rows {
		if !strings.Contains(line, drawMark) {
			continue
		}
		var clean strings.Builder
		// An icon can sit inside a rounded button or input. Pair by id so
		// an orphan left by clipping never closes a neighboring decoration.
		type span struct{ id, start int }
		var local [4]span
		stack := local[:0]
		for {
			before, rest, ok := strings.Cut(line, drawMark)
			clean.WriteString(before)
			if !ok {
				break
			}
			var tag string
			tag, line, ok = strings.Cut(rest, "\a")
			if !ok {
				break
			}
			tag, end := strings.CutPrefix(tag, "/")
			id, err := strconv.Atoi(tag)
			if err != nil || id < 0 || id >= len(d.entries) {
				continue
			}
			if !end {
				stack = append(stack, span{id, clean.Len()})
				continue
			}
			if len(stack) == 0 || stack[len(stack)-1].id != id {
				continue
			}
			start := stack[len(stack)-1].start
			stack = stack[:len(stack)-1]
			entry := d.entries[id]
			if ansi.Strip(clean.String()[start:]) == entry.text {
				entry.place(&visible, ansi.StringWidth(clean.String()[:start]), y)
			}
		}
		rows[y] = clean.String()
	}
	for _, rail := range visible.rails {
		rail.resolve(rows, &visible)
	}
	visible.rails = nil
	return strings.Join(rows, "\n"), visible
}
