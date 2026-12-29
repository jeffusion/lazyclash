package sysproxy

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nelvko/lazyclash/internal/testutil"
)

func TestDconfChangeMatchesGLib(t *testing.T) {
	// Generated independently with GVariantBuilder, a{smv}, in key order.
	const glib = "2f73797374656d2f70726f78792f687474702f706f727400d21e000000690018" +
		"2f73797374656d2f70726f78792f69676e6f72652d686f737473000000000000" +
		"6c6f63616c686f7374003a3a31000a0e006173001b0000002f73797374656d2f" +
		"70726f78792f6d6f646500000000000013000000000000002f73797374656d2f" +
		"70726f78792f7573652d73616d652d70726f787900000000000062001d2055719d"
	_, f := newFake(t)
	f.live["mode"] = field{"none", true}
	target := maps.Clone(f.live)
	target["mode"] = field{"none", false}
	target["http.port"] = field{float64(7890), true}
	target["ignore-hosts"] = field{[]any{"localhost", "::1"}, true}
	target["use-same-proxy"] = field{false, true}
	got, err := changeset(&change{f.live, target})
	if err != nil || hex.EncodeToString(got) != glib {
		t.Fatalf("dconf payload differs from GLib: %x, %v", got, err)
	}
	if got, err := changeset(&change{target, target}); err != nil || len(got) != 0 {
		t.Fatalf("nonempty no-op: %v", err)
	}
	for _, v := range []any{false, "string", float64(65536), float64(-1), float64(3.1), nil} {
		target["http.port"] = field{v, true}
		if _, err := changeset(&change{f.live, target}); err == nil {
			t.Fatal("invalid port serialized")
		}
	}
}

func TestGVariantOffsetsAndTypes(t *testing.T) {
	for _, n := range []int{0, 1, 250, 251, 252, 253, 254, 255, 256, 65529, 65530, 65531, 65535, 65536} {
		want := []any{"", strings.Repeat("a", n), "example.org", "主机"}
		raw, err := encodeValue(want, "as")
		if err != nil {
			t.Fatal(err)
		}
		got, err := decodeValue(raw, "as")
		if err != nil || !reflect.DeepEqual(want, got) {
			t.Fatalf("array size %d: %v", n, err)
		}
	}
	for kind, values := range map[string][]any{"b": {false, true}, "i": {float64(0), float64(65535)}, "s": {"", "u\\'v"}, "as": {[]any{}, []any{"", "a", "b"}}} {
		for _, want := range values {
			raw, err := encodeValue(want, kind)
			if err != nil {
				t.Fatal(err)
			}
			got, err := decodeVariant(append(raw, "\x00"+kind...), kind)
			if err != nil || !reflect.DeepEqual(want, got) {
				t.Fatalf("GVariant %s: got %#v, %v", kind, got, err)
			}
		}
	}
	for kind, values := range map[string][]string{
		"s": {"", "no terminator", "a\x00b\x00", "\xff\x00"}, "b": {"", "\x02"}, "i": {"a", "\xff\xff\xff\xff"},
		"as": {"\x00", "\x01", "\x00\x02", "a\x00\x01\x02", "\x00\x00\x02\x01", strings.Repeat("\xff", 400)},
	} {
		for _, raw := range values {
			if _, err := decodeValue([]byte(raw), kind); err == nil {
				t.Fatalf("invalid %s accepted", kind)
			}
		}
	}
}

