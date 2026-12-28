package app

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/nelvko/lazyclash/internal/prefs"
	"github.com/nelvko/lazyclash/internal/proxy"
	"github.com/nelvko/lazyclash/internal/store"
	"github.com/nelvko/lazyclash/internal/testutil"
)

func TestAppearanceSavesDuringManagement(t *testing.T) {
	a, _ := testApp(t)
	// A slow validation in a second window can outlast the key hint timeout.
	unlock, err := store.Lock(t.Context(), a.Home)
	testutil.NoError(t, err)
	defer unlock()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	testutil.NoError(t, a.SaveKeyHintsPreference(ctx, true))
	testutil.NoError(t, a.SaveScrollbarsPreference(ctx, true))
	testutil.NoError(t, a.SaveLanguagePreference(ctx, "en"))
	testutil.NoError(t, a.SaveThemePreference(ctx, "light"))
	testutil.NoError(t, a.SaveIconStylePreference(ctx, prefs.IconsNerd))
	testutil.NoError(t, a.SaveStartPagePreference(ctx, "profiles"))
	p, err := a.ReadPreferences(ctx)
	if err != nil || !p.HideKeyHints || !p.HideScrollbars || p.Language != "en" || p.Theme != "light" || p.IconStyle != prefs.IconsNerd || p.StartPage != "profiles" {
		t.Fatal("missing appearance changes", err)
	}
}

func TestAppearanceStillWaitsForSettingsLock(t *testing.T) {
	a, _ := testApp(t)
	a.SettingsDir = t.TempDir()
	release, err := store.LockFile(t.Context(), a.SettingsDir, prefs.LockFilename)
	testutil.NoError(t, err)
	defer release()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := a.SaveKeyHintsPreference(ctx, true); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("preference did not wait for another settings writer", err)
	}
	assertMissing(t, filepath.Join(a.SettingsDir, prefs.Filename))
}

func TestAppearancePreservesConcurrentManagementEdits(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("XDG_CURRENT_DESKTOP", "")
	a, _ := installedApp(t)
	b, _ := testApp(t)
	a.SettingsDir = t.TempDir()
	b.SettingsDir = a.SettingsDir
	ctx := t.Context()
	enabled := true
	rules := proxy.BypassRules{TerminalBypass: "internal.test"}
	edits := []func() error{
		func() error { return a.SaveKeyHintsPreference(ctx, true) },
		func() error { return b.SaveLanguagePreference(ctx, "en") },
		func() error { return b.SaveThemePreference(ctx, "light") },
		func() error { return a.locked(ctx, func() error { return a.markHasRunLocked(ctx) }) },
		func() error { return a.locked(ctx, func() error { return a.saveTerminalDefaultLocked(ctx, &enabled) }) },
		func() error { return a.SaveBypassRules(ctx, proxy.BypassRules{}, rules) },
	}
	start := make(chan struct{})
	results := make(chan error, len(edits))
	for _, edit := range edits {
		go func() { <-start; results <- edit() }()
	}
	close(start)
	for range edits {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	p, err := a.ReadPreferences(ctx)
	if err != nil || !p.HideKeyHints || !p.HasRun || !p.TerminalDefault || p.BypassRules != rules || p.Language != "en" || p.Theme != "light" {
		t.Fatal("concurrent settings edit was lost", err)
	}
}
