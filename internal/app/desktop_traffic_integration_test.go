package app

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nelvko/lazyclash/internal/testutil"
)

// Keep each native GIO, Qt or KIO process alive across every change.
func TestLiveDesktopProxyTraffic(t *testing.T) {
	if runtime.GOOS != "linux" || os.Getenv("LAZYCLASH_TEST_DESKTOP_TRAFFIC") != "1" {
		t.Skip("requires a disposable local Linux desktop login")
	}
	binary := os.Getenv("LAZYCLASH_TEST_MIHOMO")
	if !filepath.IsAbs(binary) {
		t.Fatal("requires LAZYCLASH_TEST_MIHOMO pointing to an absolute executable path")
	}
	var probes []func(*App, int)
	for _, helper := range filepath.SplitList(os.Getenv("LAZYCLASH_TEST_DESKTOP_CLIENT")) {
		probes = append(probes, desktopProbe(t, helper))
	}
	if len(probes) == 0 {
		t.Fatal("set LAZYCLASH_TEST_DESKTOP_CLIENT to one or more native client paths")
	}
	runLiveDesktopSystemProxy(t, binary, func(a *App, port int) {
		for _, probe := range probes {
			probe(a, port)
		}
	})
}

func desktopProbe(t *testing.T, helper string) func(*App, int) {
	t.Helper()
	if !filepath.IsAbs(helper) {
		t.Fatal("desktop client must be an absolute executable path")
	}
	// The client must outlive installation and service restarts on an
	// emulated desktop. Each traffic probe has its own deadline below.
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	ip := desktopTrafficAddress(t)
	route, err := exec.CommandContext(ctx, "ip", "-4", "route", "get", ip).Output()
	if err != nil || !strings.Contains(string(route), " dev lo ") {
		t.Fatalf("target must route over the guest loopback device: %s %v", route, err)
	}
	t.Log(strings.TrimSpace(string(route)))
	origin, err := net.Listen("tcp4", net.JoinHostPort(ip, "0"))
	testutil.NoError(t, err)
	type heldRequest struct {
		path    string
		release chan struct{}
	}
	pending := make(chan heldRequest)
	prefix := "/" + randomID() + "/"
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Connection", "close")
		if !strings.HasPrefix(r.URL.Path, prefix) {
			http.NotFound(w, r)
			return
		}
		req := heldRequest{r.URL.Path, make(chan struct{})}
		select {
		case pending <- req:
		case <-r.Context().Done():
			return
		}
		select {
		case <-req.release:
			io.WriteString(w, r.URL.Path)
		case <-r.Context().Done():
		}
	})}
	go server.Serve(origin)
	t.Cleanup(func() { server.Close() })
	client := exec.CommandContext(ctx, helper)
	input, err := client.StdinPipe()
	testutil.NoError(t, err)
	// The harness owns its GUI subprocesses and uses EOF to close them.
	client.Cancel = input.Close
	client.WaitDelay = 8 * time.Second
	client.Stderr = os.Stderr
	out, err := client.StdoutPipe()
	testutil.NoError(t, err)
	testutil.NoError(t, client.Start())
	t.Cleanup(func() { cancel(); client.Wait() })
	replies := make(chan string, 1)
	go func() {
		defer close(replies)
		lines := bufio.NewScanner(out)
		for lines.Scan() {
			select {
			case replies <- lines.Text():
			case <-ctx.Done():
				return
			}
		}
	}()
	reply := func(timeout time.Duration) string {
		t.Helper()
		select {
		case line, ok := <-replies:
			if !ok {
				t.Fatal("desktop client closed its output")
			}
			return line
		case <-time.After(timeout):
			t.Fatal("desktop client response timed out")
			return ""
		}
	}
	if reply(30*time.Second) != "ready" {
		t.Fatal("persistent desktop client did not start")
	}
	t.Logf("desktop client %s PID %d, guest origin %s", filepath.Base(client.Path), client.Process.Pid, origin.Addr())
	first := true
	return func(a *App, port int) {
		t.Helper()
		start := time.Now()
		limit := start.Add(6 * time.Second)
		// KIO spawns its first worker on demand. Only the initial direct
		// baseline includes cold startup. All settings changes keep 6 s.
		if first && port == 0 {
			limit = time.Now().Add(30 * time.Second)
		}
		first = false
		for attempt := 0; ; attempt++ {
			path := prefix + randomID()
			if _, err := fmt.Fprintln(input, "http://"+origin.Addr().String()+path); err != nil {
				t.Fatal(err)
			}
			var request heldRequest
			select {
			case request = <-pending:
			case response, open := <-replies:
				if !open {
					t.Fatal("desktop client stdout closed before reaching the origin")
				}
				if response != "request-failed" {
					t.Fatalf("unexpected response before reaching the origin (%d bytes)", len(response))
				}
				if time.Now().After(limit) {
					t.Fatalf("desktop client still failed before reaching the origin after %d retries", attempt)
				}
				if attempt == 0 {
					t.Log("first request failed before reaching the origin, retrying with a fresh URL")
				}
				time.Sleep(100 * time.Millisecond)
				continue
			case <-time.After(time.Until(limit)):
				t.Fatalf("desktop client did not reach the guest origin after %d retries", attempt)
			}
			observed := func() string {
				defer close(request.release)
				if request.path != path {
					t.Fatal("unexpected request path at guest origin")
				}
				return desktopConnectionPort(t, ctx, a, origin.Addr().(*net.TCPAddr), port)
			}()
			if reply(6*time.Second) != path {
				t.Fatal("client did not receive the fresh origin response")
			}
			if observed == strconv.Itoa(port) {
				t.Logf("%s PID %d, guest origin %s, /connections observed mixed inbound %s (0 = direct), retries=%d, elapsed=%v", filepath.Base(helper), client.Process.Pid, origin.Addr(), observed, attempt, time.Since(start).Round(time.Millisecond))
				return
			}
			if attempt == 0 {
				t.Logf("first request used inbound %s, want %d", observed, port)
			}
			if time.Now().After(limit) {
				t.Fatalf("held request on mixed inbound %s, want %d", observed, port)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
}

func desktopTrafficAddress(t *testing.T) string {
	t.Helper()
	addresses, err := net.InterfaceAddrs()
	testutil.NoError(t, err)
	for _, address := range addresses {
		if ip, ok := address.(*net.IPNet); ok && ip.IP.To4() != nil && ip.IP.IsGlobalUnicast() {
			return ip.IP.String()
		}
	}
	t.Fatal("guest needs an IPv4 interface address")
	return ""
}

func desktopConnectionPort(t *testing.T, ctx context.Context, a *App, target *net.TCPAddr, expected int) string {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://mihomo/connections", nil)
	testutil.NoError(t, err)
	transport := &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", a.controlSocket())
		},
	}
	client := http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	testutil.NoError(t, err)
	defer resp.Body.Close()
	var frame struct{ Connections json.RawMessage }
	var connections []struct {
		Metadata struct {
			Type, Host, DestinationIP, SourceIP      string
			DestinationPort, SourcePort, InboundPort json.Number
		}
	}
	// The controller returns null for an empty connection list.
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&frame) != nil || json.Unmarshal(frame.Connections, &connections) != nil {
		t.Fatal("Mihomo /connections did not return a connection list")
	}
	for _, row := range connections {
		m := row.Metadata
		if m.DestinationPort.String() != strconv.Itoa(target.Port) || (m.DestinationIP != target.IP.String() && m.Host != target.IP.String()) {
			continue
		}
		if m.InboundPort.String() != "" {
			if m.InboundPort.String() == strconv.Itoa(expected) {
				t.Logf("Mihomo /connections type=%s src=%s:%s dst=%s inboundPort=%s", m.Type, m.SourceIP, m.SourcePort, target, m.InboundPort)
			}
			return m.InboundPort.String()
		}
		if expected == 0 {
			return "proxied"
		}
		// Older Mihomo versions omit inboundPort. Correlate the live API source
		// tuple with the established socket of this exact core's service PID.
		status, err := a.Snapshot(ctx)
		testutil.NoError(t, err)
		sockets, err := exec.CommandContext(ctx, "ss", "-tnHp", "state", "established", "sport", "=", ":"+strconv.Itoa(expected), "and", "dport", "=", ":"+m.SourcePort.String()).Output()
		testutil.NoError(t, err)
		if strings.Contains(string(sockets), net.JoinHostPort(m.SourceIP, m.SourcePort.String())) && strings.Contains(string(sockets), fmt.Sprintf("pid=%d,", status.Service.PID)) {
			t.Logf("Mihomo /connections type=%s src=%s:%s dst=%s, ss mixed port=%d core PID=%d", m.Type, m.SourceIP, m.SourcePort, target, expected, status.Service.PID)
			return strconv.Itoa(expected)
		}
		return "unmatched"
	}
	return "0"
}
