package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/nelvko/lazyclash/internal/diag"
	"github.com/nelvko/lazyclash/internal/service"
)

func (a *App) paths() (string, string, string) {
	base := filepath.Join(a.Home, "installation")
	return service.CorePath(base), filepath.Join(base, "current", "config.yaml"), filepath.Join(base, "runtime")
}

func randomID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

func digest(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }
func fileDigest(path string) (string, error) {
	return fileDigestContext(context.Background(), path)
}

func fileDigestContext(ctx context.Context, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return hashContents(contextReader{ctx, f})
}

func hashContents(r io.Reader) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	// Check cancellation between chunks even with a large caller buffer.
	return r.r.Read(p[:min(len(p), 64<<10)])
}

// The managed unit runs this local binary. Mihomo's /version endpoint
// reports a version but no operating system, and a stopped core has no API.
func installedCoreOS(binary string) string {
	info, err := buildinfo.ReadFile(binary)
	if err == nil {
		for _, setting := range info.Settings {
			if setting.Key == "GOOS" {
				return setting.Value
			}
		}
	}
	return ""
}

// A missing file inside an installation identifies a damaged installation.
func (a *App) installationAbsent(err error) bool {
	var pathErr *os.PathError
	return errors.Is(err, os.ErrNotExist) && errors.As(err, &pathErr) && pathErr.Path == filepath.Join(a.Home, "installation")
}

// existingDir is deliberately read-only. A damaged installation must not be
// repaired implicitly by a status query or mistaken for a fresh installation.
func existingDir(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return diag.New("diagnostic.installation.realDirectory", "managed path is not a real directory")
	}
	return nil
}
