package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nelvko/lazyclash/internal/testutil"
)

type cancelAfterRead struct {
	io.Reader
	cancel context.CancelFunc
}

func (r cancelAfterRead) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.cancel()
	return n, err
}

func TestCancelledDigestStopsBetweenChunks(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	input := strings.NewReader(strings.Repeat("x", 128<<10))
	sum, err := hashContents(contextReader{ctx, cancelAfterRead{input, cancel}})
	if !errors.Is(err, context.Canceled) || sum != "" || input.Len() == 0 || input.Len() == int(input.Size()) {
		t.Fatalf("interrupted digest: received sum %t, remaining %d, error %v", sum != "", input.Len(), err)
	}
}

func TestInteractiveChecksStopBeforePublishingCancelledGeneration(t *testing.T) {
	a, _ := installedApp(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var snapshot Snapshot
	if _, err := a.inspectSnapshotLocked(ctx, &snapshot); !errors.Is(err, context.Canceled) || snapshot.Installed {
		t.Fatalf("cancelled dashboard check: installed %v, error %v", snapshot.Installed, err)
	}
	state, _, err := a.runtimeManifestLocked(ctx)
	if !errors.Is(err, context.Canceled) || state.State == "ready" {
		t.Fatalf("cancelled runtime check: state %q, error %v", state.State, err)
	}
	// A retry must do the complete check even when the file size is unchanged.
	bin, _, _ := a.paths()
	raw := read(t, bin)
	raw[0] ^= 1
	write(t, bin, raw)
	if _, _, err := a.readCurrent(t.Context()); err == nil {
		t.Fatal("a fresh observation accepted a modified executable")
	}
}

func TestParsedGenerationRechecksFilesAndManifest(t *testing.T) {
	a, _ := installedApp(t)
	bin, path, _ := a.paths()
	manifestPath := filepath.Join(filepath.Dir(path), "manifest.json")
	m, _, err := a.load()
	testutil.NoError(t, err)
	save := func() {
		raw, err := json.Marshal(m)
		testutil.NoError(t, err)
		write(t, manifestPath, raw)
	}
	m.Mode = "rule"
	save()
	first, _, err := a.load()
	testutil.NoError(t, err)
	last := a.lastApplied.Load()
	second, _, err := a.load()
	testutil.NoError(t, err)
	if last == nil || a.lastApplied.Load() != last || first.Mode != second.Mode || second.Mode != "rule" {
		t.Fatal("unchanged verified generation was not reused")
	}
	m.Mode = "direct"
	m.CoreSettings.LogLevel = "debug"
	save()
	updated, _, err := a.load()
	testutil.NoError(t, err)
	if updated.Mode != "direct" || updated.CoreSettings.LogLevel != "debug" {
		t.Fatal("same YAML obscured updated manifest settings")
	}
	for _, file := range []string{path, bin} {
		raw := read(t, file)
		info, err := os.Stat(file)
		testutil.NoError(t, err)
		raw[0] ^= 1
		write(t, file, raw)
		testutil.NoError(t, os.Chtimes(file, info.ModTime(), info.ModTime()))
		if _, _, err := a.load(); err == nil {
			t.Fatal("a warmed generation accepted a same-size file modification")
		}
		raw[0] ^= 1
		write(t, file, raw)
		_, _, err = a.load()
		testutil.NoError(t, err)
	}
}

func TestParsedGenerationDoesNotRetainProxyAccounts(t *testing.T) {
	var a App
	cfg := deployedConfig{raw: []byte("authentication: ['test:fixture']\n")}
	m := manifest{SHA: digest(cfg.raw)}
	for range 2 {
		applied, err := a.parseGeneration(m, cfg)
		testutil.NoError(t, err)
		if len(applied.ProxyUsers) != 1 || applied.ProxyUsers[0] != "test:fixture" || a.lastApplied.Load() != nil {
			t.Fatal("an account was lost or cached")
		}
		applied.ProxyUsers[0] = ""
	}
}
