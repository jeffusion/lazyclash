// Package prefs owns the per-instance preference file and its defaults.
package prefs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/nelvko/lazyclash/internal/diag"
	"github.com/nelvko/lazyclash/internal/download"
	"github.com/nelvko/lazyclash/internal/proxy"
	"github.com/nelvko/lazyclash/internal/store"
)

const (
	ThemeLight = "light"
	ThemeDark  = "dark"
	ThemeAuto  = "auto"
)

const (
	IconsAuto  = "auto"
	IconsBasic = "basic"
	IconsNerd  = "nerd"
)

const StartPageOverview = "overview"

const (
	Filename     = "settings.json"
	LockFilename = "settings.lock"
)

// Directory resolves settings once, independently of changing working directories.
// Explicit instance homes and Linux system services own private settings.
func Directory(override, instanceHome string) (string, error) {
	return directory(override, instanceHome, runtime.GOOS, os.Geteuid())
}

func directory(override, instanceHome, goos string, euid int) (string, error) {
	if override != "" || (goos == "linux" && euid == 0) {
		return instanceHome, nil
	}
	base := store.XDGBase(os.Getenv("XDG_CONFIG_HOME"), "")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		if !filepath.IsAbs(home) {
			return "", errors.New("settings require an absolute home directory")
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "lazyclash"), nil
}

func readFile(dir string) ([]byte, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("settings path must be a real directory")
	}
	return store.Read(filepath.Join(dir, Filename))
}

// StartPages lists selectable startup pages in navigation order.
func StartPages() []string {
	return []string{StartPageOverview, "proxies", "profiles", "connections", "rules", "logs", "settings"}
}

// Values never contains controller credentials or subscription URLs.
type Values struct {
	proxy.BypassRules
	TerminalDefault bool `json:",omitempty"`
	Network         download.Config
	GuideDismissed  bool
	HasRun          bool
	Language        string         `json:",omitempty"`
	Theme           string         `json:",omitempty"`
	IconStyle       string         `json:",omitempty"`
	StartPage       string         `json:",omitempty"`
	Editor          string         `json:",omitempty"`
	Client          ClientSettings `json:",omitzero"`
	HideKeyHints    bool           `json:",omitempty"`
	HideScrollbars  bool           `json:",omitempty"`
	Websites        []Website      `json:",omitzero"`

	// FirstInstallMirror is discarded once Mihomo is installed or Network is saved.
	FirstInstallMirror string `json:",omitempty"`
}

func defaults() Values {
	return Values{Network: download.Config{Method: download.MethodDirect}, Theme: ThemeDark, IconStyle: IconsAuto, StartPage: StartPageOverview}
}

// ReadAppearance reads only display preferences so help and About work without
// validating unrelated settings, taking a lock, or creating any files.
func ReadAppearance(dir string) (language, theme string) {
	raw, err := readFile(dir)
	if err != nil {
		return "", ""
	}
	var saved struct{ Language, Theme string }
	if json.Unmarshal(raw, &saved) != nil {
		return "", ""
	}
	return saved.Language, saved.Theme
}

// Read loads preferences and returns the original bytes for an atomic write.
func Read(dir string) (Values, []byte, error) {
	raw, err := readFile(dir)
	if errors.Is(err, os.ErrNotExist) {
		return defaults(), nil, nil
	}
	if err != nil {
		return Values{}, nil, err
	}
	var p Values
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if !json.Valid(raw) || dec.Decode(&p) != nil {
		return p, nil, diag.New("diagnostic.preferences.invalid", "invalid preferences file; preserving it for inspection")
	}
	if !ValidTheme(p.Theme) {
		p.Theme = ThemeDark
	}
	if !ValidIconStyle(p.IconStyle) {
		p.IconStyle = IconsAuto
	}
	if !slices.Contains(StartPages(), p.StartPage) {
		p.StartPage = StartPageOverview
	}
	if p.Client, err = p.Client.normalized(); err != nil {
		return Values{}, nil, err
	}
	p.Network = p.Network.Normalized()
	if err := p.Network.ValidateForSave(); err != nil || validateInstallMirror(p.FirstInstallMirror) != nil {
		return p, nil, diag.New("diagnostic.preferences.networkInvalid", "stored download settings are invalid or contain credentials; file preserved")
	}
	if p.BypassRules, _, err = p.BypassRules.Normalized(); err != nil {
		return Values{}, nil, err
	}
	for i, site := range p.Websites {
		normalized, err := site.Normalized()
		if err != nil {
			return Values{}, nil, err
		}
		if err := checkUniqueWebsite(p.Websites[:i], normalized); err != nil {
			return Values{}, nil, err
		}
		p.Websites[i] = normalized
	}
	return p, raw, nil
}

func validateInstallMirror(prefix string) error {
	if prefix == "" {
		return nil
	}
	if !strings.HasPrefix(prefix, "https://") || strings.Contains(prefix, "#") {
		return diag.New("diagnostic.network.prefixURL", "invalid GitHub acceleration prefix URL")
	}
	cfg := download.Config{Method: download.MethodAccelerated, Prefix: prefix}
	return cfg.ValidateForSave()
}

// SetFirstInstallMirror records only a bootstrap choice. Any existing settings
// without a pending hint may include a deliberate choice of direct downloads.
// The caller holds the instance lock. An empty prefix consumes the hint.
func SetFirstInstallMirror(ctx context.Context, dir, prefix string) error {
	if prefix == "" {
		// A direct install without a bootstrap hint need not create the
		// settings directory or wait for another preference edit.
		if p, _, err := Read(dir); err != nil || p.FirstInstallMirror == "" {
			return err
		}
	}
	return update(ctx, dir, func(p *Values, exists bool) (bool, error) {
		if (exists && p.FirstInstallMirror == "") || p.FirstInstallMirror == prefix {
			return false, nil
		}
		if err := validateInstallMirror(prefix); err != nil {
			return false, err
		}
		p.FirstInstallMirror = prefix
		return true, nil
	})
}

// Edit coordinates an instance preference with other management operations.
func Edit(ctx context.Context, home, dir string, edit func(*Values) error) error {
	unlock, err := store.Lock(ctx, home)
	if err != nil {
		return err
	}
	defer unlock()
	return EditFile(ctx, dir, func(p *Values) (bool, error) { return true, edit(p) })
}

// EditFile serializes the entire read, edit and atomic replacement under
// settings.lock. Return false to leave the file alone. Callers that also need
// the instance lock must acquire it first. Never call back into the instance
// while editing: different data homes can share a settings directory.
func EditFile(ctx context.Context, dir string, edit func(*Values) (bool, error)) error {
	return update(ctx, dir, func(p *Values, _ bool) (bool, error) { return edit(p) })
}

func update(ctx context.Context, dir string, edit func(p *Values, exists bool) (bool, error)) error {
	unlock, err := store.LockFile(ctx, dir, LockFilename)
	if err != nil {
		return err
	}
	defer unlock()
	p, old, err := Read(dir)
	if err != nil {
		return err
	}
	changed, err := edit(&p, old != nil)
	if err != nil || !changed {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return store.Replace(filepath.Join(dir, Filename), raw, old, 0600)
}

func ValidIconStyle(style string) bool {
	return style == IconsAuto || style == IconsBasic || style == IconsNerd
}

func ValidTheme(theme string) bool {
	return theme == ThemeLight || theme == ThemeDark || theme == ThemeAuto
}
