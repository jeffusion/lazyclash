package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nelvko/lazyclash/internal/proxy/sysproxy"
	"github.com/nelvko/lazyclash/internal/testutil"
)

func TestSystemProxyPreservesUnavailableReason(t *testing.T) {
	t.Setenv("SSH_CONNECTION", "remote")
	actual, err := sysproxy.Inspect(t.Context(), "local")
	capability, status := systemProxyStatus(actual, 1, 1, "", err)
	if capability.Supported || status.CanEnable || status.CanDisable || capability.Reason == "" || capability.Reason != status.Detail {
		t.Fatalf("unavailable proxy: %+v %+v", capability, status)
	}
	if runtime.GOOS == "linux" && !strings.Contains(capability.Reason, "SSH") {
		t.Fatalf("missing SSH diagnostic: %q", capability.Reason)
	}
}

func TestSystemProxyJSONExcludesDesktopDetails(t *testing.T) {
	_, s := systemProxyStatus(sysproxy.Status{
		Desktop: "GNOME", Mode: "manual", Address: "internal.example:3128",
		LiveBypass: "private.example",
	}, 18900, 18900, "custom.test", nil)
	data, err := json.Marshal(s)
	testutil.NoError(t, err)
	var got map[string]any
	testutil.NoError(t, json.Unmarshal(data, &got))
	want := map[string]any{"Desktop": "GNOME", "State": "off", "Detail": "", "Port": float64(0), "CanEnable": true, "CanDisable": true}
	if !maps.Equal(got, want) {
		t.Fatal("unexpected system proxy JSON")
	}
}

func TestDesktopProxyRequiresCredentialFreeListener(t *testing.T) {
	for _, method := range []byte{0, 2, 255} {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		testutil.NoError(t, err)
		done := make(chan error, 1)
		go func() {
			conn, err := listener.Accept()
			if err == nil {
				defer conn.Close()
				var request [4]byte
				_, err = io.ReadFull(conn, request[:])
				if err == nil && request != [4]byte{5, 2, 0, 2} {
					err = errors.New("unexpected SOCKS methods")
				}
				if err == nil {
					_, err = conn.Write([]byte{5, method})
				}
			}
			done <- err
		}()
		err = checkAnonymousListener(t.Context(), listener.Addr().(*net.TCPAddr).Port)
		listener.Close()
		if serverErr := <-done; serverErr != nil {
			t.Fatal(serverErr)
		}
		if (err == nil) != (method == 0) || errors.Is(err, errTerminalAuthRequired) != (method == 2) {
			t.Fatalf("SOCKS method %d: %v", method, err)
		}
	}
}

func TestSystemProxySwitchFollowsTheDesktopAddress(t *testing.T) {
	for _, tc := range []struct {
		mode            string
		port, listener  int
		want            string
		enable, disable bool
	}{
		{"none", 0, 18900, "off", true, false},
		{"manual", 18900, 18900, "on", false, true},
		{"manual", 18900, -1, "on", false, true},
		{"manual", 3128, 18900, "off", true, true},
		{"manual", 3128, 0, "off", false, true},
		{"auto", 0, 18900, "off", true, true},
	} {
		for _, managed := range []bool{false, true} {
			live := sysproxy.Status{Desktop: "GNOME", Mode: tc.mode, Port: tc.port, Managed: managed}
			cap, got := systemProxyStatus(live, 18900, tc.listener, "", nil)
			if !cap.Supported || got.State != tc.want || got.CanEnable != tc.enable || got.CanDisable != tc.disable {
				t.Fatalf("%+v (managed %v): %+v", tc, managed, got)
			}
		}
	}
}

// Opt in only from a disposable user's local graphical login. This exercises the
// real user unit, Mihomo, desktop settings and automatic synchronization across App instances.
func TestLiveDesktopSystemProxy(t *testing.T) {
	if runtime.GOOS != "linux" || os.Getenv("LAZYCLASH_TEST_DESKTOP_PROXY") != "session" {
		t.Skip("requires a disposable desktop session and LAZYCLASH_TEST_DESKTOP_PROXY=session")
	}
	binary := os.Getenv("LAZYCLASH_TEST_MIHOMO")
	if !filepath.IsAbs(binary) {
		t.Fatal("requires LAZYCLASH_TEST_MIHOMO pointing to an absolute executable path")
	}
	runLiveDesktopSystemProxy(t, binary, nil)
}

