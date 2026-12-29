package tun

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/nelvko/lazyclash/internal/process"
	"github.com/nelvko/lazyclash/internal/testutil"
)

func TestNamespaceLockContendsAndHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	lock, err := lockNamespace(ctx)
	testutil.NoError(t, err)
	defer lock.Close()
	second, stop := context.WithTimeout(ctx, 60*time.Millisecond)
	defer stop()
	if f, err := lockNamespace(second); !errors.Is(err, context.DeadlineExceeded) {
		if f != nil {
			f.Close()
		}
		t.Fatalf("overlapping operation acquired a namespace lock: %v", err)
	}
	testutil.NoError(t, lock.Close())
	f, err := lockNamespace(ctx)
	testutil.NoError(t, err)
	testutil.NoError(t, f.Close())
}

func testRegistry(t *testing.T) (*Client, Owner) {
	t.Helper()
	reg, err := localRegistry()
	testutil.NoError(t, err)
	reg.directory = t.TempDir()
	uid := os.Geteuid()
	dir := filepath.Join(reg.directory, strconv.Itoa(uid))
	testutil.NoError(t, os.Mkdir(dir, 0755))
	testutil.NoError(t, os.Chmod(dir, 0755))
	f, err := os.Open(dir)
	testutil.NoError(t, err)
	t.Cleanup(func() { f.Close() })
	// The manager observes another process. Using its own PID here also
	// makes the start time depend on the calling thread under QEMU user mode.
	core := exec.Command("cat")
	input, err := core.StdinPipe()
	testutil.NoError(t, err)
	testutil.NoError(t, core.Start())
	t.Cleanup(func() {
		input.Close()
		testutil.NoError(t, core.Wait())
	})
	st, err := process.ReadStat(core.Process.Pid)
	testutil.NoError(t, err)
	id := Identity{"lazyclash-registry-test", strings.Repeat("d", 24)}
	c := &Client{Approval: Approval{Identity: id}, registry: reg, lock: f, pid: core.Process.Pid, Operation: NewOperation()}
	return c, Owner{Identity: id, UID: uid, PID: c.pid, StartTicks: st.StartTicks, Namespace: reg.namespace, PIDNamespace: reg.pidNamespace,
		Boot: reg.boot, Operation: c.Operation, Phase: Preparing}
}

func TestNamespaceReservationSurvivesHiddenProcess(t *testing.T) {
	c, o := testRegistry(t)
	for _, cause := range []error{os.ErrNotExist, os.ErrPermission} {
		peer := o
		peer.UID++
		// This PID exists but the caller cannot see its /proc entry.
		if live, err := peer.matchProcess(process.Stat{}, cause); !live || err != nil {
			t.Fatalf("hidden peer lost a pending reservation for %v: %v", cause, err)
		}
		if live, err := o.matchProcess(process.Stat{}, cause); live || !errors.Is(err, cause) {
			t.Fatalf("accepted an unverifiable local process for %v: %v", cause, err)
		}
	}
	testutil.NoError(t, c.publish(o))
	other := c.registry
	other.pidNamespace = "pid:[0]"
	if got, err := other.find(); err == nil || got.PID != o.PID {
		t.Fatalf("used a PID outside its namespace: %+v, %v", got, err)
	}
	if got, err := c.registry.find(); err != nil || got.PID != o.PID {
		t.Fatalf("lost the original reservation: %+v, %v", got, err)
	}
}

func TestNamespaceOwnerTransactionAndStaleWriter(t *testing.T) {
	c, o := testRegistry(t)
	if err := c.publish(o); err != nil {
		t.Fatal(err)
	}
	got, err := c.registry.find()
	testutil.NoError(t, err)
	if !reflect.DeepEqual(o, got) {
		t.Fatalf("lost pending reservation: %#v", got)
	}
	if o.Namespace == "" || o.Operation == "" || o.Account() == "" {
		t.Fatal("missing coordination identity")
	}
	other := *c
	other.Service = "lazyclash-elsewhere"
	if other.Owns(o) {
		t.Fatal("different service claimed the same UID")
	}
	if err := other.Withdraw(t.Context()); err != nil {
		t.Fatal(err)
	}
	testutil.NoError(t, other.Release(t.Context()))
	past := *c
	testutil.NoError(t, c.Withdraw(t.Context()))
	if err := past.publish(Owner{}); err == nil {
		t.Fatal("stale operation erased a newer phase")
	}
	got, err = c.registry.find()
	testutil.NoError(t, err)
	if got.Phase != Closing {
		t.Fatal("closing transaction no longer protected")
	}
	testutil.NoError(t, c.Release(t.Context()))
	got, err = c.registry.find()
	testutil.NoError(t, err)
	if got.PID != 0 {
		t.Fatal("released reservation remained visible")
	}
}

