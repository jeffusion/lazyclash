package app

import (
	"context"

	"github.com/nelvko/lazyclash/internal/diag"
	"github.com/nelvko/lazyclash/internal/prefs"
	"github.com/nelvko/lazyclash/internal/proxy"
	"github.com/nelvko/lazyclash/internal/proxy/sysproxy"
)

// State answers whether the desktop points to this instance. Mode and
// Address describe the desktop itself, including other proxies.
type SystemProxyStatus struct {
	Bypass     BypassPreview `json:"-"`
	Desktop    string
	State      string
	Detail     string
	Port       int
	CanEnable  bool
	CanDisable bool
	// The endpoint and exception lists are local UI details. Keep the
	// public status JSON independent of other applications' addresses.
	Mode    string `json:"-"`
	Address string `json:"-"`
}

func (a *App) SetSystemProxy(ctx context.Context, enabled bool) error {
	if !enabled {
		// The desktop lock is sufficient. Even a broken or missing core
		// must not prevent the user from turning the system proxy off.
		return sysproxy.Set(ctx, a.proxyNamespace(), 0, "")
	}
	return a.locked(ctx, func() error {
		port, err := a.systemListener(ctx)
		if err != nil {
			return err
		}
		p, _, err := prefs.Read(a.SettingsDir)
		if err != nil {
			return err
		}
		return sysproxy.Set(ctx, a.proxyNamespace(), port, p.BypassRules.For(proxy.SystemBypass))
	})
}

func (a *App) systemListener(ctx context.Context) (int, error) {
	port, err := a.runningLoopbackPortLocked(ctx, true)
	if err == nil {
		err = checkAnonymousListener(ctx, port)
	}
	return port, err
}

func systemProxyStatus(s sysproxy.Status, mixed, usable int, custom string, err error) (Capability, SystemProxyStatus) {
	p := SystemProxyStatus{Desktop: s.Desktop, Mode: s.Mode, Address: s.Address, Port: s.Port, Detail: s.Reason}
	p.Bypass = BypassPreview{Custom: custom, Inherited: s.InheritedBypass, Current: s.LiveBypass, Hidden: s.HiddenBypass, Reversed: s.ReversedBypass}
	if err != nil {
		p.Detail = err.Error()
	}
	if s.Mode == "" {
		return Capability{Reason: p.Detail}, p
	}
	p.State = "off"
	p.CanDisable = s.Mode != "none"
	if s.Port > 0 && s.Port == mixed {
		p.State = "on"
	} else {
		p.CanEnable = usable > 0
	}
	return Capability{Supported: true}, p
}

// Core and desktop changes commit independently. A desktop error never
// rolls back a completed core operation.
func (a *App) reconcileManagedDesktop(ctx context.Context, port int) error {
	var bypass string
	if port > 0 {
		p, _, err := prefs.Read(a.SettingsDir)
		if err != nil {
			return err
		}
		bypass = p.BypassRules.For(proxy.SystemBypass)
	}
	if _, err := sysproxy.Reconcile(ctx, a.proxyNamespace(), port, bypass); err != nil {
		return diag.New("diagnostic.systemProxy.sync", "core change completed; could not synchronize the desktop proxy: %w", err)
	}
	return nil
}

func (a *App) syncRunningDesktopLocked(ctx context.Context) error {
	// Avoid a second controller query on desktops without a managed proxy.
	state, err := sysproxy.Reconcile(ctx, a.proxyNamespace(), -1, "")
	if err != nil {
		return diag.New("diagnostic.systemProxy.sync", "core change completed; could not synchronize the desktop proxy: %w", err)
	}
	if !state.Managed {
		return nil
	}
	port, err := a.systemListener(ctx)
	if err != nil {
		return diag.New("diagnostic.systemProxy.listener", "core change completed; the desktop proxy listener could not be confirmed: %w", err)
	}
	if state.Port == port {
		return nil
	}
	return a.reconcileManagedDesktop(ctx, port)
}