func TestDconfProfilePrecedence(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	dir := t.TempDir()
	t.Setenv("XDG_DATA_DIRS", dir+":relative:")
	if got := dataDirs(); !slices.Equal(got, []string{dir}) {
		t.Fatal(got)
	}
	t.Setenv("GSETTINGS_BACKEND", "memory")
	if _, err := dconfProfile(); err != errProfile {
		t.Fatal("allowed memory backend")
	}
	t.Setenv("GSETTINGS_BACKEND", "dconf")
	t.Setenv("DCONF_PROFILE", "nonstandard")
	if _, err := dconfProfile(); err != errProfile {
		t.Fatal("allowed a different dconf profile")
	}
	got, err := systemDatabases("# test\n user-db:user \nsystem-db:site # custom\nsystem-db:local\n")
	if err != nil || !slices.Equal(got, []string{"/etc/dconf/db/site", "/etc/dconf/db/local"}) {
		t.Fatal(got, err)
	}
	for _, data := range []string{"", "system-db:site", "user-db:other", "service-db:keyfile/user", "system-db:site\nuser-db:user", "user-db:user\nsystem-db:../unsafe"} {
		if _, err := systemDatabases(data); err != errProfile {
			t.Fatalf("unsupported profile accepted %q", data)
		}
	}
}

func TestCompiledSchemaDefaults(t *testing.T) {
	// These are the native tuple signatures for a bounded port and an enum.
	for _, tc := range []struct {
		raw, kind string
		want      any
	}{
		{"\x90\x1f\x00\x00r\x00\x00\x00\x00\x00\x00\x00\xff\xff\x00\x00\x00(i(y(ii)))", "i", float64(8080)},
		{"none\x00\x00\x00\x00e\x00\x00\x00\x00\x00\x00\x00\xffnone\x00\x00\xff\x01\x00\x00\x00\xffmanual\x00\x00\x00\x00\xff\x02\x00\x00\x00\xffauto\x00\x00\xff\x05\x00(s(yau))", "s", "none"},
		{"\x01\x00(b)", "b", true},
		{"\x00(as)", "as", []any{}},
	} {
		got, err := schemaDefault([]byte(tc.raw), tc.kind)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("compiled %s default: %#v %v", tc.kind, got, err)
		}
	}
	for _, s := range []string{"\x00(s(yau))", "none\x00\x00(s(ya{sv}))", "manual\x00\xff\x00(s(yau))", "manual\x00\x00s"} {
		if _, err := schemaDefault([]byte(s), "s"); err == nil {
			t.Fatal("unknown metadata was ignored")
		}
	}
}

// Use the desktop's own compiler to check the policy index independently
// of both our GVDB fixture and the currently logged-in user's database.
func TestCompiledDconfPolicy(t *testing.T) {
	compiler, err := exec.LookPath("dconf")
	if err != nil {
		t.Skip("optional dconf compiler is not installed")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "local.d")
	locks := filepath.Join(src, "locks")
	if err := os.MkdirAll(locks, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "00-proxy"), []byte("[system/proxy]\nmode='auto'\nignore-hosts=['corporate.test']\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"/unrelated/setting", "/system/proxy/mode", "/system/proxy/http/port"} {
		if err := os.WriteFile(filepath.Join(locks, "policy"), []byte(key+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "local")
		if out, err := exec.CommandContext(t.Context(), compiler, "compile", path, src).CombinedOutput(); err != nil {
			t.Fatalf("compile policy: %s %v", out, err)
		}
		values := snapshot{}
		err := readDconfLayer(path, false, values)
		if strings.HasPrefix(key, "/system/proxy/") {
			if err != errPolicy {
				t.Fatalf("lock on %s: %v", key, err)
			}
		} else if err != nil || !reflect.DeepEqual(values, snapshot{
			"mode": {"auto", false}, "ignore-hosts": {[]any{"corporate.test"}, false},
		}) {
			t.Fatalf("inherited settings: %v %v", values, err)
		}
	}
}

func TestDconfProtectsUserFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "user")
	if err := os.WriteFile(path, testGVDB(), 0400); err != nil {
		t.Fatal(err)
	}
	if err := readDconfLayer(path, false, snapshot{}); err != nil {
		t.Fatalf("read-only system database: %v", err)
	}
	if err := readDconfLayer(path, true, snapshot{}); err != errDatabase {
		t.Fatalf("read-only user database: %v", err)
	}
	// dconf-service creates its private directory as 0700, but the
	// database itself follows the service's umask, often 0002.
	testutil.NoError(t, os.Chmod(path, 0664))
	testutil.NoError(t, os.Chmod(dir, 0700))
	if err := readDconfLayer(path, true, snapshot{}); err != nil {
		t.Fatalf("database in a private directory: %v", err)
	}
	testutil.NoError(t, os.Chmod(dir, 0755))
	if err := readDconfLayer(path, true, snapshot{}); err != errDatabase {
		t.Fatalf("group-writable database in an accessible directory: %v", err)
	}
	testutil.NoError(t, os.Chmod(path, 0600))
	if err := os.Link(path, path+".link"); err != nil {
		t.Fatal(err)
	}
	if err := readDconfLayer(path, true, snapshot{}); err != errDatabase {
		t.Fatalf("hard-linked user database: %v", err)
	}
}

