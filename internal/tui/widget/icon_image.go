package widget

import (
	"image"
	"image/color"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/tui/internal/graphics"
	"github.com/nelvko/lazyclash/internal/tui/theme"
)

// IconSet belongs to one TUI. Only built-in paths enter the cache. The
// masks are independent of color and survive theme, page and hover changes.
type IconSet struct {
	cell  image.Point
	masks map[iconKey]*image.Alpha
}

type iconKey struct {
	name   string
	size   int
	active bool
}

func iconSize(cell image.Point) int {
	return min(2*cell.X, cell.Y)
}

func CanDrawIcons(cell image.Point) bool {
	return cell.X >= 6 && cell.X <= 128 && cell.Y >= 12 && cell.Y <= 256
}

// ForCell replaces the cache on font changes. Previously published images
// keep their original masks, including while a renderer drains an old frame.
func (s *IconSet) ForCell(cell image.Point) *IconSet {
	if !CanDrawIcons(cell) {
		return nil
	}
	if s == nil || s.cell != cell {
		return &IconSet{cell, make(map[iconKey]*image.Alpha)}
	}
	return s
}

type IconFace struct {
	X, Y, Width int
	mark        int
	centered    bool
	mask        *image.Alpha
	ink         string
	tint        color.RGBA64
}

// icon marks only an explicit UI icon, never a match in a screen string.
// Delay drawing until after clipping, layout and overlays. If the slot is
// split, the unmodified text remains the fallback.
func (d *Decorations) icon(name, slot, ink string, active bool) string {
	if d == nil || d.Icons == nil {
		return slot
	}
	draw := iconPaths[name]
	return d.vector(name, slot, ink, active, draw)
}

func (d *Decorations) vector(name, slot, ink string, active bool, draw func(*graphics.Pen)) string {
	width := ansi.StringWidth(slot)
	if draw == nil || width < 1 {
		return slot
	}
	// Center artwork in padded buttons, keeping the entire fallback glyph
	// under it even for left alignment and odd padding around "A-Z".
	inset := 0
	if width > 3 {
		plain := ansi.Strip(slot)
		first := len(plain) - len(strings.TrimLeft(plain, " "))
		last := width - (len(plain) - len(strings.TrimRight(plain, " ")))
		span := max(2+width%2, last-first)
		inset = max(last-span, min(first, (width-span)/2))
		width = span
	}
	set := d.Icons
	size := min(width*set.cell.X, iconSize(set.cell))
	key := iconKey{name, size, active}
	mark := len(d.entries)
	return d.mark(slot, func(out *Painted, x, y int) {
		mask := set.mask(key, draw)
		out.Icons = append(out.Icons, IconFace{X: x + inset, Y: y, Width: width, mark: mark, mask: mask, ink: ink})
	})
}

func (s *IconSet) mask(key iconKey, draw func(*graphics.Pen)) *image.Alpha {
	if mask := s.masks[key]; mask != nil {
		return mask
	}
	weight := 1.95
	if key.active {
		weight = 2.5
	}
	mask := graphics.DrawMask(key.size, weight, draw)
	s.masks[key] = mask
	return mask
}

// Icon applies a UI glyph's vector shape in the existing label or button
// slot. Its caller owns the text fallback, foreground and hit region.
func (d *Decorations) Icon(glyph, slot, foreground string) string {
	return d.icon(glyph, slot, foreground, false)
}

// CenteredIcon keeps the same artwork, centered across the two rows of
// its text fallback. A clipped lower slot leaves the original icon in place.
func (d *Decorations) CenteredIcon(glyph, top, bottom, ink string) (string, string) {
	if d == nil || d.Icons == nil || iconPaths[glyph] == nil {
		return top, bottom
	}
	// An overlay can put a different icon in the very same columns.
	mark, w := len(d.entries), ansi.StringWidth(top)
	top = d.Icon(glyph, top, ink)
	return top, d.mark(bottom, func(out *Painted, x, y int) {
		for i := len(out.Icons) - 1; i >= 0; i-- {
			f := &out.Icons[i]
			if f.Y < y-1 {
				break
			}
			if f.mark == mark && f.Y == y-1 && f.X >= x && f.X+f.Width <= x+w {
				f.centered = true
				break
			}
		}
	})
}

