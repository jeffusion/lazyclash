package network

import (
	"reflect"
	"slices"
	"strings"

	"charm.land/bubbles/v2/textinput"

	"github.com/nelvko/lazyclash/internal/app"
	"github.com/nelvko/lazyclash/internal/mihomo"
	"github.com/nelvko/lazyclash/internal/tui/theme"
	"github.com/nelvko/lazyclash/internal/tui/widget"
)

const TUNInput = "tun.input"

type TUNDraft struct {
	app.TUNEditor
	Original mihomo.TUNSettings
	Editing  string
	Input    textinput.Model
}

func (p *Model) InitTUN(editor app.TUNEditor) {
	p.TUN = TUNDraft{TUNEditor: editor, Original: editor.Settings}
	p.Step, p.Focus, p.Reveal = "edit", "tun.field.device", true
}

func (d TUNDraft) Changed() bool { return !reflect.DeepEqual(d.Original, d.Settings) }

func (d TUNDraft) Changes() []string {
	before, after := d.Original.Fields(), d.Settings.Fields()
	var keys []string
	for _, key := range mihomo.TUNSettingKeys() {
		if !reflect.DeepEqual(before[key], after[key]) {
			keys = append(keys, key)
		}
	}
	return keys
}

func (d TUNDraft) Choices() []string {
	switch d.Editing {
	case "stack":
		return []string{"mips", "mixed", "system", "gvisor"}
	case "dns-mode":
		return []string{"disabled", "hijack", "native"}
	case "auto-route", "auto-redirect", "auto-detect-interface", "strict-route":
		return []string{"true", "false"}
	default:
		return nil
	}
}

func (p *Model) EditTUNField(key string) {
	d := &p.TUN
	if !slices.Contains(mihomo.TUNSettingKeys(), key) || key == "auto-redirect" && !d.AutoRoute() {
		return
	}
	d.Editing = key
	p.Problem, p.Focus, p.Reveal = "", "tun.follow", true
	p.Viewport.GotoTop()
	value := d.Field(key)
	if choices := d.Choices(); choices != nil {
		if value.Source == mihomo.EditSourceSettings && slices.Contains(choices, value.Text) {
			p.Focus = "tun.choose." + value.Text
		}
		return
	}
	d.Input = textinput.New()
	d.Input.SetVirtualCursor(false)
	widget.StyleInput(&d.Input, theme.InputBackground, false)
	d.Input.SetValue(value.Text)
	d.Input.CursorEnd()
	p.Focus = TUNInput
}

func (p *Model) CloseTUNField() {
	p.Focus, p.Reveal = "tun.field."+p.TUN.Editing, true
	p.TUN.Editing, p.Problem = "", ""
	p.TUN.Input = textinput.Model{}
}

func (p *Model) TUNKey(key string) (string, bool) {
	if p.TUN.Editing != "" {
		if key == "esc" {
			p.CloseTUNField()
			return "", true
		}
		if key == "enter" && p.Focus == TUNInput {
			return "ports.save", true
		}
	} else if p.Step == "edit" && strings.HasPrefix(p.Focus, "tun.field.") && (key == "r" || key == "backspace") {
		return "tun.release." + strings.TrimPrefix(p.Focus, "tun.field."), true
	}
	if (key == " " || key == "space") && strings.HasPrefix(p.Focus, "tun.") && p.Focus != TUNInput {
		return p.Focus, true
	}
	return "", false
}