func installSystemdTestCore(t *testing.T, prefix, binary string) *App {
	t.Helper()
	if os.Getuid() == 0 {
		t.Fatal("requires an ordinary user in a disposable systemd session")
	}
	ctx := t.Context()
	home, name := t.TempDir(), prefix+randomID()
	// Installation copies /proc/self/exe for the lifecycle hooks. A Go
	// test binary would run its suite when systemd invokes __service.
	fixture := os.Getenv("LAZYCLASH_TEST_FIXTURE")
	if !filepath.IsAbs(fixture) {
		t.Fatal("set LAZYCLASH_TEST_FIXTURE to the absolute path of the scripts/fixture binary")
	}
	install := exec.CommandContext(ctx, fixture, "--home", home, "--service-name", name, "cli", "core", "install", "--bin", binary)
	install.Stderr = os.Stderr
	testutil.NoError(t, install.Run())
	a, err := New(home, name)
	testutil.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := a.Control(ctx, "stop"); err != nil {
			t.Error(err)
		}
		if err := a.RemoveCore(ctx); err != nil {
			t.Error(err)
		}
	})
	return a
}

func runLiveDesktopSystemProxy(t *testing.T, binary string, traffic func(*App, int)) {
	t.Helper()
	ctx := t.Context()
	a := installSystemdTestCore(t, "lazyclash-desktop-", binary)
	configure := func() int {
		t.Helper()
		port, err := a.GetRuntimeSettings(ctx)
		testutil.NoError(t, err)
		available := availableSettings(t)
		port.MixedPort, port.ControllerPort = available.MixedPort, available.ControllerPort
		plan, err := a.PrepareRuntimeSettings(ctx, port)
		testutil.NoError(t, err)
		applyFixtureSettings(t, ctx, a, plan)
		return port.MixedPort
	}
	check := func(want string, port int) {
		t.Helper()
		s, err := a.Snapshot(ctx)
		if err != nil || !s.Capabilities.SystemProxy.Supported || s.SystemProxy.State != want || s.SystemProxy.Port != port {
			t.Fatalf("system proxy = %+v, capability = %+v, error = %v", s.SystemProxy, s.Capabilities.SystemProxy, err)
		}
	}
	port := configure()
	check("off", 0)
	if err := a.SetSystemProxy(ctx, true); err == nil {
		t.Fatal("stopped endpoint was accepted")
	}
	testutil.NoError(t, a.Control(ctx, "start"))
	if traffic != nil {
		traffic(a, 0)
	}
	testutil.NoError(t, a.SetSystemProxy(ctx, true))
	defer func() {
		if err := a.SetSystemProxy(ctx, false); err != nil {
			t.Error(err)
		}
	}()
	check("on", port)
	if traffic != nil {
		traffic(a, port)
	}
	a, err := New(a.Home, a.Name)
	testutil.NoError(t, err)
	testutil.NoError(t, a.Control(ctx, "restart"))
	check("on", port)
	port = configure()
	live, err := sysproxy.Inspect(ctx, a.proxyNamespace())
	if err != nil || !live.Managed || live.Port != port {
		t.Fatalf("port commit: %+v %v", live, err)
	}
	if traffic != nil {
		traffic(a, port) // Probe the port change before applying a subscription.
	}
	config := filepath.Join(t.TempDir(), "profile.yaml")
	testutil.NoError(t, os.WriteFile(config, []byte("rules: ['MATCH,DIRECT']\n"), 0600))
	testutil.NoError(t, addTestSubscription(ctx, a, "desktop-e2e", config))
	testutil.NoError(t, a.Apply(ctx, "desktop-e2e"))
	check("on", port)
	if traffic != nil {
		traffic(a, port)
		testutil.NoError(t, a.SetSystemProxy(ctx, false))
		traffic(a, 0) // The same controller is running while the client connects directly.
		testutil.NoError(t, a.SetSystemProxy(ctx, true))
		traffic(a, port)
		testutil.NoError(t, a.SetSystemProxy(ctx, false))
		traffic(a, 0)
		testutil.NoError(t, a.SetSystemProxy(ctx, true))
	}
	testutil.NoError(t, a.Control(ctx, "stop"))
	live, err = sysproxy.Inspect(ctx, a.proxyNamespace())
	if err != nil || live.Managed || live.Mode != "none" {
		t.Fatalf("stop: %+v %v", live, err)
	}
	check("off", 0)
}
