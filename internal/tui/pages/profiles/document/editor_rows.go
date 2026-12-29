package document

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// rowIndex maps logical lines to byte and soft-wrapped offsets. Rebuild
// it only when a window needs new bounds after an edit or resize.
type rowIndex struct {
	value   string
	width   int
	starts  []int
	display []int
	// Only very long logical lines need byte offsets for individual wraps.
	wraps map[int][]int
	// Scrolling checks the clipped ends of both the draft and its
	// preview. Remember the last two at this width until the next edit.
	tails [2]struct {
		text   string
		height int
	}
}

func (r *rowIndex) tailHeight(text string) int {
	for _, tail := range r.tails {
		if tail.height > 0 && tail.text == text {
			return tail.height
		}
	}
	r.tails[1] = r.tails[0]
	h := wrappedHeight(text, r.width)
	r.tails[0].text, r.tails[0].height = text, h
	return h
}

func (r *rowIndex) rowAt(y int) int {
	r.top(min(len(r.starts), y+1))
	return max(0, min(len(r.starts)-1, sort.SearchInts(r.display, y+1)-1))
}

// Each logical row occupies at least one screen row. Only measure the
// prefix needed for the requested position, even in a narrow terminal.
func (r *rowIndex) top(row int) int {
	for len(r.display) <= row {
		i := len(r.display) - 1
		end := len(r.value)
		if i+1 < len(r.starts) {
			end = r.starts[i+1] - 1
		}
		line := r.value[r.starts[i]:end]
		var h int
		if len(line) >= longLineSize {
			if r.wraps == nil {
				r.wraps = make(map[int][]int)
			}
			offsets := []int{0}
			h = scanWrappedRows(line, r.width, func(offset int) {
				offsets = append(offsets, offset)
			})
			r.wraps[i] = offsets
		} else {
			h = wrappedHeight(line, r.width)
		}
		r.display = append(r.display, r.display[i]+h)
	}
	return r.display[row]
}

func (e *Editor) indexRows() *rowIndex {
	return e.indexFor(e.Value())
}

// A word edit can install new text and a new window together. The old
// line count is only a capacity hint for the replacement document.
func (e *Editor) indexFor(value string) *rowIndex {
	width := e.Width()
	if r := e.index; r != nil && r.value == value && r.width == width {
		return r
	}
	r := &rowIndex{value: value, width: width, starts: make([]int, 0, e.LineCount()), display: make([]int, 1, e.LineCount()+1)}
	start := 0
	for line := range strings.SplitSeq(value, "\n") {
		r.starts = append(r.starts, start)
		start += len(line) + 1
	}
	e.index = r
	return r
}

// Characters in the basic CJK unified ideographs block are letters
// with a width of two cells and a UTF-8 length of three bytes.
func basicHan(r rune) bool {
	return r >= 0x4e00 && r <= 0x9fff
}

func startsHan(s string) bool {
	if len(s) < 3 || s[0] < 0xe4 || s[0] > 0xe9 {
		return false
	}
	r, _ := utf8.DecodeRuneInString(s)
	return basicHan(r)
}

// Count Bubbles v2.2.2 soft wraps without constructing a second textarea
// for every distinct line. A space commits the pending word. An unbroken
// word is split when another cell of its last grapheme's width won't fit.
// The cursor needs its own row when the final line is full.
func wrappedHeight(line string, width int) int {
	return scanWrappedRows(line, width, nil)
}

