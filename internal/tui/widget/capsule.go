package widget

import "github.com/nelvko/lazyclash/internal/tui/theme"

// Shape is chosen by the caller. The zero value keeps rectangular faces.
type Shape struct {
	Capsule     bool // The terminal has both Powerline semicircles.
	Decorations *Decorations
	// Segment padding uses blank cells even on text-only terminals.
	SegmentPadding *Decorations
}

// Each Powerline half occupies one of the control's existing padding cells.
func capsuleLeft(fill, surface string) string {
	return theme.Render("\ue0b6", fill, surface, false)
}

func capsuleRight(fill, surface string) string {
	return theme.Render("\ue0b4", fill, surface, false)
}
