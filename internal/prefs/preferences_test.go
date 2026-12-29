package prefs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/nelvko/lazyclash/internal/testutil"
)

func TestEditFilePreservesExternalChangesAndCancellation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, Filename)
	const original = `{"Language":"en"}`
	const external = `{"Language":"zh-Hans"}`
	testutil.NoError(t, os.WriteFile(path, []byte(original), 0600))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err := EditFile(ctx, dir, func(p *Values) (bool, error) {
		p.HideKeyHints = true
		cancel()
		return true, nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation did not prevent publication", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != original {
		t.Fatal("cancellation changed the settings file", err)
	}
	err = EditFile(t.Context(), dir, func(p *Values) (bool, error) {
		p.HideKeyHints = true
		// An external editor need not honor settings.lock.
		testutil.NoError(t, os.WriteFile(path, []byte(external), 0600))
		return true, nil
	})
	if err == nil {
		t.Fatal("an unrelated write went unnoticed")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != external {
		t.Fatal("external settings were overwritten", err)
	}
}

func TestEditFileSkippedUpdateLeavesFileAlone(t *testing.T) {
	dir := t.TempDir()
	testutil.NoError(t, SetFirstInstallMirror(t.Context(), dir, ""))
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("clearing a missing mirror created preference files", err)
	}
	testutil.NoError(t, EditFile(t.Context(), dir, func(p *Values) (bool, error) {
		p.HasRun = true
		return false, nil
	}))
	if _, err := os.Stat(filepath.Join(dir, Filename)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("an unchanged edit published a file", err)
	}
}