// A wrap can move the entire pending word to the next row. Record the
// start of that word, not the grapheme which triggered the wrap.
func scanWrappedRows(line string, width int, next func(int)) int {
	if len(line) < width || width < 1 {
		return 1
	}
	rows, used, word := 1, 0, 0
	text, size, start := line, len(line), 0
	// Bubbles walks graphemes but tests the pending word with
	// uniseg.StringWidth. The latter can count an Indic consonant
	// together with a preceding pictograph. Recheck only at a
	// possible wrap or word end, preserving whole graphemes.
	checkWidth := false
	wrap := func(offset int) {
		rows++
		if next != nil {
			next(offset)
		}
	}
	state := -1
	for len(line) > 0 {
		before := size - len(line)
		// At the start of a word, each full row of single-cell ASCII
		// characters ends at a known byte offset, even after indentation.
		if before == start && len(line) >= longLineSize {
			if n := asciiWordPrefix(line); n > 0 {
				line, state = line[n:], -1
				for n >= width {
					if used > 0 {
						wrap(start)
					}
					used = width
					start += width
					n -= width
				}
				word = n
				continue
			}
		}
		cells, space := 1, line[0] == ' '
		if plainASCII(line) {
			line = line[1:]
			state = -1
		} else {
			var n int
			cells, n, space, state = clusterCells(line, state)
			if !space && !checkWidth && n > 1 && !startsHan(line) {
				r, _ := utf8.DecodeRuneInString(line)
				checkWidth = unicode.Is(unicode.Lo, r)
			}
			line = line[n:]
		}
		consumed := size - len(line)
		if space {
			if checkWidth {
				word = uniseg.StringWidth(text[start:before])
			}
			if used+word+1 > width {
				wrap(start)
				used = 0
			} else if checkWidth && used > 0 {
				// After committing the word, Bubbles measures it again
				// with a preceding space in the nonempty row.
				word = uniseg.StringWidth(" "+text[start:before]) - 1
			}
			used += word + 1
		} else {
			word += cells
			if checkWidth && (word+cells > width || len(line) == 0) {
				word = uniseg.StringWidth(text[start:consumed])
			}
			if word+cells <= width {
				continue
			}
			if used > 0 {
				wrap(start)
			}
			used = word
		}
		word, checkWidth, start = 0, false, consumed
	}
	if used+word > width {
		wrap(start)
	} else if used+word == width {
		wrap(size)
	}
	return rows
}

// Leave the last ASCII character before a possible combining mark
// or variation selector for the regular grapheme scanner.
func asciiWordPrefix(text string) int {
	n := 0
	for n < len(text) && text[n] > ' ' && text[n] <= '~' {
		n++
	}
	if n > 0 && n < len(text) && text[n] >= utf8.RuneSelf {
		n--
	}
	return n
}

func plainASCII(line string) bool {
	return line[0] >= ' ' && line[0] <= '~' && (len(line) == 1 || line[1] < utf8.RuneSelf)
}

// Basic ideographs do not join a preceding ASCII or basic ideograph.
// Combining marks and variation selectors require the full scanner.
func clusterCells(line string, state int) (cells, size int, space bool, next int) {
	if line[0] >= ' ' && line[0] <= '~' && startsHan(line[1:]) {
		return 1, 1, line[0] == ' ', -1
	}
	if startsHan(line) && (len(line) == 3 || line[3] < utf8.RuneSelf || startsHan(line[3:])) {
		return 2, 3, false, -1
	}
	// Only the grapheme and its width are needed here. Start fresh at a
	// known boundary: carrying FirstGraphemeClusterInString's packed state
	// can join an Indic consonant to an unrelated regional indicator.
	r, n := utf8.DecodeRuneInString(line)
	if state < 0 {
		cluster, _, width, _ := uniseg.FirstGraphemeClusterInString(line, -1)
		if width > 0 {
			return width, len(cluster), n == len(cluster) && unicode.IsSpace(r), -1
		}
	}
	// A zero-width cluster may be a control. The next cluster can then
	// depend on the preceding break, so keep the same state as Bubbles.
	cluster, _, boundaries, next := uniseg.StepString(line, state)
	cells = boundaries >> uniseg.ShiftWidth
	if cells > 0 {
		next = -1
	}
	return cells, len(cluster), n == len(cluster) && unicode.IsSpace(r), next
}

func (r *rowIndex) part(first, end int) editorWindow {
	lo, hi := r.starts[first], len(r.value)
	if end < len(r.starts) {
		hi = r.starts[end] - 1
	}
	return editorWindow{prefix: r.value[:lo], suffix: r.value[hi:], value: r.value, local: r.value[lo:hi], first: first, trailing: len(r.starts) - end, visual: r.top(first)}
}
