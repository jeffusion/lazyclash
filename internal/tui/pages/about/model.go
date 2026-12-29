// Package about owns the interactive, read-only lazyclash About page.
package about

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/nelvko/lazyclash/internal/i18n"
	"github.com/nelvko/lazyclash/internal/prefs"
	"github.com/nelvko/lazyclash/internal/tui/internal/shortcuts"
	"github.com/nelvko/lazyclash/internal/tui/internal/sleepcat"
	"github.com/nelvko/lazyclash/internal/tui/internal/terminal"
	"github.com/nelvko/lazyclash/internal/tui/layout"
	"github.com/nelvko/lazyclash/internal/tui/theme"
	"github.com/nelvko/lazyclash/internal/version"
)

const (
	project       = version.ProjectURL
	frameInterval = time.Second / 8
	closeID       = "close"
	skyID         = "sky"
	petID         = "pet"
	updateID      = "update"
)

// Keyboard shortcuts, Tab order and clickable keycaps share one control list.
type control struct {
	id string
	shortcuts.Command
}

var sceneControls = []control{
	{closeID, shortcuts.CloseAbout},
	{skyID, shortcuts.ToggleSky},
	{petID, shortcuts.PetCat},
}

// Print never enters the alternate screen, reads input or produces ANSI.
func Print(out io.Writer, locale i18n.Localizer) error {
	_, err := fmt.Fprintf(out, "lazyclash %s\n%s\n%s\n", version.Display(), locale.T("about.tagline"), project)
	return err
}

// Run hosts the same page without the dashboard or a running instance.
func Run(ctx context.Context, in io.Reader, out io.Writer, locale i18n.Localizer, preference string) error {
	env := theme.ColorEnvironment(os.Environ())
	model := New(locale, preference, colorprofile.Env(env), env.Getenv("NO_COLOR") != "")
	_, err := terminal.NewProgramWithInput(model, in, out,
		tea.WithEnvironment(env), tea.WithContext(ctx), tea.WithoutSignalHandler()).Run()
	return err
}

type Model struct {
	locale                                   i18n.Localizer
	profile                                  colorprofile.Profile
	noColor, auto, blurred, pending, covered bool
	width, height                            int
	scene                                    sleepcat.Options
	capabilities                             terminal.Capabilities
	illustration                             sleepcat.Illustration
	animation                                terminal.Animation
	halfStep                                 bool
	focus, hover                             string
	screen                                   string
	targets                                  []layout.Region
	controls                                 []control
	updateStatus                             string
	CheckRequested                           bool
}

// Tick belongs to a single visit. A late tick from the previous page must
// never start a second animation loop after a quick close and reopen.
type Tick struct{ owner *Model }

func New(locale i18n.Localizer, preference string, profile colorprofile.Profile, noColor bool) *Model {
	return &Model{
		locale: locale, profile: profile, noColor: noColor, auto: preference == prefs.ThemeAuto,
		controls: sceneControls,
		scene:    sleepcat.Options{Light: preference == prefs.ThemeLight},
	}
}

// UseTerminal shares the host's probe, including late protocol and font changes.
func (m *Model) UseTerminal(c terminal.Capabilities) {
	m.capabilities = c
	m.render()
}

// EnableUpdates adds the dashboard action. Standalone "lazyclash about" stays offline.
func (m *Model) EnableUpdates() {
	m.controls = append(slices.Clone(sceneControls), control{updateID, shortcuts.CheckUpdate})
}

func (m *Model) SetUpdateStatus(status string) {
	m.updateStatus = status
	m.render()
}

// SetReleaseNotes freezes the backdrop while the host owns the screen.
// Focus and cover are independent: dismissing while blurred must stay idle.
func (m *Model) SetReleaseNotes(open bool, status string) tea.Cmd {
	m.covered, m.updateStatus = open, status
	return m.refresh()
}

func (m *Model) Init() tea.Cmd {
	if m.auto {
		return tea.RequestBackgroundColor
	}
	return nil
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	closed, cmd := m.Handle(msg)
	if closed {
		return m, tea.Quit
	}
	return m, cmd
}

