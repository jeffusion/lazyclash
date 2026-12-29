// Package sysproxy manages the manual proxy in the caller's local graphical login.
package sysproxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/nelvko/lazyclash/internal/proxy"
	"github.com/nelvko/lazyclash/internal/store"
)

// Status describes desktop settings, independently of the core's availability.
// PlasmaInherits describes the off mode before takeover or after restoration.
type Status struct {
	Bypass, InheritedBypass, LiveBypass string `json:"-"`
	HiddenBypass, ReversedBypass        bool   `json:"-"`
	Desktop                             string `json:"desktop,omitempty"`
	Available                           bool   `json:"available"`
	Owned                               bool   `json:"owned"`
	Applied                             bool   `json:"applied"`
	Conflict                            bool   `json:"conflict"`
	Port                                int    `json:"port,omitempty"`
	Restoring                           bool   `json:"-"`
	PlasmaInherits                      bool   `json:"-"`
	RefreshPending                      bool   `json:"refresh_pending,omitempty"`
	Detail                              string `json:"detail,omitempty"`
}

type endpoint struct {
	Port   int      `json:"port"`
	Bypass []string `json:"bypass,omitempty"`
}

func (e endpoint) valid() bool {
	if e.Port < 1 || e.Port > 65535 {
		return false
	}
	if len(e.Bypass) == 0 {
		return true
	}
	list := strings.Join(e.Bypass, ",")
	// The application prepends loopback exemptions to the configured
	// list. Only the latter consumes the user's 16 KiB preference budget.
	custom := strings.TrimPrefix(list, proxy.Bypass+",")
	normalized, err := proxy.NormalizeBypass(proxy.SystemBypass, custom)
	return err == nil && custom != "" && custom == normalized && proxy.BypassCount(list) == len(e.Bypass)
}

// Keep desktop entries verbatim, including duplicates. Index only the
// bounded additions, then append missing ones in their configured order.
func mergeHosts[T comparable](base, additions []T) []T {
	remaining := make(map[T]bool, len(additions))
	for _, v := range additions {
		remaining[v] = true
	}
	for _, v := range base {
		delete(remaining, v)
	}
	hosts := make([]T, len(base), len(base)+len(remaining))
	copy(hosts, base)
	for _, v := range additions {
		if remaining[v] {
			hosts = append(hosts, v)
			delete(remaining, v)
		}
	}
	return hosts
}

type journal struct {
	Owner    string   `json:"owner"`
	Original snapshot `json:"original"`
	// A nil target means release. Only an interrupted update or release
	// can still own Previous. Once both are nil no endpoint can be reclaimed.
	Target         *endpoint `json:"target"`
	Previous       *endpoint `json:"previous,omitempty"`
	RefreshPending bool      `json:"refresh_pending,omitempty"`
}

var (
	errUnavailable = errors.New("desktop proxy settings are unavailable or read-only")
	errChanged     = errors.New("desktop proxy settings changed outside lazyclash")
)

type field struct {
	Value any  `json:"value"`
	User  bool `json:"user"`
}

type snapshot map[string]field

type change struct {
	Before, After snapshot
}

// A settings database may be shared by different desktop environments.
// Its name keys the ownership journal; desktop is only the display label.
type desktopSettings struct {
	database    string
	refresh     func(context.Context) error
	access      func(context.Context, *change) (snapshot, error)
	canTakeOver func(snapshot) bool
	target      func(snapshot, endpoint) snapshot
}

type manager struct {
	dir     string
	desktop string
	desktopSettings
}