func (f IconFace) Height() int {
	if f.centered {
		return 2
	}
	return 1
}

// TrailingIcon uses the existing separator and the last glyph of a link.
// Only the caller's explicit icon can be replaced, never the label itself.
func (d *Decorations) TrailingIcon(label, glyph, ink string) string {
	if d == nil || d.Icons == nil || glyph == "" {
		return label
	}
	if label == glyph {
		return d.Icon(glyph, glyph, ink)
	}
	slot := " " + glyph
	if title, ok := strings.CutSuffix(label, slot); ok {
		return title + d.Icon(glyph, slot, ink)
	}
	return label
}

// ChoicePrefix leaves the trailing space clear of the checkbox graphic.
func (d *Decorations) ChoicePrefix(prefix, foreground string) string {
	icon := strings.TrimSuffix(prefix, " ")
	return d.Icon(icon, icon, foreground) + prefix[len(icon):]
}

// PagePrefix reserves the same three cells for a two-cell vector icon and
// gap as for a Nerd Font glyph and its overhang. Basic navigation is text.
func (icons Icons) PagePrefix(d *Decorations, page string, active bool, foreground string) string {
	if icons == GraphicIcons {
		if fallback, ok := pageSymbols[page]; ok {
			return d.icon(page, fallback+" ", foreground, active) + " "
		}
	}
	if glyph := icons.Page(page, active); glyph != "" {
		return glyph + icons.LeadingGap()
	}
	return ""
}

// Heading reserves the title and all trailing controls before adding artwork.
func (icons Icons) Heading(d *Decorations, icon CardIcon, title, ink string, width int) string {
	if icons == GraphicIcons && ansi.StringWidth(title)+3 <= width {
		if name, ok := cardSymbols[icon]; ok {
			return d.icon(name, "  ", ink, false) + " " + title
		}
	}
	return icons.CardTitle(icon, title, width)
}

// A comparable image shares one Kitty upload across controls even when
// their background colors differ. Transparent pixels keep the cell's fill.
type iconImage struct {
	mask  *image.Alpha
	color color.RGBA64
	size  image.Point
}

func (f IconFace) color(profile colorprofile.Profile, light bool) color.RGBA64 {
	if f.tint.A != 0 {
		return f.tint
	}
	return rgba64(theme.ForegroundForProfile(lipgloss.Color(f.ink), profile, light))
}

func (f IconFace) Image(cell image.Point, profile colorprofile.Profile, light bool) tea.Image {
	img := iconImage{f.mask, f.color(profile, light), image.Pt(f.Width*cell.X, f.Height()*cell.Y)}
	return tea.Image{Image: img, X: f.X, Y: f.Y, Width: f.Width, Height: f.Height(), Fit: tea.FitStretch}
}

func (i iconImage) ColorModel() color.Model { return color.RGBA64Model }
func (i iconImage) Bounds() image.Rectangle { return image.Rectangle{Max: i.size} }
func (i iconImage) At(x, y int) color.Color { return i.RGBA64At(x, y) }
func (i iconImage) RGBA64At(x, y int) color.RGBA64 {
	s := i.mask.Rect.Dx()
	alpha := uint32(i.mask.AlphaAt(x-(i.size.X-s)/2, y-(i.size.Y-s)/2).A)
	tint := func(c uint16) uint16 { return uint16((uint32(c)*alpha + 127) / 255) }
	c := i.color
	return color.RGBA64{R: tint(c.R), G: tint(c.G), B: tint(c.B), A: tint(c.A)}
}
