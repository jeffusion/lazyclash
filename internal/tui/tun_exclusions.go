package tui

import (
	"net/netip"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/nelvko/lazyclash/internal/app"
	"github.com/nelvko/lazyclash/internal/tui/internal/modal"
	"github.com/nelvko/lazyclash/internal/tui/layout"
	"github.com/nelvko/lazyclash/internal/tui/panels/network"
	"github.com/nelvko/lazyclash/internal/tui/theme"
)

func (m *Model) tunExclusionBlock() string {
	s := m.snapshot
	switch {
	case m.snapshotStale || m.snapshotReadError != nil:
		return m.tr("tun.exclusions.unknown")
	case s.TUN || s.TUNActual != nil && *s.TUNActual:
		return m.tr("diagnostic.runtime.tunExclusionsRequireOff")
	case !s.CanEditTUNExclusions() || !m.canConfigureTUN():
		return m.tr("tun.exclusions.unknown")
	case m.network.Kind == "tun.exclusions" && m.network.TUN.Review != s.TUNReview():
		return m.tr("tun.changed")
	}
	return ""
}

func (m *Model) tunExclusionDocument(d *modal.Document) []modal.Action {
	p := &m.network
	buttons := []modal.Action{{ID: "ports.cancel", Label: m.tr("ports.cancel")}}
	if p.Step == "applying" {
		d.Line(m.spinner.View() + " " + m.tr("tun.exclusions.saving"))
		return buttons
	}
	block := m.tunExclusionBlock()
	if block != "" {
		if p.Step == "review" {
			p.Focus = "ports.back"
		}
		d.Line(theme.Render(block, theme.Warning, modalBackground, false))
	}
	d.Line(m.tr("tun.exclusions.effect"))
	d.Line(theme.Render(m.tr("tun.exclusions.risk"), theme.Warning, modalBackground, false))
	d.Blank()
	if p.Step == "review" {
		d.Label(m.tr("tun.exclusions.confirm", len(p.TUN.Exclusions)))
		if len(p.TUN.Exclusions) == 0 {
			d.Line(m.tr("tun.exclusions.empty"))
		}
		for _, prefix := range p.TUN.Exclusions {
			d.Line(prefix)
		}
		d.Disabled = func(id string) bool { return id == "ports.apply" && block != "" }
		return []modal.Action{{ID: "ports.back", Label: m.tr("ports.back_edit")}, {ID: "ports.apply", Label: m.networkEditor().SaveLabel()}}
	}
	area := p.Textarea(network.TUNExclusionField)
	if block != "" {
		p.Focus = "ports.cancel"
		area.Blur()
		d.Label(m.tr("tun.exclusions.draft"))
		for line := range strings.Lines(area.Value()) {
			d.Line(layout.Clean(strings.TrimSpace(line)))
		}
		return buttons
	}
	area.SetHeight(min(5, max(2, m.height-15)))
	d.Hint(m.tr("tun.exclusions.format"))
	m.networkEditor().Textarea(d, network.TUNExclusionField, p.Problem != "")
	d.Disabled = func(id string) bool {
		return id == "tun.clearList" && area.Value() == "" || id == "ports.save" && area.Value() == strings.Join(m.snapshot.TUNExcludeCIDRs, "\n")
	}
	return append(buttons, modal.Action{ID: "tun.clearList", Label: m.tr("tun.clearList")}, modal.Action{ID: "ports.save", Label: m.networkEditor().SaveLabel()})
}

func (m *Model) tunExclusionAction(id string) tea.Cmd {
	p := &m.network
	area := p.Textarea(network.TUNExclusionField)
	if m.quitting || id != "ports.back" && m.tunExclusionBlock() != "" {
		return nil
	}
	switch id {
	case "tun.clearList":
		area.SetValue("")
		p.Problem = ""
	case "ports.back":
		p.ResumeEditing()
	case network.TUNExclusionField:
	case "ports.apply":
		if p.Step == "review" {
			backend, change := m.backend, p.TUN
			ctx := m.newJob("ports-apply", notificationOperation{Key: "tun", Context: m.tr("tun.exclusions")})
			job := m.id
			p.BeginApply()
			return tea.Batch(func() tea.Msg {
				err := backend.SetObservedTUNExclusions(ctx, change.Exclusions, change.Review)
				return networkMsg{id: job, kind: "tun.exclusions", err: err, saveOutcome: observeSave(ctx, backend, err == nil)}
			}, m.spinner.Tick)
		}
		return nil
	case "ports.save":
		normalized, problem := m.normalizeTUNLines(area.Value())
		if problem == "" {
			if slices.Equal(normalized, m.snapshot.TUNExcludeCIDRs) {
				m.closeNetwork()
				return nil
			}
			p.Problem, p.TUN.Exclusions = "", normalized
			p.Review(nil)
			return nil
		}
		p.Problem = problem
	default:
		return nil
	}
	p.Focus, p.Reveal = network.TUNExclusionField, true
	return area.Focus()
}

// Validate successive prefixes of the short list to keep the original line
// number, including blank lines, without parsing backend error strings.
func (m *Model) normalizeTUNLines(text string) ([]string, string) {
	var list, normalized []string
	lineNo := 0
	for line := range strings.Lines(text) {
		lineNo++
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		list = append(list, line)
		var err error
		normalized, err = app.NormalizeTUNExclusions(list)
		if err != nil {
			if _, singleErr := app.NormalizeTUNExclusions([]string{line}); singleErr == nil {
				return nil, m.tr("tun.exclusions.limit", lineNo)
			}
			prefix, parseErr := netip.ParsePrefix(line)
			switch {
			case parseErr != nil || prefix.Addr().Is4In6():
				return nil, m.tr("tun.exclusions.invalid", lineNo)
			case prefix.Bits() == 0:
				return nil, m.tr("tun.exclusions.zero", lineNo)
			case prefix != prefix.Masked():
				return nil, m.tr("tun.exclusions.host", lineNo)
			default:
				return nil, m.tr("tun.exclusions.reserved", lineNo)
			}
		}
	}
	return normalized, ""
}

func (m *Model) acceptTUNExclusions(msg networkMsg) {
	if msg.err != nil {
		m.network.ResumeEditing()
		m.network.Focus, m.network.Problem = network.TUNExclusionField, m.localizeError(msg.err)
		return
	}
	m.closeNetwork()
	m.message = m.tr("tun.exclusions.saved")
	if msg.refreshError != nil {
		m.failure = m.tr("ports.refresh_failed") + " " + m.localizeError(msg.refreshError)
	}
}
