package about

import (
	"image"
	"image/color"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/tui/internal/graphics"
	"github.com/nelvko/lazyclash/internal/tui/internal/sleepcat"
	"github.com/nelvko/lazyclash/internal/tui/internal/terminal"
	"github.com/nelvko/lazyclash/internal/tui/layout"
	"github.com/nelvko/lazyclash/internal/tui/theme"
	"github.com/nelvko/lazyclash/internal/tui/widget"
	"github.com/nelvko/lazyclash/internal/version"
)

type palette struct {
	bg, ink, soft, accent, key string
}

func (m *Model) palette() palette {
	// Fade the entire surround along with the sky.
	t := m.scene.Daylight()
	bg := m.scene.Background()
	if t == 5 {
		return palette{bg, "#fff9ff", "#fff4f3", "#fff6d3", "#532d50"}
	}
	if t == 6 {
		return palette{bg, "#130f28", "#241933", "#18123a", "#ffd9be"}
	}
	if m.scene.Daytime() {
		return palette{bg, "#12294c", "#334f78", "#01499a", "#c9e4ff"}
	}
	return palette{bg, "#e0eeff", "#adc3e5", "#6ad9ff", "#173459"}
}

func (m *Model) pixels() bool {
	return !m.noColor && m.profile >= colorprofile.ANSI256 && m.width >= 40 && m.height >= 8
}

func (m *Model) render() {
	if m.width < 1 || m.height < 1 {
		return
	}
	pixels := m.pixels()
	if !pixels || m.capabilities.ReducedMotion() {
		m.scene.Transition = 0
	}
	p := m.palette()
	colored := !m.noColor && m.profile >= colorprofile.ANSI256
	style := func(s, ink, bg string) string {
		if !colored {
			return s
		}
		return theme.Render(s, ink, bg, false)
	}
	var footer layout.Block
	name := "lazyclash"
	label := version.Display()
	if m.width < len(name)+1+len(label) {
		label = version.Current
	}
	if m.width >= len(name)+1+len(label) {
		name = style(name, p.ink, p.bg) + " " + style(label, p.accent, p.bg)
	}
	tagline := m.locale.T("about.tagline")
	if m.height >= 3 {
		if m.height >= 15 {
			footer.Blank()
		}
		if ansi.StringWidth(name)+ansi.StringWidth(tagline)+5 <= m.width {
			name += style("  ·  "+tagline, p.soft, p.bg)
			footer.Lines = append(footer.Lines, name)
		} else {
			footer.Lines = append(footer.Lines, name)
			if m.height >= 13 && ansi.StringWidth(tagline) <= m.width {
				footer.Lines = append(footer.Lines, style(tagline, p.soft, p.bg))
			}
		}
		if m.height >= 8 && m.width >= len(project) {
			footer.Lines = append(footer.Lines, style(project, p.soft, p.bg))
		}
		if m.height >= 13 {
			footer.Blank()
		}
	}
	if m.updateStatus != "" && m.height >= 8 {
		for line := range strings.SplitSeq(ansi.Hardwrap(m.updateStatus, m.width, true), "\n") {
			if len(footer.Lines) >= m.height-3 {
				break
			}
			footer.Lines = append(footer.Lines, style(line, p.accent, p.bg))
		}
	}
	footer.Append(m.keys(p, style))
	if m.height >= 26 || pixels && m.capabilities.CanRenderImages() && m.height >= 18 {
		footer.Blank()
	}

	space := m.height - len(footer.Lines)
	var body layout.Block
	illustrated := false
	if pixels {
		o := &m.scene
		// Leave room above the water for the stacked logo and face at 80 × 24.
		water := waterRows(space)
		o.Width, o.Height = m.width, space-water
		o.Indexed = m.profile == colorprofile.ANSI256
		var cat, sky layout.Region
		body, cat, sky, illustrated = m.artwork(*o, space)
		if !illustrated {
			body.Lines = append(sleepcat.Render(*o), sleepcat.Lake(*o, water)...)
			cat, sky = sleepcat.Regions(*o)
		}
		cat.ID, sky.ID = petID, skyID
		body.Targets = []layout.Region{cat, sky}
	} else if space > 0 {
		body = m.lineCat(space)
	}
	if !illustrated {
		m.animation = terminal.Animation{}
		m.illustration = sleepcat.Illustration{}
		m.halfStep = false
	}
	body.Append(footer)
	canvas := layout.Center(body, m.width, m.height)
	m.targets = canvas.Targets
	m.screen = style(strings.Join(canvas.Lines, "\n"), p.ink, p.bg)
	if colored {
		m.screen = theme.Adapt(m.screen, m.profile, false)
	}
}

func waterRows(height int) int {
	return min(height/5, max(2, height-18), max(0, height-14))
}