// Handle leaves closing to the host so the dashboard can restore its
// original scroll position and focus without quitting the whole program.
func (m *Model) Handle(msg tea.Msg) (closed bool, cmd tea.Cmd) {
	m.CheckRequested = false
	action := ""
	switch v := msg.(type) {
	case tea.EnvMsg:
		probe := m.capabilities.Probe(v, terminal.ImagesOnly, m.noColor)
		return false, tea.Batch(probe, m.refresh())
	case tea.ImageSupportMsg, tea.ModeReportMsg:
		m.capabilities.Update(v)
	case tea.WindowSizeMsg:
		m.width, m.height = max(1, v.Width), max(1, v.Height)
	case tea.ColorProfileMsg:
		m.profile = v.Profile
	case tea.BackgroundColorMsg:
		if !m.auto || v.Color == nil {
			return false, nil
		}
		m.scene.Light = !v.IsDark()
	case tea.BlurMsg:
		m.blurred = true
		return false, nil
	case tea.FocusMsg:
		m.blurred = false
	case Tick:
		if v.owner != m || !m.pending {
			return false, nil
		}
		m.pending = false
		if m.blurred || m.covered || m.capabilities.ReducedMotion() && m.scene.Pet == 0 {
			return false, nil
		}
		m.advance()
	case tea.KeyPressMsg:
		if v.IsRepeat {
			return false, nil
		}
		switch {
		case shortcuts.Back.Matches(v), v.String() == "ctrl+c":
			return true, nil
		case shortcuts.Next.Matches(v), shortcuts.Previous.Matches(v):
			m.moveFocus(shortcuts.Previous.Matches(v))
		case shortcuts.Activate.Matches(v):
			action = m.focus
		default:
			for _, c := range m.controls {
				if c.Matches(v) {
					action = c.id
					break
				}
			}
			if action == "" {
				return false, nil
			}
		}
	case tea.MouseMotionMsg:
		hover := ""
		for _, hit := range m.targets {
			if hit.H == 1 && hit.Contains(v.X, v.Y) {
				hover = hit.ID
				break
			}
		}
		if m.hover == hover {
			return false, nil
		}
		m.hover = hover
	case tea.MouseClickMsg:
		if v.Button != tea.MouseLeft {
			return false, nil
		}
		for _, r := range m.targets {
			if r.Contains(v.X, v.Y) {
				action = r.ID
				m.focus = ""
				break
			}
		}
		if action == "" {
			return false, nil
		}
	default:
		return false, nil
	}

	switch action {
	case updateID:
		m.CheckRequested = true
	case closeID:
		return true, nil
	case skyID:
		m.auto = false
		m.scene.Light = !m.scene.Light
		m.scene.Transition = sleepcat.Reverse(m.scene.Transition)
	case petID:
		m.scene.Pet = 1
	}
	return false, m.refresh()
}

func (m *Model) refresh() tea.Cmd {
	start := time.Now()
	m.render()
	// An in-flight tick expires normally without queuing a replacement.
	if m.pending || m.blurred || m.covered || (!m.pixels() || m.capabilities.ReducedMotion()) && m.scene.Pet == 0 {
		return nil
	}
	m.pending = true
	interval := frameInterval
	if m.animation.Active() {
		switch {
		case m.fastPet():
			interval /= 2
		case m.slowIdle():
			interval *= 2
		}
		interval = max(time.Millisecond, interval-time.Since(start))
	}
	return tea.Tick(interval, func(time.Time) tea.Msg { return Tick{m} })
}

// Count idle time in eighths of a second even on larger or remote
// displays. Keep gesture durations independent of the ambient frame rate.
func (m *Model) slowIdle() bool {
	return m.animation.Active() && (m.illustration.Large() || m.capabilities.Remote()) && m.scene.Pet == 0 && m.scene.Transition == 0
}

func (m *Model) fastPet() bool {
	return m.animation.Active() && !m.illustration.Large() && !m.capabilities.Remote() && m.scene.Pet != 0
}

func (m *Model) advance() {
	o := &m.scene
	if m.fastPet() && !m.halfStep {
		m.halfStep = true
		return
	}
	m.halfStep = false
	if m.pixels() {
		o.Frame++
		if m.slowIdle() {
			o.Frame++
		}
	}
	o.Pet, o.Transition = sleepcat.AdvanceGestures(o.Pet, o.Transition)
}

func (m *Model) moveFocus(reverse bool) {
	i := slices.IndexFunc(m.controls, func(c control) bool { return c.id == m.focus })
	if reverse {
		i = max(0, i) + len(m.controls) - 1
	} else {
		i++
	}
	m.focus = m.controls[i%len(m.controls)].id
}

func (m *Model) View() tea.View {
	view := tea.NewView(m.screen)
	view.Images = m.keyImages(m.animation.Images(m.capabilities))
	view.AltScreen = true
	view.ReportFocus = true
	view.KeyboardEnhancements = terminal.KeyboardEnhancements()
	view.MouseMode = tea.MouseModeCellMotion
	return view
}