func TestNamespaceOwnerDoesNotInferReleaseFromProcessExit(t *testing.T) {
	for _, name := range []string{"pid reused", "device remains", "old device remains", "old boot", "different namespace"} {
		t.Run(name, func(t *testing.T) {
			c, o := testRegistry(t)
			o.StartTicks++
			switch name {
			case "device remains":
				o.Device = "lo"
			case "old device remains":
				o.Previous = &Resources{Device: "lo"}
			case "old boot":
				o.Boot = "old"
				o.Device = "lo"
			case "different namespace":
				testutil.NoError(t, c.publish(o))
				c.registry.namespace = "net:[3]"
			}
			if name != "different namespace" {
				testutil.NoError(t, c.publish(o))
			}
			got, err := c.registry.find()
			residual := strings.Contains(name, "remains")
			if (err != nil) != residual || (got.PID != 0) != residual {
				t.Fatalf("unexpected resource check: %#v %v", got, err)
			}
		})
	}
}

func TestInvalidSharedOwnerCannotBeFollowedOrOverwritten(t *testing.T) {
	for _, name := range []string{"link", "fifo", "large", "wrong mode", "malformed", "uid", "namespace", "pid namespace", "device", "instance", "operation", "phase"} {
		t.Run(name, func(t *testing.T) {
			c, o := testRegistry(t)
			p := c.registry.path(o.UID)
			mode := os.FileMode(0644)
			switch name {
			case "link":
				testutil.NoError(t, os.Symlink("absent", p))
			case "fifo":
				testutil.NoError(t, unix.Mkfifo(p, 0644))
			case "large":
				o.Boot = strings.Repeat("X", maxRecord+1)
			case "wrong mode":
				mode = 0666
			case "uid":
				o.UID++
			case "namespace":
				o.Namespace += "x"
			case "pid namespace":
				o.PIDNamespace = ""
			case "device":
				o.Device = "../lo"
			case "instance":
				o.Instance = "bad"
			case "operation":
				o.Operation = ""
			case "phase":
				o.Phase = Active
			}
			if name != "link" && name != "fifo" {
				b, err := json.Marshal(o)
				testutil.NoError(t, err)
				if name == "malformed" {
					b = b[:len(b)-1]
				}
				testutil.NoError(t, os.WriteFile(p, b, mode))
				testutil.NoError(t, os.Chmod(p, mode))
			}
			if _, err := c.registry.find(); err == nil {
				t.Fatal("malformed ownership silently ignored")
			}
			if err := c.publish(Owner{}); err == nil {
				t.Fatal("unchecked ownership deleted")
			}
			if _, err := os.Lstat(p); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAbnormalExitRetainsNativeFirewallClaim(t *testing.T) {
	c, o := testRegistry(t)
	o.InvocationHash = invocationHash("first launch")
	if o.InvocationHash == "" || strings.Contains(o.InvocationHash, "first launch") {
		t.Fatal("exposed launch identifier")
	}
	o.PID = 2147483647
	o.Resources.Redirect = true
	testutil.NoError(t, c.publish(o))
	observed, err := c.registry.find()
	var residual *ResidualError
	if !errors.As(err, &residual) || observed.PID != o.PID {
		t.Fatalf("abnormal exit lost its firewall claim: %v", err)
	}
	for _, token := range []string{"", "later launch"} {
		if err := o.afterExit(token); err == nil {
			t.Fatal("another invocation cleared a firewall claim")
		}
	}
	testutil.NoError(t, o.afterExit("first launch"))
	o.Resources.Redirect = false
	testutil.NoError(t, o.afterExit(""))
	o.Previous = &Resources{Redirect: true}
	if o.afterExit("") == nil {
		t.Fatal("lost an uncommitted auto-redirect transition")
	}
	o.InvocationHash = ""
	if o.afterExit("first launch") == nil {
		t.Fatal("missing evidence matched a clean stop")
	}
}

func TestRevocationRemovesOnlyEmptyOwnershipSlots(t *testing.T) {
	parent := t.TempDir()
	const uid = 12345
	slot := filepath.Join(parent, strconv.Itoa(uid))
	testutil.NoError(t, os.Mkdir(slot, 0755))
	evidence := filepath.Join(slot, "net-42.json")
	testutil.NoError(t, os.WriteFile(evidence, []byte("preserve"), 0644))
	if err := removeEmptySlot(parent, uid); !errors.Is(err, unix.ENOTEMPTY) {
		t.Fatalf("retire occupied slot: %v", err)
	}
	data, err := os.ReadFile(evidence)
	testutil.NoError(t, err)
	if string(data) != "preserve" {
		t.Fatal("changed network evidence")
	}
	testutil.NoError(t, os.Remove(evidence))
	testutil.NoError(t, removeEmptySlot(parent, uid))
	testutil.NoError(t, removeEmptySlot(parent, uid))
	if _, err := os.Lstat(slot); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("revoked slot still writable: %v", err)
	}
	reg := registry{directory: parent, namespace: "net:[42]"}
	if _, raw, err := reg.read(uid); err != nil || raw != nil {
		t.Fatalf("repeated stop after rollback found a record: %q, %v", raw, err)
	}
	foreign := t.TempDir()
	testutil.NoError(t, os.Symlink(foreign, slot))
	if _, _, err := reg.read(uid); err == nil {
		t.Fatal("treated a symlink as a retired slot")
	}
	if err := removeEmptySlot(parent, uid); !errors.Is(err, unix.ENOTDIR) {
		t.Fatalf("retire symlink: %v", err)
	}
	if _, err := os.Lstat(foreign); err != nil {
		t.Fatal(err)
	}
}
