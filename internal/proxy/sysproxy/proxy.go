// Package sysproxy controls the proxy of the caller's local graphical login.
package sysproxy

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"

	"github.com/nelvko/lazyclash/internal/proxy"
	"github.com/nelvko/lazyclash/internal/store"
)

// Status reports the desktop independently of the running core. Port is
// nonzero only for a single local destination. Managed is never a UI state.
type Status struct {
	Desktop, Mode, Address, Reason string
	Port                           int
	Managed                        bool
	InheritedBypass, LiveBypass    string
	HiddenBypass, ReversedBypass   bool
}

type endpoint struct {
	Port   int
	Bypass string `json:",omitempty"`
}

func (e endpoint) valid() bool {
	if e.Port < 1 || e.Port > 65535 {
		return false
	}
	normalized, err := proxy.NormalizeBypass(proxy.SystemBypass, e.Bypass)
	return err == nil && normalized == e.Bypass
}

type assignment struct {
	Owner string
	endpoint
}

// Off always means off. The backup contains only the other settings to
// restore, with the mode already set to explicit off. Previous exists only
// between preparing a replacement/disable and confirming its publication.
type receipt struct {
	Off      snapshot
	Active   *assignment
	Previous *assignment `json:",omitempty"`
}

var (
	errArguments                = errors.New("invalid system proxy arguments")
	errChanged                  = errors.New("desktop proxy settings changed outside lazyclash")
	errUnconfirmed              = errors.New("desktop did not confirm the requested proxy settings")
	errUnsafeRecord             = errors.New("cannot verify the private system proxy file. Check its owner and 0600 permissions")
	errBackup       unavailable = "cannot safely save these proxy settings. Check the proxy addresses and exceptions for credentials or unsupported values"
	errMode         unavailable = "unrecognized desktop proxy mode. Check the system proxy in desktop settings"
)

type manager struct {
	dir, desktop, database string
	access                 func(context.Context, *change) (snapshot, error)
	notify                 func(context.Context) error
}

func current(ctx context.Context) (manager, error) {
	s, err := detect(ctx)
	m := manager{dir: s.journalDir(), desktop: desktopNames[s.family], database: "gnome"}
	if err != nil {
		return m, err
	}
	access := s.dconf
	if s.family == "kde" {
		m.database, access, m.notify = "kioslaverc", s.plasma, s.notifyKIO
	}
	m.access = func(ctx context.Context, req *change) (snapshot, error) {
		if req != nil {
			// Waiting for the cross-instance lock can span a login change.
			now, err := detect(ctx)
			if err != nil {
				return nil, err
			}
			if now != s {
				return nil, errLogin
			}
		}
		return access(ctx, req)
	}
	return m, nil
}

// Inspect reads the desktop without changing it. A confirmed external edit
// permanently invalidates automatic updates, whichever instance noticed it.
func Inspect(ctx context.Context, owner string) (Status, error) {
	return observe(ctx, owner, nil)
}

// Set explicitly replaces the desktop proxy, or turns it off for port zero.
// Bypass is the normalized custom list. Local exceptions are always added.
func Set(ctx context.Context, owner string, port int, bypass string) error {
	m, err := current(ctx)
	if err != nil {
		return err
	}
	_, err = m.run(ctx, owner, &endpoint{port, bypass}, false)
	return err
}

// Reconcile observes the desktop and synchronizes only this instance's
// unchanged settings. A negative port means the listener is unconfirmed.
// An interrupted disable can still finish in that case.
func Reconcile(ctx context.Context, owner string, port int, bypass string) (Status, error) {
	return observe(ctx, owner, &endpoint{port, bypass})
}

func observe(ctx context.Context, owner string, next *endpoint) (Status, error) {
	m, err := current(ctx)
	if _, ok := errors.AsType[unavailable](err); ok {
		return Status{Desktop: m.desktop, Reason: err.Error()}, nil
	}
	if err != nil {
		return Status{}, err
	}
	return m.run(ctx, owner, next, true)
}

// A distinct filename ensures that older formats can never grant permission.
func (m manager) path() string { return filepath.Join(m.dir, m.database+".active") }

