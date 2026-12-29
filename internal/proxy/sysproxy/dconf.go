package sysproxy

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/nelvko/lazyclash/internal/store"
)

const (
	errSchema  unavailable = "missing or unsupported proxy schema. Check the desktop GSettings schemas"
	errProfile unavailable = "cannot confirm the dconf user database. Check DCONF_PROFILE and ensure the desktop and terminal use the same XDG_CONFIG_HOME"
	errPolicy  unavailable = "an administrator locked desktop proxy settings. Check the dconf policy or use the terminal proxy"
)

// The exact write set in schema groups. Neither PAC URLs nor credentials
// are read into the backup. Use the same definitions for all three layers
// and for the single Writer.Change call.
var proxyKeys = [...]struct{ name, kind string }{
	{"ftp/host", "s"}, {"ftp/port", "i"},
	{"http/host", "s"}, {"http/port", "i"}, {"http/use-authentication", "b"},
	{"https/host", "s"}, {"https/port", "i"},
	{"ignore-hosts", "as"}, {"mode", "s"}, {"use-same-proxy", "b"},
	{"socks/host", "s"}, {"socks/port", "i"},
}

const proxyRoot = "/system/proxy/"

func dataDirs() []string {
	if dirs := os.Getenv("XDG_DATA_DIRS"); dirs != "" {
		return slices.DeleteFunc(filepath.SplitList(dirs), func(dir string) bool { return !filepath.IsAbs(dir) })
	}
	return []string{"/usr/local/share", "/usr/share"}
}

// Resolve the same profile as dconf. Only a leading user-db:user and
// read-only system databases can be mapped to the Writer/user endpoint.
func dconfProfile() ([]string, error) {
	if backend := os.Getenv("GSETTINGS_BACKEND"); backend != "" && backend != "dconf" {
		return nil, errProfile
	}
	profile := os.Getenv("DCONF_PROFILE")
	if profile != "" && profile != "user" {
		return nil, errProfile
	}
	paths := []string{"/run/dconf/user/" + strconv.Itoa(os.Getuid())}
	if dir := os.Getenv("XDG_RUNTIME_DIR"); profile == "" && filepath.IsAbs(dir) {
		paths = append(paths, filepath.Join(dir, "dconf/profile"))
	}
	for _, dir := range append([]string{"/etc"}, dataDirs()...) {
		paths = append(paths, filepath.Join(dir, "dconf/profile/user"))
	}
	for _, path := range paths {
		info, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, errProfile
		}
		data, err := store.ReadObserved(path, info, 65536)
		if err != nil {
			return nil, errProfile
		}
		return systemDatabases(string(data))
	}
	if profile != "" {
		return nil, errProfile
	}
	return nil, nil
}

func systemDatabases(data string) ([]string, error) {
	var paths []string
	user := false
	for line := range strings.SplitSeq(data, "\n") {
		text, _, _ := strings.Cut(line, "#")
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		if !user && text == "user-db:user" {
			user = true
			continue
		}
		name, ok := strings.CutPrefix(text, "system-db:")
		if !user || !ok || !filepath.IsLocal(name) || name == "." || filepath.Base(name) != name {
			return nil, errProfile
		}
		paths = append(paths, filepath.Join("/etc/dconf/db", name))
	}
	if !user {
		return nil, errProfile
	}
	return paths, nil
}

// Defaults come from the installed compiled schemas (including vendor
// overrides). Confirm each schema's real path before addressing it in dconf.
func schemaDefaults(desktop string) (snapshot, error) {
	dirs := filepath.SplitList(os.Getenv("GSETTINGS_SCHEMA_DIR"))
	home := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(home) {
		home = filepath.Join(os.Getenv("HOME"), ".local/share")
	}
	for _, dir := range append([]string{home}, dataDirs()...) {
		dirs = append(dirs, filepath.Join(dir, "glib-2.0/schemas"))
	}
	root := "org.gnome.system.proxy"
	if desktop == "deepin" {
		root = "com.deepin.wrap.gnome.system.proxy"
	}
	defaults := snapshot{}
	for _, dir := range dirs {
		if !filepath.IsAbs(dir) {
			return nil, errSchema
		}
		db, err := openGVDB(filepath.Join(dir, "gschemas.compiled"), false)
		if err != nil {
			return nil, errSchema
		}
		if db == nil {
			continue
		}
		err = readSchemas(db, root, defaults)
		db.file.Close()
		if err != nil {
			return nil, errSchema
		}
		if len(defaults) == len(proxyKeys) {
			return defaults, nil
		}
	}
	return nil, errSchema
}