func current(ctx context.Context) (manager, error) {
	s, err := detect(ctx)
	m := manager{desktop: desktopNames[s.family]}
	if err != nil {
		return m, err
	}
	m.dir = s.journalDir()
	if s.family == "kde" {
		m.desktopSettings = plasmaSettings(s)
	} else {
		m.desktopSettings = gsettingsBackend(s)
	}
	// Waiting for the ownership lock can span a desktop switch. Recheck
	// the account and login before publishing any desktop changes.
	access := m.access
	m.access = func(ctx context.Context, req *change) (snapshot, error) {
		if req != nil {
			now, err := detect(ctx)
			if err != nil {
				return nil, err
			}
			if now.writerMissing {
				return nil, errWriter
			}
			if now != s {
				return nil, errLogin
			}
		}
		return access(ctx, req)
	}
	return m, nil
}

// Inspect reports an unavailable backend with an actionable Detail. Errors
// are reserved for failed operations, including losing access while owned.
func Inspect(ctx context.Context, owner string) (Status, error) {
	m, err := current(ctx)
	if errors.Is(err, errUnavailable) {
		return Status{Desktop: m.desktop, Detail: err.Error()}, nil
	}
	if err != nil {
		return Status{}, err
	}
	return m.inspect(ctx, owner)
}

func (m manager) inspect(ctx context.Context, owner string) (Status, error) {
	// Observing an edit can retire ownership. Serialize that decision with
	// writers, but never create a directory or lock for an unowned desktop.
	var record *journal
	var raw []byte
	var recordErr error
	if _, err := os.Lstat(m.path()); !errors.Is(err, os.ErrNotExist) {
		unlock, err := store.Lock(ctx, m.dir)
		if err != nil {
			return Status{}, err
		}
		defer unlock()
		record, raw, recordErr = m.load()
	}
	live, err := m.access(ctx, nil)
	if errors.Is(err, errUnavailable) && (record == nil || record.Owner != owner) {
		return Status{Desktop: m.desktop, Detail: err.Error()}, nil
	}
	if err != nil {
		return Status{Desktop: m.desktop}, err
	}
	if recordErr != nil {
		return Status{Available: true, Desktop: m.desktop}, recordErr
	}
	s, _, err := m.observeLocked(record, raw, live, owner)
	if s.Conflict {
		s.Detail = "desktop proxy settings are managed elsewhere or have changed"
	}
	s.LiveBypass, s.HiddenBypass, s.ReversedBypass = readBypass(live)
	baseline := live
	inherited, reversed := s.LiveBypass, s.ReversedBypass
	if s.Owned {
		baseline = record.Original
		var hidden bool
		inherited, hidden, reversed = readBypass(baseline)
		s.HiddenBypass = s.HiddenBypass || hidden
	}
	s.PlasmaInherits = m.database == plasmaDatabase && !s.Conflict && !baseline["ProxyType"].User
	if !reversed {
		s.InheritedBypass = inherited
	}
	return s, err
}

func (m manager) path() string { return filepath.Join(m.dir, m.database+".json") }

func (m manager) load() (*journal, []byte, error) {
	path := m.path()
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil || info.Mode().Perm() != 0600 || !writableConfig(path, info) {
		return nil, nil, errors.New("unsafe desktop proxy ownership record. Check the file owner and 0600 permissions")
	}
	raw, err := store.ReadObserved(path, info, store.MaxReadSize)
	if err != nil {
		return nil, nil, err
	}
	var j journal
	// Only accept the exact private representation we write. A dropped
	// "user" flag, for example, would reset a key instead of restoring it.
	if json.Unmarshal(raw, &j) == nil && j.Owner != "" && (j.Target == nil || j.Target.valid()) &&
		(j.Previous == nil || j.Previous.valid()) && (!j.RefreshPending || m.refresh != nil) && m.canTakeOver(j.Original) {
		if encoded, err := json.Marshal(&j); err == nil && bytes.Equal(encoded, raw) {
			return &j, raw, nil
		}
	}
	return nil, nil, errors.New("invalid desktop proxy ownership record. Check the proxy in desktop settings before removing the damaged record")
}

// After resetting a key its inherited default may have changed since takeover.
func sameOverrides(a, b snapshot) bool {
	if len(a) != len(b) {
		return false
	}
	for key, old := range a {
		cur, ok := b[key]
		if !ok || cur.User != old.User || cur.User && !reflect.DeepEqual(cur.Value, old.Value) {
			return false
		}
	}
	return true
}