func (m manager) load() (*receipt, []byte, error) {
	path := m.path()
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil || info.Mode().Perm() != 0600 || !writableConfig(path, info) || hasACL(path, "access") {
		return nil, nil, errUnsafeRecord
	}
	raw, err := store.ReadObserved(path, info, store.MaxReadSize)
	if err != nil {
		return nil, nil, errUnsafeRecord
	}
	var r receipt
	valid := func(a *assignment) bool { return a == nil || a.Owner != "" && a.valid() }
	if json.Unmarshal(raw, &r) == nil && r.Off.safeBaseline() && valid(r.Active) && valid(r.Previous) {
		// Check the exact private representation. A missing "user" flag
		// would reset a key instead of restoring its original value.
		if encoded, err := json.Marshal(r); err == nil && bytes.Equal(encoded, raw) {
			return &r, raw, nil
		}
	}
	// Damaged data never authorizes a write or blocks an explicit off.
	return nil, raw, nil
}

func (m manager) save(r *receipt, old []byte) ([]byte, error) {
	if r == nil {
		if old == nil {
			return nil, nil
		}
		return nil, store.Remove(m.path(), old)
	}
	// Even with mode 0600 the temporary file would inherit an access
	// ACL, making it ineligible for recovery on the next invocation.
	if hasACL(m.dir, "default") {
		return nil, errACL
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	return raw, store.ReplaceWithLimit(m.path(), raw, old, 0600, store.MaxReadSize)
}

// Resolve an interrupted publication against all the fields, including
// user overrides. Never carry a losing candidate into another call.
func (m manager) resolve(r *receipt, raw []byte, live snapshot) (*receipt, []byte, error) {
	if raw == nil {
		return nil, nil, nil
	}
	if r != nil {
		switch {
		case r.Active != nil && maps.Equal(live, r.Off.target(r.Active.endpoint)):
			if r.Previous == nil {
				return r, raw, nil
			}
			r.Previous = nil
		case r.Previous != nil && maps.Equal(live, r.Off.target(r.Previous.endpoint)):
			if r.Active == nil {
				return r, raw, nil // A requested disable is still pending.
			}
			r.Active, r.Previous = r.Previous, nil
		default:
			r = nil
		}
	}
	raw, err := m.save(r, raw)
	return r, raw, err
}

func (m manager) status(live snapshot, r *receipt, owner string) Status {
	s := Status{Desktop: m.desktop, Mode: live.mode(), ReversedBypass: reversed(live)}
	if s.Mode == "manual" {
		s.Address, s.Port = live.address()
	}
	s.LiveBypass, s.HiddenBypass = live.bypass()
	if r != nil {
		s.Managed = r.Active != nil && r.Active.Owner == owner
		if !reversed(r.Off) {
			var hidden bool
			s.InheritedBypass, hidden = r.Off.bypass()
			s.HiddenBypass = s.HiddenBypass || hidden
		}
	} else if !s.ReversedBypass {
		s.InheritedBypass = s.LiveBypass
	}
	return s
}

// Unreadable values and policy changes can hide an external edit. A
// temporarily unreachable bus or a busy lock says nothing about the values.
func invalidatesRecord(err error) bool {
	switch err {
	case errChanged, errKFormat, errKiosk, errDatabase, errPolicy, errDDE:
		return true
	}
	return false
}

func (m manager) run(ctx context.Context, owner string, next *endpoint, automatic bool) (Status, error) {
	unknown := Status{Desktop: m.desktop}
	if owner == "" || !automatic && (next == nil || next.Port < 0) {
		return unknown, errArguments
	}
	// Pure observations on an untouched desktop create no files.
	var r *receipt
	var raw []byte
	var recordErr error
	if _, err := os.Lstat(m.path()); !automatic || !errors.Is(err, os.ErrNotExist) {
		unlock, err := store.Lock(ctx, m.dir)
		if err != nil {
			return unknown, err
		}
		defer unlock()
		r, raw, recordErr = m.load()
	}
	live, err := m.access(ctx, nil)
	if err != nil {
		if raw != nil && invalidatesRecord(err) {
			_, revokeErr := m.save(nil, raw)
			return unknown, errors.Join(err, revokeErr)
		}
		if _, ok := errors.AsType[unavailable](err); ok && automatic && r == nil {
			unknown.Reason = err.Error()
			return unknown, nil
		}
		return unknown, err
	}
	r, raw, err = m.resolve(r, raw, live)
	if err != nil {
		return m.status(live, nil, owner), err
	}
	if live.mode() == "" {
		return unknown, errMode
	}
	// A private file we cannot trust never supplies values. Turning an
	// external proxy off touches only the mode and needs no such file.
	if recordErr != nil && (automatic || next.Port != 0) {
		return m.status(live, nil, owner), recordErr
	}
	if next == nil {
		return m.status(live, r, owner), nil
	}
	if automatic {
		if r == nil || cmp.Or(r.Active, r.Previous).Owner != owner {
			return m.status(live, r, owner), nil
		}
		if r.Active == nil {
			next = &endpoint{} // Finish a disable interrupted before publication.
		} else if next.Port < 0 {
			return m.status(live, r, owner), nil
		}
	}
	return m.apply(ctx, owner, *next, live, r, raw)
}

// Both kinds of request reach here only after checking the live desktop.
// Only an actual write can give an instance permission for future changes.
func (m manager) apply(ctx context.Context, owner string, next endpoint, live snapshot, r *receipt, raw []byte) (Status, error) {
	if next.Port == 0 && live.mode() == "none" {
		return m.status(live, nil, owner), nil
	}
	var off snapshot
	var active *assignment
	if r != nil {
		off, active = r.Off, cmp.Or(r.Active, r.Previous)
		if active.endpoint == next {
			// Only the original instance can cancel its pending disable.
			if r.Active == nil && active.Owner == owner {
				r.Active, r.Previous = active, nil
				_, err := m.save(r, raw)
				return m.status(live, r, owner), err
			}
			return m.status(live, r, owner), nil
		}
	} else {
		off = live.disabled()
	}
	if next.Port == 0 && active == nil {
		return m.publish(ctx, owner, change{live, off}, nil, nil)
	}
	staged := &receipt{Off: off, Previous: active}
	after := off
	if next.Port > 0 {
		if !next.valid() {
			return m.status(live, r, owner), errArguments
		}
		if r == nil && !off.safeBaseline() {
			return m.status(live, nil, owner), errBackup
		}
		after = off.target(next)
		if maps.Equal(live, after) {
			return m.status(live, r, owner), nil
		}
		staged.Active = &assignment{owner, next}
	}
	return m.publish(ctx, owner, change{live, after}, staged, raw)
}

func (m manager) publish(ctx context.Context, owner string, c change, staged *receipt, old []byte) (Status, error) {
	raw, err := m.save(staged, old)
	if err != nil {
		return m.status(c.Before, nil, owner), err
	}
	observed, writeErr := m.access(ctx, &c)
	if writeErr != nil && !errors.Is(writeErr, errKCommit) && !errors.Is(writeErr, errDconfCommit) {
		// The backend rejected publication. Keep the old receipt only
		// when there was no evidence of a competing editor.
		if invalidatesRecord(writeErr) || old == nil {
			_, err = m.save(nil, raw)
		} else {
			err = store.Replace(m.path(), old, raw, 0600)
		}
		return m.status(observed, nil, owner), errors.Join(writeErr, err)
	}
	live, readErr := m.access(ctx, nil)
	if readErr != nil {
		// Otherwise settle an interrupted atomic write on the next read.
		if invalidatesRecord(readErr) {
			_, err = m.save(nil, raw)
		}
		return Status{Desktop: m.desktop}, errors.Join(writeErr, readErr, err)
	}
	if !sameOverrides(c.After, live) {
		// A successful write followed by *any* different value, even
		// the previous endpoint, is an observed external change.
		_, err = m.save(nil, raw)
		return m.status(live, nil, owner), errors.Join(writeErr, errUnconfirmed, err)
	}
	if staged != nil && staged.Previous != nil {
		if staged.Active == nil {
			staged = nil
		} else {
			staged.Previous = nil
		}
		_, err = m.save(staged, raw)
	}
	if m.notify != nil {
		err = errors.Join(err, m.notify(ctx))
	}
	return m.status(live, staged, owner), errors.Join(writeErr, err)
}
