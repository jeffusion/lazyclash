package widget

import (
	"image/color"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// ButtonFace covers only the padding cells a widget reserves. A nil side
// joins the adjacent segment without drawing a cap. A field can put its
// disclosure arrow on the right cap, in the existing icon cell.
type ButtonFace struct {
	X, Y, Width       int
	Left, Right, Fill color.Color
	Capsule           bool
	Padding           *segmentPadding
	rounding          float64
	arrow             color.Color
	up                bool
}

func (d *Decorations) face(text string, f ButtonFace) string {
	if d == nil || f.Left == nil && f.Right == nil {
		return text
	}
	f.Width = ansi.StringWidth(text)
	if f.Width < 3 {
		return text
	}
	return d.mark(text, func(out *Painted, x, y int) {
		placed := f
		placed.X, placed.Y = x, y
		out.Faces = append(out.Faces, placed)
	})
}

func (d *Decorations) capsule(face, fill, left, right string) string {
	return d.face(face, capsuleFace(fill, left, right))
}

func capsuleFace(fill, left, right string) ButtonFace {
	b := ButtonFace{Fill: lipgloss.Color(fill), Capsule: true}
	if left != "" {
		b.Left = lipgloss.Color(left)
	}
	if right != "" {
		b.Right = lipgloss.Color(right)
	}
	return b
}
