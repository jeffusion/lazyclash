package tui

import (
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/tui/internal/terminal"
	"github.com/nelvko/lazyclash/internal/tui/widget"
)

func TestProxyCardEdgesIndependentOfGraphics(t *testing.T) {
	for _, height := range []int{17, 35, 36, 40} {
		m, _ := proxiesModel(t, 160, height)
		if height < 36 {
			if !strings.Contains(ansi.Strip(proxyTestGrid(t, &m, 130).Lines[2]), "▝▀") {
				t.Fatalf("height %d: rail stopped before the compact edge", height)
			}
			continue
		}
		for _, scaled := range []bool{false, true} {
			for _, node := range []int{0, 1} {
				frame := m.proxyFrame()
				frame.ScaledText = scaled
				text := frame.Node(0, node, 30)
				frame.Shape.Decorations = &widget.Decorations{}
				graphic := frame.Node(0, node, 30)
				resolved, painted := frame.Shape.Decorations.Resolve(strings.Join(graphic.Lines, "\n"))
				lines := strings.Split(resolved, "\n")
				if len(lines) != 4 || len(painted.Corners) != 4 || !reflect.DeepEqual(text.Targets, graphic.Targets) {
					t.Fatalf("height %d, scaled=%t, node %d: graphics changed layout or lost corners", height, scaled, node)
				}
				for _, y := range []int{0, 3} {
					if ansi.Strip(lines[y]) != ansi.Strip(text.Lines[y]) {
						t.Fatalf("scaled=%t, node %d: graphics changed the edge on row %d", scaled, node, y)
					}
				}
				if !scaled {
					top, bottom := "▗", "▝"
					if node != 0 {
						top, bottom = "▄", "▀"
					}
					if ansi.Strip(lines[0]) != top+strings.Repeat("▄", 29) || ansi.Strip(lines[3]) != bottom+strings.Repeat("▀", 29) {
						t.Fatalf("node %d: unscaled card does not have matching half-row edges", node)
					}
				}
			}
		}
	}
}

func TestProxyCardTextSizingRequiresSpaciousColorLayout(t *testing.T) {
	for _, height := range []int{16, 17, 24, 35, 36, 40} {
		m, _ := proxiesModel(t, 160, height)
		m.updateTerminalCapabilities(tea.EnvMsg{"TERM=xterm-256color"})
		old := m.View().Content
		grid := m.proxyFrame().Grid(130)
		total := m.total
		hover := m.proxyFrame().Node(0, 0, 30)
		m, _ = update(m, terminal.TextSizingMsg{})
		frame := m.proxyFrame()
		if !frame.ScaledText || grid != frame.Grid(130) || m.total != total {
			t.Fatalf("height %d: sizing changed grid geometry", height)
		}
		got := m.View().Content
		assertCanvas(t, got, 160, height)
		if height < 36 {
			if old != got {
				t.Fatalf("height %d: compact view changed", height)
			}
			continue
		}
		if !strings.Contains(got, "\x1b_LC-center;") || strings.Contains(got, "]LC-line-") {
			t.Fatalf("height %d: no two-row cells or unresolved labels", height)
		}
		for _, node := range []int{0, 1} {
			card := frame.Node(0, node, 30)
			if len(card.Lines) != 4 || !strings.HasPrefix(ansi.Strip(card.Lines[0]), []string{"▗▄", "▄▄"}[node]) ||
				!strings.HasPrefix(ansi.Strip(card.Lines[3]), []string{"▌ ", "  "}[node]) || strings.ContainsAny(ansi.Strip(card.Lines[3]), "▂▝▀") {
				t.Fatalf("height %d: wrong edges for card %d: %q", height, node, ansi.Strip(strings.Join(card.Lines, "\n")))
			}
			for _, line := range card.Lines {
				if ansi.StringWidth(line) != 30 {
					t.Fatalf("bad card width: %q", line)
				}
			}
			if node == 0 && !reflect.DeepEqual(hover.Targets, card.Targets) {
				t.Fatal("half-line placement changed card targets")
			}
			want := []string{"▌ HK 02", "  Shadowsocks · UDP"}[node]
			if !strings.HasPrefix(ansi.Strip(card.Lines[2]), want) {
				t.Fatalf("lost label %q", want)
			}
		}
		for _, profile := range []colorprofile.Profile{colorprofile.ANSI256, colorprofile.ANSI, colorprofile.ASCII} {
			m.colorProfile = profile
			m.layout()
			view := m.View().Content
			spacious := profile == colorprofile.ANSI256
			if strings.Contains(view, "LC-center;") != spacious || (m.proxyFrame().CardPadding() > 0) != spacious || strings.Contains(view, "LC-line-") {
				t.Fatalf("wrong text sizing for color profile %v", profile)
			}
		}
	}
}

func TestProxyScaledTextAndGraphicIconsAreIndependent(t *testing.T) {
	m, _ := proxiesModel(t, 160, 40)
	m.updateTerminalCapabilities(tea.EnvMsg{"TERM=xterm-kitty"})
	m.updateTerminalCapabilities(tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 12, CellHeight: 24})
	if strings.Contains(m.View().Content, "LC-center") || !strings.Contains(m.screen, "▝") {
		t.Fatal("Kitty images enabled sized text")
	}
	ref := findTarget(t, m, "proxies.reference.0.0")
	checkArrow := func(height int) {
		t.Helper()
		for _, img := range m.View().Images {
			if img.Y == ref.Y && img.X >= ref.X && img.X+img.Width <= ref.X+ref.W {
				if img.Height != height || img.Image.Bounds().Dy() != height*24 {
					t.Fatalf("bad reference arrow: %+v", img)
				}
				return
			}
		}
		t.Fatal("missing vector reference arrow")
	}
	checkArrow(1)
	m.updateTerminalCapabilities(terminal.TextSizingMsg{})
	checkArrow(2)
	m.updateTerminalCapabilities(tea.ImageSupportMsg{})
	if len(m.View().Images) != 0 || !strings.Contains(m.View().Content, "LC-center") {
		t.Fatal("loss of graphics disabled native text sizing")
	}
}

func TestProxyCenteredLongMemberLeavesReferenceTargetIntact(t *testing.T) {
	m, _ := proxiesModel(t, 160, 40)
	group := &m.snapshot.Groups[1]
	group.Now = strings.Repeat("香港🇭🇰 abc ", 6)
	group.All = append(group.All, group.Now)
	m.snapshot.Proxies[group.Now] = m.snapshot.Proxies["HK 02"]
	prepareProxyTestDirectory(&m)
	frame := m.proxyFrame()
	for width := 20; width < 67; width++ {
		frame.ScaledText = false
		normal := frame.Node(0, 0, width)
		frame.ScaledText = true
		spaced := frame.Node(0, 0, width)
		if !reflect.DeepEqual(normal.Targets, spaced.Targets) || ansi.Strip(normal.Lines[2]) != ansi.Strip(spaced.Lines[2]) {
			t.Fatalf("width %d moved the reference button or cropped the label: %q vs %q", width, ansi.Strip(normal.Lines[2]), ansi.Strip(spaced.Lines[2]))
		}
		canvas := terminal.PrepareCenteredText(strings.Join(spaced.Lines, "\n"))
		if strings.Count(canvas, "LC-center;") < 4 || strings.Contains(canvas, "香港") {
			t.Fatalf("width %d lost the centered label: %q", width, ansi.Strip(canvas))
		}
		for line := range strings.SplitSeq(canvas, "\n") {
			if ansi.StringWidth(line) != width {
				t.Fatalf("width %d changed: %q", width, line)
			}
		}
	}
}
