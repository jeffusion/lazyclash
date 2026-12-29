package sysproxy

import (
	"bufio"
	"context"
	_ "embed"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nelvko/lazyclash/internal/testutil"
)

//go:embed testdata/chromium_client.py
var chromiumClient string

// Run only in an explicitly selected, disposable Plasma login. One GUI process
// and one QNetworkAccessManager live across every settings change.
func TestPlasmaClientIntegration(t *testing.T) {
	desktop := os.Getenv("LAZYCLASH_TEST_DESKTOP_PROXY")
	if runtime.GOOS != "linux" || desktop != "plasma" {
		t.Skip("requires a disposable local Plasma login")
	}
	verifyDesktopHTTP(t, "kde", desktop)
}

func TestChromiumClientIntegration(t *testing.T) {
	desktop := os.Getenv("LAZYCLASH_TEST_BROWSER_PROXY")
	if runtime.GOOS != "linux" || desktop == "" {
		t.Skip("requires a disposable local desktop login and Chromium")
	}
	verifyDesktopHTTP(t, desktop, "chromium")
}

func verifyDesktopHTTP(t *testing.T, family, clientType string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	m, err := current(ctx)
	if err != nil || m.desktop != desktopNames[family] {
		t.Fatalf("requires a manageable %s login: %v", family, err)
	}
	m.dir = t.TempDir()
	original, err := m.access(ctx, nil)
	if err != nil || original.mode() != "none" || !original.disabled().safeBaseline() {
		t.Fatalf("requires writable, inactive disposable proxy settings: %v", err)
	}
	// Use a local non-loopback origin. Real application traffic, including the
	// direct control request, stays inside the VM and needs no DNS or Internet.
	addrs, err := net.InterfaceAddrs()
	testutil.NoError(t, err)
	var host string
	for _, addr := range addrs {
		if n, ok := addr.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() {
			host = n.IP.String()
			break
		}
	}
	if host == "" {
		t.Fatal("requires a non-loopback interface for the direct origin")
	}
	marker := func(ip, name string) *net.TCPAddr {
		t.Helper()
		listener, err := net.Listen("tcp4", net.JoinHostPort(ip, "0"))
		testutil.NoError(t, err)
		server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Connection", "close")
			w.Header().Set("Cache-Control", "no-store")
			if (name != "direct") != r.URL.IsAbs() {
				http.Error(w, "unexpected request form", http.StatusBadRequest)
				return
			}
			io.WriteString(w, name)
		})}
		go server.Serve(listener)
		t.Cleanup(func() { server.Close() })
		return listener.Addr().(*net.TCPAddr)
	}
	origin := marker(host, "direct")
	first, second := marker("127.0.0.1", "first"), marker("127.0.0.1", "second")
	set := func(port int, automatic bool) {
		t.Helper()
		_, runErr := m.run(ctx, "qt-integration", &endpoint{Port: port}, automatic)
		testutil.NoError(t, runErr)
	}
	defer func() {
		if _, err := m.run(t.Context(), "qt-integration", &endpoint{}, false); err != nil {
			t.Errorf("turning off disposable proxy: %v", err)
		}
	}()
	// A libproxy client started before kioslaverc first exists may have no
	// file monitor. Exercise an already-open, already-proxied app separately.
	startEnabled := os.Getenv("LAZYCLASH_TEST_CLIENT_START_ENABLED") == "1"
	if startEnabled {
		set(first.Port, false)
	}
	var client *exec.Cmd
	if clientType == "chromium" {
		client = exec.CommandContext(ctx, "/usr/bin/python3", "-I", "-u", "-c", chromiumClient)
	} else {
		client = exec.CommandContext(ctx, testClientPath(t))
	}
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if !strings.HasSuffix(strings.ToLower(key), "_proxy") {
			client.Env = append(client.Env, entry)
		}
	}
	client.Stderr = os.Stderr
	out, err := client.StdoutPipe()
	testutil.NoError(t, err)
	in, err := client.StdinPipe()
	testutil.NoError(t, err)
	testutil.NoError(t, client.Start())
	defer func() { in.Close(); client.Wait() }()
	reader := bufio.NewScanner(out)
	if !reader.Scan() || reader.Text() != "ready" {
		t.Fatal("desktop client did not start")
	}
	count := 0
	probe := func(address, want string) {
		t.Helper()
		start := time.Now()
		for {
			count++
			if _, err := fmt.Fprintf(in, "http://%s/%d\n", address, count); err != nil || !reader.Scan() {
				t.Fatalf("desktop client stopped responding: %v", err)
			}
			if got := reader.Text(); got == want {
				t.Logf("%s client process %d reached %s after %v", clientType, client.Process.Pid, want, time.Since(start).Round(time.Millisecond))
				return
			} else if time.Since(start) > 8*time.Second {
				t.Fatalf("%s client process %d still reached %q, wanted %q", clientType, client.Process.Pid, got, want)
			}
			time.Sleep(120 * time.Millisecond)
		}
	}
	// For the explicit-baseline case, the disposable desktop can supply a
	// pre-existing hostname exception pointing at this same guest-only origin.
	exception := os.Getenv("LAZYCLASH_TEST_PLASMA_BYPASS")
	if exception != "" {
		addrs, err := net.DefaultResolver.LookupHost(ctx, exception)
		if err != nil || len(addrs) != 1 || addrs[0] != host {
			t.Fatal("the bypass hostname must resolve only to the guest origin")
		}
	}
	check := func(want string) {
		t.Helper()
		probe(origin.String(), want)
		if exception != "" {
			probe(net.JoinHostPort(exception, fmt.Sprint(origin.Port)), "direct")
		}
	}
	if !startEnabled {
		check("direct")
		set(first.Port, false)
	}
	check("first")
	set(second.Port, true)
	check("second")
	set(0, false)
	check("direct")
}
