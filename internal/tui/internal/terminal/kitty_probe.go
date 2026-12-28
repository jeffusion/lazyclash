package terminal

import (
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// Bubble Tea v2.4.1 uses 7577 for its RGB query. Ask about the virtual
// placement used by its renderer in the same exchange, before its final DA1.
const (
	kittyBaseID       = 7577
	kittyFeatureID    = 7578
	kittyFeatureKey   = "i=7578"
	kittyFeatureQuery = "\x1b_Ga=q," + kittyFeatureKey + ",e=T,U=1\x1b\\"
)

type kittyProbe struct {
	active atomic.Bool
	report atomic.Pointer[bool] // nil until an explicit e=T reply

	// The event loop owns the rest of the state.
	base, legacy, colors, done bool
	virtual                    *bool
	awaitSize                  bool
	provisional                *tea.ImageSupportMsg
}

type kittySizeTimeout struct{}

// x/ansi's kitty.Options decodes U but drops e. Keep these keys together
// even if multiple responses arrive in one read. Old terminals can return a bare
// OK to a feature query, which is different from e=T without U=1.
type probeReader struct {
	inputReader
	probe  *kittyProbe
	parser *ansi.Parser
}

func (r *probeReader) Read(b []byte) (n int, err error) {
	if r.pace != nil {
		n, err = r.inputReader.Read(b)
	} else {
		n, err = r.File.Read(b)
	}
	if r.probe.active.Load() && r.probe.report.Load() == nil {
		r.observe(b[:n])
	} else {
		r.parser = nil
	}
	return n, err
}

func (r *probeReader) observe(b []byte) {
	if r.parser == nil {
		r.parser = new(ansi.Parser)
		r.parser.SetParamsSize(32)
		r.parser.SetDataSize(128)
		r.parser.SetHandler(ansi.Handler{HandleApc: func(data []byte) {
			header, status, _ := strings.Cut(string(data), ";")
			if !strings.HasPrefix(header, "G") || status != "OK" {
				return
			}
			var id, action, virtual bool
			for key := range strings.SplitSeq(header[1:], ",") {
				switch key {
				case kittyFeatureKey:
					id = true
				case "e=T":
					action = true
				case "U=1":
					virtual = true
				}
			}
			if id && action {
				r.probe.report.CompareAndSwap(nil, &virtual)
			}
		}})
	}
	for _, c := range b {
		r.parser.Advance(c)
	}
}

// Only consult terminal names when the terminal understands the base
// protocol but predates feature queries. Match complete names, not substrings.
func legacyKitty(name string) bool {
	name, _, _ = strings.Cut(strings.ToLower(name), "(")
	name, _, _ = strings.Cut(name, " ")
	switch name {
	case "kitty", "xterm-kitty", "ghostty", "xterm-ghostty", "rex", "rio", "rio-direct":
		return true
	}
	return false
}

// Kitty's original graphics query succeeds even on versions that reject
// every Unicode placement. A feature reply takes precedence over this
// XTVERSION fallback, including for builds with backported support.
func predatesKittyPlaceholders(name string) bool {
	version, ok := strings.CutPrefix(strings.ToLower(name), "kitty(0.")
	if !ok {
		return false
	}
	minor, _, ok := strings.Cut(version, ".")
	n, err := strconv.ParseUint(minor, 10, 16)
	return ok && err == nil && n < 28
}

func (q *kittyProbe) protocol() tea.ImageProtocol {
	placements := q.legacy
	if q.virtual != nil {
		placements = *q.virtual
	}
	if q.base && q.colors && placements {
		return tea.ImageProtocolKitty
	}
	return tea.ImageProtocolAuto
}

// Bubble Tea selects the renderer before sending ImageSupportMsg. Set the
// protocol in its event loop, before imageReply processes the terminating
// DA1. Leave size detection, timeout, Sixel and iTerm2 selection to Tea.
func (q *kittyProbe) filter(program *tea.Program, next func(tea.Model, tea.Msg) tea.Msg) func(tea.Model, tea.Msg) tea.Msg {
	return func(model tea.Model, msg tea.Msg) tea.Msg {
		// Tea can accept late base replies after its timeout. Keep both
		// unsolicited and late responses out of the name-based selector.
		if v, ok := msg.(uv.KittyGraphicsEvent); ok && (v.Options.ID == kittyBaseID || v.Options.ID == kittyFeatureID) && !q.active.Load() {
			return nil
		}
		if v, ok := msg.(tea.TerminalVersionMsg); ok && q.virtual == nil && predatesKittyPlaceholders(v.Name) {
			// The RGB reply can precede XTVERSION. Undo the name-based
			// choice before Bubble Tea handles this reply, even when a
			// timeout has already produced a provisional image size.
			if q.protocol() == tea.ImageProtocolKitty {
				tea.WithImageProtocol(tea.ImageProtocolAuto)(program)
			}
			q.virtual = new(bool)
			if q.provisional != nil {
				q.provisional.Protocol = tea.ImageProtocolHalfBlocks
			}
		}
		// An earlier capability result may already be queued for delivery.
		if v, ok := msg.(tea.ImageSupportMsg); ok && v.Protocol == tea.ImageProtocolKitty &&
			q.virtual != nil && !*q.virtual {
			v.Protocol = tea.ImageProtocolHalfBlocks
			msg = v
		}
		if q.done {
			switch msg.(type) {
			case tea.ImageSupportMsg:
				q.provisional = nil
			case kittySizeTimeout:
				if q.provisional == nil {
					return nil
				}
				msg, q.provisional = *q.provisional, nil
			}
			return next(model, msg)
		}
		before := q.protocol()
		switch v := msg.(type) {
		case tea.EnvMsg:
			q.awaitSize = remoteSession(v)
			q.legacy = q.legacy || legacyKitty(v.Getenv("TERM")) || legacyKitty(v.Getenv("TERM_PROGRAM")) || legacyKitty(v.Getenv("LC_TERMINAL"))
		case tea.ColorProfileMsg:
			q.colors = v.Profile >= colorprofile.ANSI256
		case tea.TerminalVersionMsg:
			q.legacy = q.legacy || legacyKitty(v.Name)
		case tea.RawMsg:
			if v.Msg == kittyFeatureQuery {
				q.active.Store(true)
			}
		case uv.KittyGraphicsEvent:
			switch v.Options.ID {
			case kittyFeatureID:
				if answer := q.report.Load(); answer != nil && *answer == v.Options.VirtualPlacement && string(v.Payload) == "OK" {
					q.virtual = answer
				}
			case kittyBaseID:
				q.base = q.base || string(v.Payload) == "OK"
				// Preserve Tea's query accounting without also letting its
				// name-only rule override a negative feature report.
				v.Payload = nil
				msg = v
			}
		case uv.CellSizeEvent:
			if validCellSize(v.Width, v.Height) {
				q.awaitSize = false
			}
		case uv.PrimaryDeviceAttributesEvent:
			if q.base {
				q.awaitSize = false
			}
		case tea.ImageSupportMsg:
			q.done = q.active.Swap(false)
			// Over SSH the discovery timer can expire between Kitty's
			// graphics and size replies. Uploading at the guessed size
			// then re-scaling and replacing every image costs two extra
			// screens. Keep the text UI live until the measurement or
			// a bounded fallback for terminals that never report it.
			if q.done && q.awaitSize && v.Protocol == tea.ImageProtocolKitty {
				q.provisional = &v
				return tea.BatchMsg{tea.Tick(500*time.Millisecond, func(time.Time) tea.Msg { return kittySizeTimeout{} })}
			}
		}
		if protocol := q.protocol(); protocol != before {
			tea.WithImageProtocol(protocol)(program)
		}
		return next(model, msg)
	}
}