func (m manager) observeLocked(j *journal, raw []byte, live snapshot, owner string) (Status, []byte, error) {
	s := Status{Available: true, Desktop: m.desktop}
	if j == nil || j.Owner != owner {
		s.Conflict = j != nil || !m.canTakeOver(live)
		return s, raw, nil
	}

	s.Owned = true
	for _, active := range []*endpoint{j.Target, j.Previous} {
		if active == nil || !reflect.DeepEqual(live, m.target(j.Original, *active)) {
			continue
		}
		s.Bypass = strings.Join(active.Bypass, ",")
		s.Applied, s.Port, s.RefreshPending = true, active.Port, j.RefreshPending
		s.Restoring = j.Target == nil
		if j.Previous == nil || s.Restoring {
			return s, raw, nil
		}
		j.Target, j.Previous = active, nil
		raw, err := saveJournal(m.path(), j, raw)
		return s, raw, err
	}

	original := sameOverrides(j.Original, live)
	s.Conflict = !original || !m.canTakeOver(live)
	if original && j.Target == nil && j.Previous != nil && !j.RefreshPending {
		// The release committed before interruption. No notification left.
		s.Owned = false
		return s, nil, store.Remove(m.path(), raw)
	}
	s.RefreshPending = original && j.Target == nil && j.RefreshPending
	s.Restoring = s.RefreshPending
	if j.Target == nil && j.Previous == nil && j.RefreshPending == s.RefreshPending {
		return s, raw, nil
	}
	// Retire both candidates permanently. A later external edit might
	// recreate the same values, but cannot re-authorize automatic writes.
	j.Target, j.Previous, j.RefreshPending = nil, nil, s.RefreshPending
	raw, err := saveJournal(m.path(), j, raw)
	return s, raw, err
}

// Reversed KDE exceptions name destinations to proxy. They are shown as such
// in readback and excluded from the inherited bypass preview.
func readBypass(s snapshot) (string, bool, bool) {
	if host, ok := s["NoProxyFor"].Value.(string); ok {
		flag, _ := s["ReversedException"].Value.(string)
		reversed := slices.Contains([]string{"true", "yes", "on", "1"}, strings.ToLower(flag))
		display, hidden := proxy.DisplayBypass(host)
		return display, hidden, reversed
	}
	var entries []string
	items, _ := s["ignore-hosts"].Value.([]any)
	for _, item := range items {
		if host, ok := item.(string); ok {
			entries = append(entries, host)
		}
	}
	display, hidden := proxy.DisplayBypass(entries...)
	return display, hidden, false
}

// Set explicitly enables the proxy or releases ownership (port zero).
func Set(ctx context.Context, owner string, port int, bypass []string) error {
	m, err := current(ctx)
	if err != nil {
		return err
	}
	return m.update(ctx, owner, port, bypass, false)
}

// Reconcile updates only an unchanged, currently applied proxy owned by this
// instance. A port of -1 means the listener is unconfirmed. In that case
// only finish an already requested release, rechecked under the same lock.
func Reconcile(ctx context.Context, owner string, port int, bypass []string) error {
	m, err := current(ctx)
	if errors.Is(err, errUnavailable) {
		return nil
	}
	if err != nil {
		return err
	}
	return m.update(ctx, owner, port, bypass, true)
}