// One bucket, two items. The key consists of a parent prefix and a leaf.
// Deliberately put the value outside the table, as in a real dconf file.
func testGVDB() []byte {
	buf := make([]byte, 112)
	copy(buf, "GVariant")
	put := func(at, n int) { binary.LittleEndian.PutUint32(buf[at:], uint32(n)) }
	put(16, 24)
	put(20, 84)
	put(28, 1)
	put(36+4, -1)
	put(36+8, 84)
	buf[36+12] = 14
	buf[36+14] = 'L'
	hash := uint32(5381)
	for _, b := range []byte("/system/proxy/mode") {
		hash = 33*hash + uint32(b)
	}
	put(60, int(hash))
	put(60+8, 98)
	buf[60+12] = 4
	buf[60+14] = 'v'
	put(60+16, 104)
	put(60+20, 111)
	copy(buf[84:], "/system/proxy/mode")
	copy(buf[104:], "none\x00\x00s")
	return buf
}

func TestGVDBLayerAndBounds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "user")
	for _, test := range []struct {
		name   string
		mutate func([]byte)
	}{
		{"valid", nil},
		{"version", func(b []byte) { b[8] = 1 }},
		{"bad table", func(b []byte) { b[16] = 92 }},
		{"overflow", func(b []byte) { b[31] = 0xff }},
		{"bad parent", func(b []byte) { b[64] = 120 }},
		{"invalid key offset", func(b []byte) { b[68] = 0 }},
		{"missing data", func(b []byte) { b[80] = 130 }},
		{"unexpected type", func(b []byte) { b[74] = 'H' }},
	} {
		t.Run(test.name, func(t *testing.T) {
			raw := testGVDB()
			if test.mutate != nil {
				test.mutate(raw)
			}
			if err := os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			fields := snapshot{}
			err := readDconfLayer(path, true, fields)
			if test.mutate == nil {
				if err != nil || fields["mode"] != (field{"none", true}) || len(fields) != 1 {
					t.Fatalf("explicit default lost: %v %v", fields, err)
				}
			} else if !errors.Is(err, errUnavailable) {
				t.Fatalf("malformed index: %v", err)
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(after, raw) {
				t.Fatal("database was modified")
			}
		})
	}
}

func FuzzProxyVariant(f *testing.F) {
	f.Add([]byte("hello\x00\x00s"))
	f.Add([]byte("\x00\x01\x00as"))
	f.Add([]byte("\x00(s(yau))"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<18 {
			return
		}
		for _, kind := range []string{"s", "as", "i", "b"} {
			_, _ = schemaDefault(data, kind)
			_, _ = decodeVariant(data, kind)
		}
	})
}

func TestMergedGSettingsValueFitsReadback(t *testing.T) {
	_, f := newFake(t)
	f.live["ignore-hosts"] = field{[]any{strings.Repeat("a", maxGVDBBlock-10)}, true}
	c := change{f.live, gsettingsTarget(f.live, endpoint{18001, []string{"localhost"}})}
	if _, err := changeset(&c); err != errDatabase {
		t.Fatalf("an unreadable merged GVariant was accepted: %v", err)
	}
}
