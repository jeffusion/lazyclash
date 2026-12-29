package sysproxy

import (
	"github.com/nelvko/lazyclash/internal/testutil"

	"bufio"
	"context"
	_ "embed"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

//go:embed testdata/firefox_client.py
var firefoxClientProgram string

// The client keeps one default GIO resolver and socket client for the entire
// session. Its origin and two test proxies listen only on IPv4 loopback.
type desktopClient struct {
	t             *testing.T
	input         io.WriteCloser
	output        *bufio.Scanner
	first, second int
}

func testClientPath(t *testing.T) string {
	t.Helper()
	helper := os.Getenv("LAZYCLASH_TEST_DESKTOP_CLIENT")
	if !filepath.IsAbs(helper) {
		t.Fatal("set LAZYCLASH_TEST_DESKTOP_CLIENT to the absolute path of a native test client")
	}
	return helper
}

type gioClient struct {
	t                        *testing.T
	input                    io.WriteCloser
	output                   *bufio.Scanner
	origin, loopback, preset string
	first, second            int
}

func newDesktopClient(t *testing.T, ctx context.Context) *gioClient {
	t.Helper()
	// The resolver connects to one of two proxy markers via CONNECT,
	// or directly to an origin marker. Return a body only for the route
	// requested by this probe.
	marker := func(addr, name string, proxy bool) *net.TCPAddr {
		l, err := net.Listen("tcp4", addr+":0")
		testutil.NoError(t, err)
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !proxy {
				w.Header().Set("Connection", "close")
				io.WriteString(w, "/"+name)
				return
			}
			if r.Method != http.MethodConnect {
				return
			}
			conn, rw, err := w.(http.Hijacker).Hijack()
			if err != nil {
				return
			}
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(5 * time.Second))
			io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n")
			if _, err := http.ReadRequest(rw.Reader); err == nil {
				fmt.Fprintf(conn, "HTTP/1.0 200 OK\r\nConnection: close\r\n\r\n/%s", name)
			}
		})}
		go srv.Serve(l)
		t.Cleanup(func() { srv.Close() })
		return l.Addr().(*net.TCPAddr)
	}
	url := func(ip, name string) string {
		addr := marker(ip, name, false)
		// Some resolvers always bypass literal loopback addresses.
		host := "lc-desktop-" + name + ".test"
		if ips, err := net.LookupHost(host); err == nil && len(ips) == 1 && ips[0] == ip {
			return net.JoinHostPort(host, fmt.Sprint(addr.Port))
		}
		return addr.String()
	}
	c := &gioClient{t: t, origin: url("127.0.0.2", "origin"), preset: url("127.0.0.3", "bypass"),
		loopback: marker("127.0.0.1", "loopback", false).String(), first: marker("127.0.0.1", "first", true).Port,
		second: marker("127.0.0.1", "second", true).Port}
	cmd := exec.CommandContext(ctx, testClientPath(t))
	input, err := cmd.StdinPipe()
	testutil.NoError(t, err)
	cmd.Cancel = input.Close
	cmd.WaitDelay = 10 * time.Second
	output, err := cmd.StdoutPipe()
	testutil.NoError(t, err)
	testutil.NoError(t, cmd.Start())
	t.Cleanup(func() { input.Close(); cmd.Wait() })
	c.input, c.output = input, bufio.NewScanner(output)
	if !c.output.Scan() || c.output.Text() != "ready" {
		t.Fatal("could not start the GIO client")
	}
	t.Logf("GIO client PID %d", cmd.Process.Pid)
	return c
}

func (c *gioClient) check(port int) {
	c.t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	probe := func(address, name string) bool {
		if _, err := fmt.Fprintf(c.input, "http://%s/%s\n", address, name); err != nil || !c.output.Scan() {
			c.t.Fatal("GIO client stopped")
		}
		return c.output.Text() == "/"+name
	}
	want := map[int]string{0: "origin", c.first: "first", c.second: "second"}[port]
	for !probe(c.origin, want) || !probe(c.loopback, "loopback") || !probe(c.preset, "bypass") {
		if time.Now().After(deadline) {
			c.t.Fatalf("GIO client did not confirm port %d and both exceptions", port)
		}
		time.Sleep(80 * time.Millisecond)
	}
	c.t.Logf("existing GIO client confirmed port %d and both exceptions", port)
}

func startDesktopClient(t *testing.T, ctx context.Context, program string) *desktopClient {
	t.Helper()
	cmd := exec.CommandContext(ctx, "/usr/bin/python3", "-I", "-u", "-c", program)
	input, err := cmd.StdinPipe()
	testutil.NoError(t, err)
	cmd.Cancel = input.Close
	cmd.WaitDelay = 10 * time.Second
	output, err := cmd.StdoutPipe()
	testutil.NoError(t, err)
	testutil.NoError(t, cmd.Start())
	t.Cleanup(func() {
		input.Close()
		cmd.Wait()
	})
	c := &desktopClient{t: t, input: input, output: bufio.NewScanner(output)}
	var resolver string
	if !c.output.Scan() {
		t.Fatal("could not start the independent desktop client")
	}
	if _, err := fmt.Sscan(c.output.Text(), &c.first, &c.second, &resolver); err != nil {
		t.Fatal("desktop client did not start its loopback listeners")
	}
	t.Logf("desktop client helper PID %d, client %s", cmd.Process.Pid, resolver)
	return c
}

func (c *desktopClient) check(port int) {
	c.t.Helper()
	if _, err := fmt.Fprintln(c.input, port); err != nil {
		c.t.Fatal(err)
	}
	if !c.output.Scan() || c.output.Text() != "ok" {
		c.t.Fatalf("existing desktop client did not deliver connections to port %d with both bypasses", port)
	}
	c.t.Logf("existing desktop client confirmed actual connection route and bypasses at port %d", port)
}