func readSchemas(db *gvdb, root string, values snapshot) error {
	var group string
	var schema *gvdb
	for _, spec := range proxyKeys {
		key := spec.name
		if _, done := values[key]; done {
			continue
		}
		id, name := root, key
		if child, member, ok := strings.Cut(key, "/"); ok {
			id, name = root+"."+child, member
		}
		if id != group {
			group = id
			var err error
			schema, err = db.child(id)
			if err != nil {
				return err
			}
			if schema != nil {
				p, err := schema.value(".path")
				if err != nil || string(p) != proxyRoot+strings.TrimSuffix(key, name)+"\x00\x00s" {
					return errSchema
				}
			}
		}
		if schema == nil {
			continue
		}
		raw, err := schema.value(name)
		if err != nil {
			return err
		}
		v, err := schemaDefault(raw, spec.kind)
		if err != nil {
			return err
		}
		values[key] = field{v, false}
	}
	return nil
}

func (s session) readDconf() (snapshot, error) {
	// Recent dconf versions transparently switch to a different service
	// database on NFS. Writer/user would not address that database.
	const nfsSuperMagic = 0x6969
	var fs unix.Statfs_t
	if unix.Statfs(s.config, &fs) != nil || fs.Type == nfsSuperMagic {
		return nil, errProfile
	}
	paths, err := dconfProfile()
	if err != nil {
		return nil, err
	}
	values, err := schemaDefaults(s.family)
	if err != nil {
		return nil, err
	}
	for _, path := range slices.Backward(paths) {
		if err := readDconfLayer(path, false, values); err != nil {
			return nil, err
		}
	}
	// An absent dconf directory will be created under the config directory
	// by the writer. Check the existing parent that would pass on its ACL.
	path := filepath.Join(s.config, "dconf/user")
	dir := filepath.Dir(path)
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		dir = s.config
	}
	if !ownedPath(dir, os.ModeDir, os.Getuid()) || unix.Access(dir, unix.W_OK|unix.X_OK) != nil {
		return nil, errDatabase
	}
	if hasACL(dir, "default") {
		return nil, errACL
	}
	if err := readDconfLayer(path, true, values); err != nil {
		return nil, err
	}
	return values, nil
}

func readDconfLayer(path string, user bool, values snapshot) error {
	db, err := openGVDB(path, user)
	if err != nil || db == nil {
		return err
	}
	defer db.file.Close()
	locks, err := db.child(".locks")
	if err != nil {
		return err
	}
	read := func(key, kind string) error {
		full := proxyRoot + key
		if p, err := locks.lookup(full, 'v'); err != nil || p != nil {
			return errPolicy
		}
		raw, err := db.value(full)
		if err != nil || raw == nil {
			return err
		}
		value, err := decodeVariant(raw, kind)
		if err != nil {
			return err
		}
		values[key] = field{value, user}
		return nil
	}
	for _, spec := range proxyKeys {
		if err := read(spec.name, spec.kind); err != nil {
			return err
		}
	}
	// DDE shares the database. Its authentication flags can survive
	// removal of its schemas. Never read usernames or passwords.
	for _, key := range []string{"https/use-authentication", "ftp/use-authentication", "socks/use-authentication"} {
		if err := read(key, "b"); err != nil {
			return err
		}
		if values[key].Value == "false" {
			delete(values, key)
		}
	}
	return nil
}
