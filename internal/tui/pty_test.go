package tui

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/nelvko/lazyclash/internal/testutil"
)

// Each PTY script explicitly opts into its own terminal and report. A normal
// go test (or an unrelated fixture's environment) must never take over stdin.
func ptyReportPath(t *testing.T, name string) string {
	t.Helper()
	key := "LAZYCLASH_" + name + "_PTY_REPORT"
	report := os.Getenv(key)
	if report == "" {
		t.Skipf("explicit PTY report path required in %s", key)
	}
	return report
}

func ptyLanguage(name string) string {
	return cmp.Or(os.Getenv("LAZYCLASH_"+name+"_PTY_LANGUAGE"), "en")
}

func writePTYReport(t *testing.T, path string, result any) {
	t.Helper()
	data, err := json.Marshal(result)
	testutil.NoError(t, err)
	testutil.NoError(t, os.WriteFile(path, data, 0600))
}

// The PTY driver acknowledges each capture after the frame settles.
func waitForPTYCapture(ctx context.Context, path string) error {
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Stat(path); err == nil {
			return nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
