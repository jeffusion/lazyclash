package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nelvko/lazyclash/internal/testutil"
)

func TestSystemScopeUsesSystemManagerWithoutLinger(t *testing.T) {
	s, calls := testManager(t)
	s.Scope = System
	s.run = func(_ context.Context, command string, args ...string) ([]byte, error) {
		*calls = append(*calls, command+" "+strings.Join(args, " "))
		if command != "systemctl" || (len(args) > 0 && args[0] == "--user") {
			t.Fatalf("wrong system scope: %s %v", command, args)
		}
		if strings.Contains(strings.Join(args, " "), "--property=SystemState") {
			return []byte("SystemState=running\n"), nil
		}
		return []byte("LoadState=loaded\nActiveState=inactive\nMainPID=0\n"), nil
	}
	testutil.NoError(t, s.CheckPersistent(t.Context()))
	status, err := s.Inspect(t.Context())
	if err != nil || status.Scope != System || status.LingerKnown {
		t.Fatalf("system status: %+v %v", status, err)
	}
}

func TestBothManagersRunUnprivilegedAndKeepFixedLifecycleHooks(t *testing.T) {
	for _, scope := range []Scope{User, System} {
		s, _ := testManager(t)
		s.Scope = scope
		s.Home = "/var/lib/lazyclash/test"
		s.Lifecycle = s.Home + "/installation/lazyclash"
		bin, config, data := "/managed/mihomo", "/managed/current/config.yaml", "/managed/runtime"
		testutil.NoError(t, s.Install(t.Context(), bin, config, data))
		path := filepath.Join(s.UnitDir, s.Name+".service")
		raw, err := os.ReadFile(path)
		testutil.NoError(t, err)
		unit := string(raw)
		prefix := ":"
		if scope == System {
			prefix = "+:"
			if !strings.Contains(unit, "User="+s.Account()) || !strings.Contains(unit, "WantedBy=multi-user.target") || !strings.Contains(unit, "CapabilityBoundingSet=\nAmbientCapabilities=\n") {
				t.Fatal("missing dedicated system account or capability boundary")
			}
		}
		for _, hook := range []string{"ExecStartPre", "ExecStartPost", "ExecStopPost"} {
			if !strings.Contains(unit, hook+"="+prefix) {
				t.Fatalf("bad %s hook scope for %s", hook, scope)
			}
		}
		if strings.Contains(unit, "CAP_NET_") || !strings.Contains(unit, "NoNewPrivileges=true") {
			t.Fatal("Mihomo gained network capabilities")
		}
		s.run = func(context.Context, string, ...string) ([]byte, error) {
			return []byte("FragmentPath=" + path + "\nDropInPaths=\nNeedDaemonReload=no\n"), nil
		}
		testutil.NoError(t, s.Verify(t.Context(), bin, config, data))
		testutil.NoError(t, os.WriteFile(path, append(raw, []byte("AmbientCapabilities=CAP_NET_ADMIN\n")...), 0600))
		if err := s.Verify(t.Context(), bin, config, data); err == nil {
			t.Fatal("accepted privileged unit")
		}
	}
}

func TestAuthorizedSystemdUnitsKeepManagerAndUseOrdinaryBootFile(t *testing.T) {
	for _, scope := range []Scope{User, System} {
		s, _ := testManager(t)
		s.Scope = scope
		s.Home = "/var/lib/lazyclash/test"
		s.Lifecycle = filepath.Join(s.Home, "installation", "lazyclash")
		bin := "/var/lib/lazyclash/cores/1000/mihomo"
		if scope == System {
			bin = filepath.Join(s.Home, "installation", "mihomo")
		}
		raw, err := s.definition(t.Context(), bin, "/managed/current/config.yaml", "/managed/runtime", true)
		testutil.NoError(t, err)
		for _, want := range []string{bin, BootPath(filepath.Join(s.Home, "installation")), "ExecStartPre=", "ExecStartPost=", "ExecStopPost="} {
			if !strings.Contains(raw, want) {
				t.Errorf("missing %s in %s unit", want, scope)
			}
		}
		if strings.Contains(raw, "CAP_NET_RAW") || strings.Contains(raw, "CAP_SYS_ADMIN") || strings.Contains(raw, "current/config.yaml") {
			t.Fatal("excessive privileges or direct TUN boot enabled")
		}
		if scope == System {
			if !strings.Contains(raw, "CapabilityBoundingSet=CAP_NET_ADMIN\nAmbientCapabilities=CAP_NET_ADMIN\n") || !strings.Contains(raw, "NoNewPrivileges=true\n") ||
				!strings.Contains(raw, "User="+s.Account()+"\n") || !strings.Contains(raw, "WantedBy=multi-user.target") {
				t.Fatal("system core must use only the dedicated account and NET_ADMIN")
			}
		} else if strings.Contains(raw, "CAP_NET_") || !strings.Contains(raw, "NoNewPrivileges=false\n") || !strings.Contains(raw, "WantedBy=default.target") {
			t.Fatal("user scope must keep the original manager and use only file capabilities")
		}
	}
}
