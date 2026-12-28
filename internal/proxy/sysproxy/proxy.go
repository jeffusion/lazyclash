// Package sysproxy manages the manual proxy in the caller's local graphical login.
package sysproxy

import (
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
type Status struct {
	Bypass, InheritedBypass, LiveBypass string `json:"-"`
	HiddenBypass, ReversedBypass        bool   `json:"-"`
	Desktop                             string `json:"desktop,omitempty"`
	Available                           bool   `json:"available"`
	Owned                               bool   `json:"owned"`
	Applied                             bool   `json:"applied"`
	Conflict                            bool   `json:"conflict"`
	Port                                int    `json:"port,omitempty"`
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
	for _, host := range e.Bypass {
		normalized, err := proxy.NormalizeBypass(proxy.SystemBypass, host)
		if err != nil || normalized != host || host == "" || strings.Contains(host, ",") {
			return false
		}
	}
	return true
}

type journal struct {
	Owner    string   `json:"owner"`
	Original snapshot `json:"original"`
	Target   endpoint `json:"target"`
	// Either complete transaction can be live after interruption.
	Previous *endpoint `json:"previous,omitempty"`
	// A KIO notification can fail independently of the configuration write.
	RefreshPending bool `json:"refresh_pending,omitempty"`
	Restoring      bool `json:"restoring,omitempty"`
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
	Before snapshot `json:"before"`
	After  snapshot `json:"after"`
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
	unlock, err := store.ReadLock(ctx, m.dir)
	if err != nil {
		return Status{}, err
	}
	record, raw, recordErr := m.load()
	if record != nil && record.Owner == owner && record.Previous != nil {
		// Observing the new port can complete an interrupted transaction.
		// Take the writer lock before reading desktop state and reload the
		// journal in case another operation finished while switching locks.
		unlock()
		unlock, err = store.Lock(ctx, m.dir)
		if err != nil {
			return Status{}, err
		}
		record, raw, recordErr = m.load()
	}
	defer unlock()
	live, err := m.access(ctx, nil)
	if errors.Is(err, errUnavailable) && (record == nil || record.Owner != owner) {
		return Status{Desktop: m.desktop, Detail: err.Error()}, nil
	}
	if err != nil {
		return Status{}, err
	}
	if recordErr != nil {
		return Status{Available: true, Desktop: m.desktop}, recordErr
	}
	status, _, err := m.observeLocked(record, raw, live, owner)
	return status, err
}

func (m manager) load() (*journal, []byte, error) {
	path := filepath.Join(m.dir, m.database+".json")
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
	if json.Unmarshal(raw, &j) != nil || j.Owner == "" || !j.Target.valid() ||
		j.Previous != nil && !j.Previous.valid() || j.Restoring && !j.RefreshPending ||
		j.RefreshPending && m.refresh == nil || !m.canTakeOver(j.Original) {
		return nil, nil, errors.New("invalid desktop proxy ownership record")
	}
	return &j, raw, nil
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
	base := live
	if j != nil && j.Owner == owner {
		base = j.Original
	}
	s.LiveBypass, s.HiddenBypass, s.ReversedBypass = readBypass(live)
	inherited, hidden, reversed := readBypass(base)
	if !reversed {
		s.InheritedBypass = inherited
	}
	s.HiddenBypass = s.HiddenBypass || hidden
	switch {
	case j == nil:
		s.Conflict = !m.canTakeOver(live)
	case j.Owner != owner:
		s.Conflict = true
	default:
		s.Owned = true
		for _, active := range []*endpoint{&j.Target, j.Previous} {
			if active == nil || !reflect.DeepEqual(live, m.target(j.Original, *active)) {
				continue
			}
			s.Bypass = strings.Join(active.Bypass, ",")
			s.Applied, s.Port, s.RefreshPending = true, active.Port, j.RefreshPending
			if j.Previous != nil {
				// After observing a complete transaction the other version
				// must be treated as an external edit, even at the same port.
				j.Target, j.Previous = *active, nil
				updated, err := saveJournal(filepath.Join(m.dir, m.database+".json"), j, raw)
				return s, updated, err
			}
			return s, raw, nil
		}
		s.Conflict = !sameOverrides(j.Original, live) || !m.canTakeOver(live)
		s.RefreshPending = j.Restoring && !s.Conflict
	}
	if s.Conflict {
		s.Detail = "desktop proxy settings are managed elsewhere or have changed"
	}
	return s, raw, nil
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
// instance. The ownership check and update are serialized with explicit Set.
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
	if owner == "" || port != 0 && !next.valid() {
		return errors.New("invalid desktop proxy owner, port or bypass list")
	}
	path := filepath.Join(m.dir, m.database+".json")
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
	if automatic && (record == nil || record.Owner != owner) {
		return nil
	}
	live, err := m.access(ctx, nil)
	if err != nil {
		return err
	}
	status, raw, err := m.observeLocked(record, raw, live, owner)
	if err != nil {
		return err
	}
	if automatic && record.Restoring {
		// Finish a previously requested release even if the core restarted.
		port = 0
	}
	if automatic && !status.Applied && !(record.Restoring && !status.Conflict) {
		return nil
	}
	if port == 0 {
		if !status.Owned {
			return nil
		}
		if status.Applied {
			if m.refresh != nil && !record.Restoring {
				record.Restoring, record.RefreshPending = true, true
				raw, err = saveJournal(path, record, raw)
				if err != nil {
					return err
				}
			}
			if err := m.replace(ctx, live, record.Original); err != nil {
				return err
			}
		}
		if record.RefreshPending && !status.Conflict && m.refresh != nil {
			if err := m.refresh(ctx); err != nil {
				return err
			}
		}
		// An external change relinquishes the entire group. Restoring even
		// individually unchanged fields could break the new configuration.
		return store.Remove(path, raw)
	}
	if status.Conflict {
		return errChanged
	}
	if !status.Applied {
		// An unapplied transaction may predate a change in inherited defaults.
		record = &journal{Owner: owner, Original: live}
	}
	if !status.Applied || record.Target.Port != port || !slices.Equal(record.Target.Bypass, bypass) || record.Restoring {
		record.Previous = nil
		if status.Applied {
			previous := record.Target
			record.Previous = &previous
		}
		record.Target = next
		record.RefreshPending, record.Restoring = m.refresh != nil, false
		raw, err = saveJournal(path, record, raw)
		if err != nil {
			return err
		}
		if err := m.replace(ctx, live, m.target(record.Original, next)); err != nil {
			return err
		}
	}
	if record.RefreshPending {
		if err := m.refresh(ctx); err != nil {
			return err
		}
	} else if record.Previous == nil {
		return nil
	}
	record.Previous, record.RefreshPending = nil, false
	_, err = saveJournal(path, record, raw)
	return err
}

func saveJournal(path string, record *journal, previous []byte) ([]byte, error) {
	raw, err := json.Marshal(record)
	if err != nil {
		return nil, err
	}
	return raw, store.Replace(path, raw, previous, 0600)
}

func (m manager) replace(ctx context.Context, before, after snapshot) error {
	// Compare all managed fields again in the writer, immediately before apply.
	if _, err := m.access(ctx, &change{before, after}); err != nil {
		return err
	}
	live, err := m.access(ctx, nil)
	if err != nil {
		return err
	}
	if !sameOverrides(after, live) {
		return errors.New("desktop did not confirm the requested proxy settings")
	}
	return nil
}
