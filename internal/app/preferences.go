package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nelvko/lazyclash/internal/diag"
	"github.com/nelvko/lazyclash/internal/download"
	"github.com/nelvko/lazyclash/internal/editor"
	"github.com/nelvko/lazyclash/internal/prefs"
)

// ReadPreferences is for read-only commands: it neither creates storage nor
// runs recovery. Writers publish preferences atomically.
func (a *App) ReadPreferences(ctx context.Context) (prefs.Values, error) {
	if err := ctx.Err(); err != nil {
		return prefs.Values{}, err
	}
	p, _, err := prefs.Read(a.SettingsDir)
	if p.FirstInstallMirror != "" && !errors.Is(existingDir(filepath.Join(a.Home, "installation")), os.ErrNotExist) {
		// A committed installation takes precedence even after an interrupted cleanup.
		p.FirstInstallMirror = ""
	}
	return p, err
}

// SetFirstInstallMirror is called by the online installer after publishing the client.
func (a *App) SetFirstInstallMirror(ctx context.Context, prefix string) error {
	if prefix == "" {
		// A normal direct install need not create any instance files.
		p, err := a.ReadPreferences(ctx)
		if err != nil || p.FirstInstallMirror == "" {
			return err
		}
	}
	unlock, err := a.lockHome(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	if err := existingDir(filepath.Join(a.Home, "installation")); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return prefs.SetFirstInstallMirror(ctx, a.SettingsDir, prefix)
}

func (a *App) SaveNetworkPreferences(ctx context.Context, cfg download.Config) error {
	return prefs.Edit(ctx, a.Home, a.SettingsDir, func(p *prefs.Values) error {
		p.Network = p.Network.WithRoute(cfg)
		p.FirstInstallMirror = ""
		return p.Network.ValidateForSave()
	})
}

// SaveClientSettings atomically changes only the requested fields. Operations
// already in flight keep their own request policy and no runtime is restarted.
func (a *App) SaveClientSettings(ctx context.Context, edits ...prefs.ClientEdit) (prefs.ClientSettings, error) {
	var saved prefs.ClientSettings
	err := prefs.Edit(ctx, a.Home, a.SettingsDir, func(p *prefs.Values) error {
		next, _, err := p.Client.Apply(edits...)
		if err != nil {
			return err
		}
		saved, p.Client = next, next
		return nil
	})
	return saved, err
}

func (a *App) SetGuideDismissed(ctx context.Context, dismissed bool) error {
	return prefs.Edit(ctx, a.Home, a.SettingsDir, func(p *prefs.Values) error { p.GuideDismissed = dismissed; return nil })
}

// SaveEditorPreference stores the user's command, or an empty string for automatic selection.
func (a *App) SaveEditorPreference(ctx context.Context, command string) error {
	command = strings.TrimSpace(command)
	if err := editor.Validate(command); err != nil {
		return err
	}
	return prefs.Edit(ctx, a.Home, a.SettingsDir, func(p *prefs.Values) error { p.Editor = command; return nil })
}

// Appearance is independent of the installation. A slow validation or
// service restart should not block an unrelated display preference.
func (a *App) saveAppearance(ctx context.Context, change func(*prefs.Values)) error {
	return prefs.EditFile(ctx, a.SettingsDir, func(p *prefs.Values) (bool, error) {
		change(p)
		return true, nil
	})
}

// SaveLanguagePreference changes presentation only and preserves other preferences.
func (a *App) SaveLanguagePreference(ctx context.Context, language string) error {
	if language != "auto" && language != "en" && language != "zh-Hans" {
		return diag.New("language.unsupported", "Language must be auto, en or zh-Hans")
	}
	return a.saveAppearance(ctx, func(p *prefs.Values) { p.Language = language })
}

func (a *App) SaveThemePreference(ctx context.Context, theme string) error {
	if !prefs.ValidTheme(theme) {
		return diag.New("theme.unsupported", "Theme must be Light, Dark or Auto")
	}
	return a.saveAppearance(ctx, func(p *prefs.Values) { p.Theme = theme })
}

func (a *App) SaveIconStylePreference(ctx context.Context, style string) error {
	if !prefs.ValidIconStyle(style) {
		return diag.New("iconStyle.unsupported", "Unknown icon style")
	}
	return a.saveAppearance(ctx, func(p *prefs.Values) { p.IconStyle = style })
}

func (a *App) SaveStartPagePreference(ctx context.Context, page string) error {
	if !slices.Contains(prefs.StartPages(), page) {
		return diag.New("startPage.unsupported", "Unknown start page")
	}
	return a.saveAppearance(ctx, func(p *prefs.Values) { p.StartPage = page })
}

// SaveKeyHintsPreference changes presentation without replacing other preferences.
func (a *App) SaveKeyHintsPreference(ctx context.Context, hidden bool) error {
	return a.saveAppearance(ctx, func(p *prefs.Values) { p.HideKeyHints = hidden })
}

func (a *App) SaveScrollbarsPreference(ctx context.Context, hidden bool) error {
	return a.saveAppearance(ctx, func(p *prefs.Values) { p.HideScrollbars = hidden })
}

func (a *App) markHasRunLocked(ctx context.Context) error {
	// Most snapshots have nothing to publish. Re-read under settings.lock
	// only when we may be recording the first successful start.
	p, _, err := prefs.Read(a.SettingsDir)
	if err != nil || p.HasRun {
		return err
	}
	return prefs.EditFile(ctx, a.SettingsDir, func(latest *prefs.Values) (bool, error) {
		changed := !latest.HasRun
		latest.HasRun = true
		return changed, nil
	})
}
