package sysproxy

import (
	"context"
	"errors"
	"maps"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestCallerDesktopRequiresOwnLocalGraphicalLogin(t *testing.T) {
	tests := []struct {
		name  string
		uid   int
		env   map[string]string
		props map[string]string
		want  string
	}{
		{name: "local GNOME Wayland", uid: 1000, want: "gnome"},
		{name: "Ubuntu login", uid: 1000, props: map[string]string{"Desktop": "ubuntu"}, want: "gnome"},
		{name: "GNOME Flashback login", uid: 1000, props: map[string]string{"Desktop": "gnome-flashback-metacity"}, want: "gnome"},
		{name: "local KDE X11", uid: 1000, env: map[string]string{"XDG_CURRENT_DESKTOP": "KDE", "XDG_SESSION_TYPE": "x11", "DISPLAY": ":1", "WAYLAND_DISPLAY": ""}, props: map[string]string{"Desktop": "plasma", "Type": "x11"}, want: "kde"},
		{name: "Cinnamon", uid: 1000, env: map[string]string{"XDG_CURRENT_DESKTOP": "X-Cinnamon"}, props: map[string]string{"Desktop": "cinnamon2d"}, want: "cinnamon"},
		{name: "MATE", uid: 1000, env: map[string]string{"XDG_CURRENT_DESKTOP": "MATE"}, props: map[string]string{"Desktop": "mate"}, want: "mate"},
		{name: "Budgie", uid: 1000, env: map[string]string{"XDG_CURRENT_DESKTOP": "Budgie:GNOME"}, props: map[string]string{"Desktop": "ubuntu-budgie"}, want: "budgie"},
		{name: "Unity", uid: 1000, env: map[string]string{"XDG_CURRENT_DESKTOP": "Unity:Unity7:ubuntu"}, props: map[string]string{"Desktop": "unity"}, want: "unity"},
		{name: "Deepin", uid: 1000, env: map[string]string{"XDG_CURRENT_DESKTOP": "Deepin"}, props: map[string]string{"Desktop": "deepin"}, want: "deepin"},
		{name: "DDE native shell", uid: 1000, env: map[string]string{"XDG_CURRENT_DESKTOP": "DDE"}, props: map[string]string{"Desktop": "deepin"}, want: "deepin"},
		{name: "Pantheon", uid: 1000, env: map[string]string{"XDG_CURRENT_DESKTOP": "Pantheon"}, props: map[string]string{"Desktop": "pantheon"}, want: "pantheon"},
		{name: "UKUI", uid: 1000, env: map[string]string{"XDG_CURRENT_DESKTOP": "UKUI"}, props: map[string]string{"Desktop": "ukui"}, want: "ukui"},
		{name: "unsupported session with GNOME components", uid: 1000, env: map[string]string{"XDG_CURRENT_DESKTOP": "XFCE:GNOME"}, props: map[string]string{"Desktop": ""}},
		{name: "Deepin session file without DesktopNames", uid: 1000, env: map[string]string{"XDG_CURRENT_DESKTOP": ""}, props: map[string]string{"Desktop": "deepin"}, want: "deepin"},
		{name: "unidentified desktop", uid: 1000, env: map[string]string{"XDG_CURRENT_DESKTOP": ""}, props: map[string]string{"Desktop": ""}},
		{name: "SSH cannot borrow logind desktop fallback", uid: 1000, env: map[string]string{"XDG_CURRENT_DESKTOP": ""}, props: map[string]string{"Desktop": "deepin", "Remote": "yes"}},
		{name: "root desktop login", uid: 0, want: "gnome"},
		{name: "sudo root", uid: 0, env: map[string]string{"SUDO_USER": "alice"}},
		{name: "sudo login shell", uid: 0, env: map[string]string{"SUDO_UID": "1000", "SUDO_COMMAND": "/bin/bash"}},
		{name: "sudo markers removed", uid: 0, props: map[string]string{"User": "1000"}},
		{name: "SSH with desktop environment and forwarded X11", uid: 1000, env: map[string]string{"SSH_CONNECTION": "host client server port", "DISPLAY": "localhost:10.0"}},
		{name: "SSH same UID cleared markers and selected desktop ID", uid: 1000, props: map[string]string{"Id": "4", "Remote": "yes", "Type": "tty", "Seat": ""}},
		{name: "stale graphical session", uid: 1000, env: map[string]string{"XDG_SESSION_ID": "8"}},
		{name: "remote graphical login", uid: 1000, props: map[string]string{"Remote": "yes"}},
		{name: "remote multiplexer attachment unknown", uid: 1000, env: map[string]string{"TMUX": "/tmp/tmux-1000/default,12,0"}},
		{name: "inactive login", uid: 1000, props: map[string]string{"Active": "no"}},
		{name: "local display without seat", uid: 1000, props: map[string]string{"Seat": ""}, want: "gnome"},
		{name: "greeter", uid: 1000, props: map[string]string{"Class": "greeter"}},
		{name: "non desktop", uid: 1000, env: map[string]string{"XDG_CURRENT_DESKTOP": "XFCE"}},
		{name: "desktop disagrees with logind", uid: 1000, props: map[string]string{"Desktop": "plasma"}},
		{name: "desktop environment copied into XFCE", uid: 1000, props: map[string]string{"Desktop": "xfce"}},
		{name: "session type disagrees with logind", uid: 1000, props: map[string]string{"Type": "tty"}},
		{name: "Wayland through Xwayland", uid: 1000, env: map[string]string{"DISPLAY": ":0", "WAYLAND_DISPLAY": ""}, want: "gnome"},
		{name: "forwarded X11 display", uid: 1000, env: map[string]string{"XDG_SESSION_TYPE": "x11", "DISPLAY": "localhost:10.0"}, props: map[string]string{"Type": "x11"}},
		{name: "desktop alias without distribution rules", uid: 1000, props: map[string]string{"Desktop": "custom-release"}, want: "gnome"},
		{name: "mixed case and session fallback", uid: 1000, env: map[string]string{"XDG_CURRENT_DESKTOP": "", "XDG_SESSION_DESKTOP": "PlasmaWayland"}, props: map[string]string{"Desktop": ""}, want: "kde"},
		{name: "Pantheon Wayland from logind", uid: 1000, env: map[string]string{"XDG_CURRENT_DESKTOP": ""}, props: map[string]string{"Desktop": "pantheon-wayland"}, want: "pantheon"},
		{name: "generic GNOME hint cannot override COSMIC", uid: 1000, env: map[string]string{"XDG_CURRENT_DESKTOP": "COSMIC:GNOME"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{"XDG_SESSION_ID": "3", "XDG_CURRENT_DESKTOP": "ubuntu:GNOME", "WAYLAND_DISPLAY": "wayland-0", "XDG_SESSION_TYPE": "wayland"}
			maps.Copy(env, tc.env)
			props := map[string]string{"User": strconv.Itoa(tc.uid), "Id": "3", "Seat": "seat0", "Active": "yes", "Remote": "no", "Type": "wayland", "Desktop": "gnome", "Class": "user"}
			maps.Copy(props, tc.props)
			get := func(k string) string { return env[k] }
			u, _ := strconv.Atoi(props["User"])
			l := login{id: props["Id"], uid: uint32(u), active: props["Active"] == "yes", remote: props["Remote"] == "yes", kind: props["Type"], class: props["Class"], desktop: props["Desktop"]}
			var got string
			if localCaller(tc.uid, tc.uid, get) && displaySocket("/run/user/1000", get("WAYLAND_DISPLAY"), get("DISPLAY")) != "" {
				got, _ = selectDesktop(tc.uid, get, l, nil, unexpectedProcessLookup(t))
			}
			if got != tc.want {
				t.Fatalf("desktop = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestUserManagerRequiresUniqueLocalLogin(t *testing.T) {
	active := login{id: "3", uid: 1000, kind: "wayland", class: "user", active: true, desktop: "kde"}
	remote, other, second := active, active, active
	remote.remote = true
	other.uid = 1001
	second.id = "4"
	if got, err := localLogin(1000, []login{other, active, remote}); err != nil || got != active {
		t.Fatalf("user service: %+v %v", got, err)
	}
	if _, err := localLogin(1000, []login{remote, other}); err != errLogin {
		t.Fatal(err)
	}
	if _, err := localLogin(1000, []login{active, second}); err != errAmbiguous {
		t.Fatal(err)
	}
}

func TestDesktopShellCompatibility(t *testing.T) {
	const uid = 1000
	for _, tc := range []struct {
		want, kind, desktop, current, service string
	}{
		{"budgie", "x11", "budgie-desktop", "Budgie:GNOME", "org.buddiesofbudgie.BudgieScreenshot"},
		{"unity", "x11", "unity", "Unity:Unity7:ubuntu", "com.canonical.Unity"},
		{"pantheon", "x11", "pantheon", "Pantheon", "io.elementary.gala"},
		{"pantheon", "wayland", "pantheon-wayland", "Pantheon", "io.elementary.gala"},
	} {
		t.Run(tc.desktop, func(t *testing.T) {
			l := login{id: "3", uid: uid, kind: tc.kind, class: "user", active: true, desktop: tc.desktop}
			env := map[string]string{"XDG_CURRENT_DESKTOP": tc.current, "DESKTOP_SESSION": tc.desktop,
				"XDG_SESSION_DESKTOP": tc.desktop, "XDG_SESSION_TYPE": tc.kind}
			if tc.kind == "wayland" {
				env["WAYLAND_DISPLAY"] = "wayland-0"
			} else {
				env["DISPLAY"] = ":1"
			}
			get := func(k string) string { return env[k] }
			names := []string{tc.service, "org.gnome.Shell"}
			pids := map[string]uint32{"org.gnome.Shell": 42, tc.service: 42}
			lookup := func(name string) (uint32, error) { return pids[name], nil }
			for _, session := range []login{l, {}} {
				if got, err := selectDesktop(uid, get, session, names, lookup); err != nil || got != tc.want {
					t.Errorf("login %q: got %q, %v", session.id, got, err)
				}
			}
			if _, err := selectDesktop(uid, get, l, []string{"org.gnome.Shell"}, unexpectedProcessLookup(t)); err != errAmbiguous {
				t.Errorf("unverified GNOME name: %v", err)
			}
			if _, err := selectDesktop(uid, get, l, append(names, "org.kde.plasmashell"), unexpectedProcessLookup(t)); err != errAmbiguous {
				t.Errorf("multiple desktop shells: %v", err)
			}
			pids[tc.service]++
			if _, err := selectDesktop(uid, get, l, names, lookup); err != errAmbiguous {
				t.Errorf("different owners: %v", err)
			}
			l.desktop = "gnome"
			if _, err := selectDesktop(uid, get, l, names, unexpectedProcessLookup(t)); err != errAmbiguous {
				t.Errorf("conflicting login: %v", err)
			}
		})
	}
}

func unexpectedProcessLookup(t *testing.T) func(string) (uint32, error) {
	return func(name string) (uint32, error) {
		t.Fatalf("unnecessary process lookup for %s", name)
		return 0, nil
	}
}

func TestShellAliasNeedsVerifiedOwners(t *testing.T) {
	names := []string{"org.gnome.Shell", "io.elementary.gala"}
	for _, missing := range names {
		for _, failure := range []error{nil, errors.New("name lost")} {
			err := verifyShellAlias("pantheon", names, func(name string) (uint32, error) {
				if name == missing {
					return 0, failure
				}
				return 42, nil
			})
			if err != errBus {
				t.Errorf("missing %s (lookup error %v): %v", missing, failure, err)
			}
		}
	}
}

func TestNoLoginManagerNeedsDesktopBusEvidence(t *testing.T) {
	env := func(key string) string { return map[string]string{"XDG_CURRENT_DESKTOP": "GNOME"}[key] }
	selectWithoutLogin := func(uid int, names ...string) (string, error) {
		return selectDesktop(uid, env, login{}, names, unexpectedProcessLookup(t))
	}
	if _, err := selectWithoutLogin(1000); err != errLogin {
		t.Fatal(err)
	}
	if got, err := selectWithoutLogin(1000, "org.gnome.Shell"); err != nil || got != "gnome" {
		t.Fatal(got, err)
	}
	// Ubuntu Dock advertises the Unity launcher API inside GNOME Shell.
	if got, err := selectWithoutLogin(1000, "org.gnome.Shell", "com.canonical.Unity"); err != nil || got != "gnome" {
		t.Fatal(got, err)
	}
	if _, err := selectWithoutLogin(1000, "com.canonical.Unity"); err != errLogin {
		t.Fatal(err)
	}
	if _, err := selectWithoutLogin(0, "org.gnome.Shell"); err != errLogin {
		t.Fatal(err)
	}
	if _, err := selectWithoutLogin(1000, "org.kde.plasmashell"); err != errAmbiguous {
		t.Fatal(err)
	}
	if _, err := selectWithoutLogin(1000, "org.kde.plasmashell", "org.gnome.Shell"); err != errAmbiguous {
		t.Fatal(err)
	}
	if localCaller(1000, 0, env) {
		t.Fatal("accepted uid change")
	}
}

func TestUserBusSocketAndTimeout(t *testing.T) {
	dir := privateDir(t)
	socket := filepath.Join(dir, "bus")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	address := "unix:path=" + socket
	for _, addr := range []string{"", address, address + ",guid=00112233445566778899aabbccddeeff"} {
		if got := sessionSocket(addr, dir, os.Getuid()); got != socket {
			t.Fatalf("bus %q: got %q", addr, got)
		}
	}
	for _, addr := range []string{"tcp:host=localhost", "unix:abstract=bus", "unixexec:path=/bin/true", address + ",guid=a", address + ";" + address, "unix:path=" + dir + "/x/../bus"} {
		if got := sessionSocket(addr, dir, os.Getuid()); got != "" {
			t.Fatalf("accepted %q", addr)
		}
	}
	if got := sessionSocket(address, dir, os.Getuid()+1); got != "" {
		t.Fatal("accepted foreign bus")
	}
	if got := sessionSocket(address, t.TempDir(), os.Getuid()); got != "" {
		t.Fatal("accepted a socket outside the runtime directory")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if bus, err := openBus(ctx, socket); err == nil {
		bus.Close()
		t.Fatal("accepted a hung bus")
	}
}

func TestInspectReportsReasonWithoutStartingABus(t *testing.T) {
	t.Setenv("SSH_CONNECTION", "remote")
	s, err := Inspect(t.Context(), "owner")
	if err != nil || s.Available || s.Detail == "" {
		t.Fatalf("SSH: %+v %v", s, err)
	}
	if err := Set(t.Context(), "owner", 1234, nil); !errors.Is(err, errUnavailable) {
		t.Fatal(err)
	}
	if err := Reconcile(t.Context(), "owner", 0, nil); err != nil {
		t.Fatal(err)
	}
}

func TestDisplaySocketStaysLocal(t *testing.T) {
	for _, tc := range []struct{ wayland, display, want string }{
		{"wayland-1", "", "/run/user/501/wayland-1"},
		{"/run/user/501/wayland-1", "", "/run/user/501/wayland-1"},
		{"/run/user/0/wayland-0", "", ""},
		{"../wayland-0", "", ""},
		{"", ":91.0", "/tmp/.X11-unix/X91"},
		{"", "unix:0", "/tmp/.X11-unix/X0"},
		{"", ":1.x", ""},
		{"", ":91/../../other", ""},
		{"", "localhost:10.0", ""},
	} {
		if got := displaySocket("/run/user/501", tc.wayland, tc.display); got != tc.want {
			t.Errorf("displaySocket(%q, %q) = %q, want %q", tc.wayland, tc.display, got, tc.want)
		}
	}
}

// Run from the actual terminal, its sudo/login shell, and an SSH login of the
// same user. The check is read-only and never changes desktop settings.
func TestLiveDesktopSession(t *testing.T) {
	want := os.Getenv("LAZYCLASH_TEST_DESKTOP_SESSION")
	switch want {
	case "":
		t.Skip("set LAZYCLASH_TEST_DESKTOP_SESSION to a desktop family or none")
	case "none":
		want = ""
	case "gnome", "kde", "cinnamon", "mate", "budgie", "unity", "deepin", "pantheon", "ukui":
	default:
		t.Fatalf("invalid expected desktop %q", want)
	}
	if got := CurrentDesktop(context.Background()); got != want {
		t.Fatalf("desktop = %q, want %q", got, want)
	}
}