func (m manager) update(ctx context.Context, owner string, port int, bypass []string, automatic bool) error {
	next := endpoint{port, bypass}
	if owner == "" || port != 0 && !(automatic && port == -1) && !next.valid() {
		return errors.New("invalid desktop proxy owner, port or bypass list")
	}
	path := m.path()
	if automatic || port == 0 {
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
		}
	}
	unlock, err := store.Lock(ctx, m.dir)
	if err != nil {
		return err
	}
	defer unlock()
	record, raw, err := m.load()
	if err != nil {
		return err
	}
	if automatic || port == 0 {
		if record == nil || record.Owner != owner {
			return nil
		}
		if record.Target == nil && record.Previous == nil && !record.RefreshPending {
			// A detached record has no permission to touch the desktop.
			if automatic {
				return nil
			}
			return store.Remove(path, raw)
		}
	}
	live, err := m.access(ctx, nil)
	if err != nil {
		return err
	}
	status, raw, err := m.observeLocked(record, raw, live, owner)
	if err != nil {
		return err
	}
	if automatic && status.Restoring {
		// Finish the release even if the core has restarted.
		port = 0
	}
	if automatic && (port < 0 || !status.Applied && !status.RefreshPending) {
		return nil
	}
	if port == 0 && !status.Owned {
		return nil
	}
	if port != 0 && status.Conflict {
		return errChanged
	}

	var after snapshot
	if port == 0 {
		if status.Applied {
			after = record.Original
		}
	} else if !status.Applied || status.Restoring || record.Target.Port != port || !slices.Equal(record.Target.Bypass, bypass) {
		if !status.Applied {
			record = &journal{Owner: owner, Original: live}
		}
		after = m.target(record.Original, next)
	}
	if after != nil {
		if record.Target != nil {
			record.Previous = record.Target
		}
		record.Target = nil
		if port != 0 {
			record.Target = &next
		}
		record.RefreshPending = m.refresh != nil
		raw, err = m.apply(ctx, record, raw, change{live, after})
		if err != nil {
			return err
		}
	}
	// Readback has confirmed the new values. Regardless of notification
	// success, the previous endpoint is no longer ours.
	if record.RefreshPending {
		err = m.refresh(ctx)
	}
	if port == 0 && err == nil {
		return store.Remove(path, raw)
	}
	if record.Previous != nil || record.RefreshPending && err == nil {
		record.Previous, record.RefreshPending = nil, err != nil
		_, saveErr := saveJournal(path, record, raw)
		return errors.Join(err, saveErr)
	}
	return err
}

func saveJournal(path string, record *journal, previous []byte) ([]byte, error) {
	raw, err := json.Marshal(record)
	if err != nil {
		return nil, err
	}
	return raw, store.ReplaceWithLimit(path, raw, previous, 0600, store.MaxReadSize)
}

func (m manager) apply(ctx context.Context, j *journal, old []byte, c change) ([]byte, error) {
	path := m.path()
	raw, err := saveJournal(path, j, old)
	if err != nil {
		return nil, err
	}
	if observed, err := m.access(ctx, &c); err != nil {
		// Only these errors guarantee that publication was rejected. Don't
		// claim a matching endpoint written by the editor that won the race.
		// On timeout or ambiguous I/O failure, keep both recovery candidates.
		if errors.Is(err, errChanged) || errors.Is(err, errUnavailable) {
			if old == nil {
				return nil, errors.Join(err, store.Remove(path, raw))
			}
			// Both backends return the conflicting snapshot on a failed
			// comparison of managed fields. A busy file or changed metadata
			// alone does not show that the old endpoint was edited.
			if observed != nil && errors.Is(err, errChanged) {
				_, saveErr := saveJournal(path, &journal{Owner: j.Owner, Original: j.Original}, raw)
				return nil, errors.Join(err, saveErr)
			}
			return nil, errors.Join(err, store.Replace(path, old, raw, 0600))
		}
		return nil, err
	}
	live, err := m.access(ctx, nil)
	if err != nil {
		return nil, err
	}
	if !sameOverrides(c.After, live) {
		// Even a failed confirmation is an observation. Only retain the
		// previous endpoint if the complete previous change is still live.
		_, _, observeErr := m.observeLocked(j, raw, live, j.Owner)
		return nil, errors.Join(errors.New("desktop did not confirm the requested proxy settings"), observeErr)
	}
	return raw, nil
}
