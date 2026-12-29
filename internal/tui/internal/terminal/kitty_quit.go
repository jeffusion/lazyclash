package terminal

import (
	"encoding/base64"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/kitty"
)

// Kitty unlinks a POSIX shared-memory object as it consumes the graphics
// command. Put a one-pixel, non-displayed query behind the input resets.
// q=2 suppresses success and error replies. Even when a suspended terminal
// misses our deadline, there is no status reply for the shell to read.
func kittyResetMarker() (path, sequence string) {
	f, err := os.CreateTemp("/dev/shm", "lazyclash-kitty-*")
	if err != nil {
		return "", ""
	}
	_, writeErr := f.Write([]byte{0, 0, 0, 0})
	if err = f.Close(); writeErr != nil || err != nil {
		_ = os.Remove(f.Name())
		return "", ""
	}
	name := "/" + filepath.Base(f.Name())
	options := kitty.Options{
		Action: kitty.Query, Quiet: 2, ID: 1, Transmission: kitty.SharedMemory,
		Format: kitty.RGBA, ImageWidth: 1, ImageHeight: 1,
	}
	payload := base64.StdEncoding.AppendEncode(nil, []byte(name))
	return f.Name(), ansi.KittyGraphics(payload, options.Options()...)
}

// A terminal can support direct graphics but live outside the process's
// shared-memory namespace. Confirm that this delivery method works before
// relying on it at shutdown. A failed probe keeps the ordinary timeout.
func probeKittyMarker(out io.Writer) func() bool {
	path, query := kittyResetMarker()
	if path == "" {
		return func() bool { return false }
	}
	if n, err := io.WriteString(out, query); err != nil || n != len(query) {
		_ = os.Remove(path)
		return func() bool { return false }
	}
	consumed := sync.OnceValue(func() bool {
		return os.IsNotExist(os.Remove(path))
	})
	// Reclaim the object even when the emulator ignores the query.
	time.AfterFunc(500*time.Millisecond, func() { consumed() })
	return consumed
}

func waitKittyReset(marker string, released <-chan struct{}, timeout <-chan time.Time) quitCheck {
	start := time.Now()
	ticker := time.NewTicker(quitQuiet)
	defer ticker.Stop()
	for {
		select {
		case <-released:
		case <-timeout:
		case <-ticker.C:
			if _, err := os.Lstat(marker); os.IsNotExist(err) {
				// After a stall Kitty can consume the reset before its
				// input writer flushes an already generated release. Reuse
				// the motion window only on that slow path.
				if time.Since(start) >= quitMotion {
					select {
					case <-released:
					case <-timeout:
					case <-time.After(quitMotion):
					}
				}
				return quitCheck{reset: true}
			}
			continue
		}
		_ = os.Remove(marker)
		return quitCheck{}
	}
}
