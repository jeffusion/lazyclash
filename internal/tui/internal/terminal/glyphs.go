package terminal

import (
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// A text switch needs both Powerline semicircles.
type glyphCoverage struct {
	probe              glyphProbe
	pending, available glyphSet
}

type glyphSet uint8

const (
	leftHalf glyphSet = 1 << iota
	rightHalf
	semicircles = leftHalf | rightHalf
)

type glyphProbe uint8

const (
	probeSupport glyphProbe = iota + 1
	probeCoverage
	probeAfterGraphics
)

// OSC 7771 uses decimal codepoints. Glyph Protocol uses hex and requires a
// support reply before any query. DA1 ends discovery on other terminals.
func (g *glyphCoverage) query() tea.Cmd {
	g.probe = probeSupport
	return tea.Raw("\x1b]7771;?;57526;57524\x1b\\\x1b_25a1;s\x1b\\" + ansi.RequestPrimaryDeviceAttributes)
}

func glyphBit(s string, base int) glyphSet {
	cp, err := strconv.ParseUint(s, base, 32)
	if err != nil {
		return 0
	}
	switch cp {
	case 0xe0b6:
		return leftHalf
	case 0xe0b4:
		return rightHalf
	}
	return 0
}

func (g *glyphCoverage) update(msg tea.Msg) tea.Cmd {
	switch v := msg.(type) {
	case uv.UnknownOscEvent:
		if g.probe == probeSupport {
			g.oscCoverage(string(v))
		}
	case uv.PrimaryDeviceAttributesEvent:
		if g.probe == probeSupport {
			g.probe = 0
		}
	case uv.UnknownApcEvent:
		body, ok := strings.CutSuffix(string(v), "\x1b\\")
		if !ok {
			break
		}
		if g.probe == probeSupport && strings.HasPrefix(body, "\x1b_25a1;s;fmt=") {
			// Once the terminal offers coverage reports, require both halves.
			*g = glyphCoverage{probe: probeCoverage, pending: semicircles}
			return tea.Raw("\x1b_25a1;q;cp=e0b6\x1b\\\x1b_25a1;q;cp=e0b4\x1b\\")
		}
		if reply, ok := strings.CutPrefix(body, "\x1b_25a1;q;cp="); ok && g.probe == probeCoverage {
			g.coverage(reply)
		}
	}
	return nil
}

func (g *glyphCoverage) oscCoverage(event string) {
	reply, ok := strings.CutPrefix(event, "\x1b]7771;!")
	if !ok {
		return
	}
	body, ok := strings.CutSuffix(reply, "\x1b\\")
	if !ok {
		body, ok = strings.CutSuffix(reply, "\a")
	}
	if !ok || (body != "" && body[0] != ';') {
		return
	}
	// Missing codepoints can be omitted or leave an empty field.
	var found glyphSet
	for cp := range strings.SplitSeq(body, ";") {
		if cp == "" {
			continue
		}
		bit := glyphBit(cp, 10)
		if bit == 0 {
			return // A report for another query.
		}
		found |= bit
	}
	*g = glyphCoverage{available: found}
}

func (g *glyphCoverage) coverage(reply string) {
	cp, result, ok := strings.Cut(reply, ";")
	bit := glyphBit(cp, 16)
	if !ok || g.pending&bit == 0 {
		return
	}
	g.pending &^= bit
	// These codepoints are outside the registration block. Only the
	// regular font chain ("system") can provide them. Errors lack status.
	status, ok := strings.CutPrefix(result, "status=")
	if ok && slices.Contains(strings.Split(status, ","), "system") {
		g.available |= bit
	}
	if g.pending == 0 {
		g.probe = 0
	}
}
