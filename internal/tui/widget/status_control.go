package widget

import (
	"cmp"
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/tui/theme"
)

// StatusControl renders a labeled status, not an input handler. Only Toggle
// supplies switch intent. Waiting marks an observation without blocking input.
type StatusControl struct {
	Icons                             Icons
	Decorations                       *Decorations
	MessageIcon                       string
	HintKey                           string
	Toggle                            Switch
	OnLabel, OffLabel, Message, Color string
	Waiting                           bool
}

// Label omits all status glyphs.
func (s StatusControl) Label() string {
	_, label, _ := s.parts()
	return label
}

// Summary shares the status color and waiting indicator across network rows.
// Only standalone controls need the extra on/off glyph.
func (s StatusControl) Summary() (string, string) {
	icon, label, ink := s.parts()
	if s.Waiting || s.Toggle.Pending {
		label = s.prefix(icon, ink) + label
	}
	return label, ink
}

func (s StatusControl) StatusFace() (string, string) {
	icon, label, ink := s.parts()
	return s.prefix(icon, ink) + label, ink
}

func (s StatusControl) prefix(icon, ink string) string {
	if icon == "" {
		return ""
	}
	if icon == IconWaiting && s.Decorations != nil && s.Decorations.BusyFrame != "" {
		slot := s.Icons.Glyph(icon) + s.Icons.LeadingGap()
		return s.Decorations.activity(s.Decorations.BusyFrame, slot, ink)
	}
	return s.Decorations.Icon(icon, s.Icons.Glyph(icon), ink) + s.Icons.LeadingGap()
}

func (s StatusControl) parts() (string, string, string) {
	// Strip terminal controls and collapse whitespace before measuring or styling.
	label := func(value string) string {
		words := strings.FieldsFunc(ansi.Strip(value), func(r rune) bool {
			return unicode.IsSpace(r) || unicode.IsControl(r)
		})
		return strings.Join(words, " ")
	}
	message := label(s.Message)
	switch {
	case s.Toggle.Pending || s.Waiting:
		return IconWaiting, cmp.Or(message, "切换中…"), cmp.Or(s.Color, theme.Accent)
	case message != "":
		return s.messageIcon(), message, cmp.Or(s.Color, theme.Disabled)
	case s.Toggle.On:
		return IconOn, cmp.Or(label(s.OnLabel), "已开启"), cmp.Or(s.Color, theme.Success)
	default:
		return IconOff, cmp.Or(label(s.OffLabel), "已关闭"), cmp.Or(s.Color, theme.Muted)
	}
}

// Keep the original plain-terminal symbols independent of translated text.
func (s StatusControl) messageIcon() string {
	if s.Icons == BasicIcons {
		switch s.MessageIcon {
		case IconUnavailable:
			return "?"
		case IconOff:
			return "−"
		}
	}
	return s.MessageIcon
}