func (m *Model) artwork(o sleepcat.Options, space int) (layout.Block, layout.Region, layout.Region, bool) {
	var body layout.Block
	if !m.capabilities.CanRenderAt(0, space, m.height) {
		return body, layout.Region{}, layout.Region{}, false
	}
	cell := m.capabilities.CellSize()
	size := graphics.Fit(image.Pt(m.width, space), cell)
	water := waterRows(size.Y)
	o.Width, o.Height, o.Quiet = size.X, size.Y-water, m.capabilities.Remote()
	img, pet, orb := m.illustration.Draw(o, water, cell, m.halfStep)
	if img == nil {
		return body, layout.Region{}, layout.Region{}, false
	}
	m.animation.Snapshot(img, cell)
	// Match layout.Center's offsets so clicking the cat still works when
	// a large window leaves space around the illustration.
	m.animation.Origin = image.Pt((m.width-size.X)/2, (space-size.Y)/2)
	blank := strings.Repeat(" ", size.X)
	body.Lines = make([]string, size.Y)
	for i := range body.Lines {
		body.Lines[i] = blank
	}
	return body, pet, orb, true
}

func (m *Model) keys(p palette, style func(string, string, string) string) layout.Block {
	sky := "dashboard.setup.day"
	if m.scene.Light {
		sky = "dashboard.setup.night"
	}
	// Reserve the longer label in either direction so the clickable keys
	// stay under the pointer as the sky changes.
	width := max(ansi.StringWidth(m.locale.T("dashboard.setup.day")), ansi.StringWidth(m.locale.T("dashboard.setup.night")))
	labels := []string{m.locale.T("about.close"), layout.Pad(m.locale.T(sky), width), m.locale.T("dashboard.setup.pet")}
	if len(m.controls) > len(sceneControls) {
		labels = append(labels, m.locale.T("about.update"))
	}
	gap := "   "
	if m.width < 40 {
		gap = " "
	}
	// Keep the update label readable in compact drawers and narrow terminals.
	split := len(labels) > len(sceneControls) && ansi.StringWidth(strings.Join(labels, gap))+4*len(labels) > m.width && m.height >= 8
	first := labels
	if split {
		first = labels[:len(sceneControls)]
	}
	compact := ansi.StringWidth(strings.Join(first, gap))+4*len(first) > m.width
	var lines []string
	var row string
	var hits []layout.Region
	for i, c := range m.controls {
		if split && c.id == updateID {
			lines = append(lines, row)
			row = ""
			compact = ansi.StringWidth(labels[i])+4 > m.width
		}
		k := c.Help().Key
		if m.width >= 11 {
			if c.id == m.focus {
				k = "[" + k + "]"
			} else {
				k = " " + k + " "
			}
		}
		face := style(k, p.accent, p.key)
		if c.id == m.focus {
			face = style(k, p.bg, p.accent)
		} else if c.id == m.hover {
			face = style(k, p.bg, p.ink)
		}
		if !compact {
			face += style(" "+labels[i], p.ink, p.bg)
		}
		if row != "" {
			row += gap
		}
		hits = append(hits, layout.Region{ID: c.id, Y: len(lines), X: ansi.StringWidth(row), W: ansi.StringWidth(face), H: 1})
		row += face
	}
	return layout.Block{Lines: append(lines, row), Targets: hits}
}

func (m *Model) lineCat(height int) layout.Block {
	face, mark := "(-.-)", "z"
	if m.scene.Pet > 0 {
		face, mark = "(^.^)", "~"
	}
	if m.width < 22 || height < 5 {
		return layout.Block{Lines: []string{face}, Targets: []layout.Region{{ID: petID, W: 5, H: 1}}}
	}
	sky, light := "    .     *         ) ", "       "+mark+"          *   "
	if m.scene.Light {
		sky, light = "    _     _       \\|/ ", "       "+mark+"         -O-  "
	}
	lines := []string{
		sky, light,
		"    /\\_/\\______   __  ",
		"    " + face + "      \\ / _) ",
		"   (___/___)____)_/   ",
	}
	return layout.Block{Lines: lines, Targets: []layout.Region{{ID: skyID, X: 16, W: 6, H: 2}, {ID: petID, X: 3, Y: 2, W: 18, H: 3}}}
}

func (m *Model) keyImages(images []tea.Image) []tea.Image {
	if !m.animation.Active() {
		return images
	}
	p := m.palette()
	resolve := func(token string) color.Color { return m.profile.Convert(lipgloss.Color(token)) }
	// The two artwork hit boxes come before the footer controls.
	for _, r := range m.targets[min(2, len(m.targets)):] {
		if r.H != 1 || r.W < 3 || r.ID == m.focus || !m.capabilities.CanRenderAt(r.Y, 1, m.height) {
			continue
		}
		fill := p.key
		if r.ID == m.hover {
			fill = p.ink
		}
		images = widget.AppendButtonCorners(images, r.X, r.Y, 3, m.capabilities.CellSize(), resolve(p.bg), resolve(fill))
	}
	return images
}
