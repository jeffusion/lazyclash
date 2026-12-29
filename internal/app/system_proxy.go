package app

import (
	"context"
	"errors"
	"strings"

	"github.com/nelvko/lazyclash/internal/diag"
	"github.com/nelvko/lazyclash/internal/prefs"
	"github.com/nelvko/lazyclash/internal/proxy"
	"github.com/nelvko/lazyclash/internal/proxy/sysproxy"
)

// SystemProxyStatus describes the calling desktop and the observed local listener.
// CanDisable also allows relinquishing ownership after an external edit.
type SystemProxyStatus struct {
	Bypass         BypassPreview `json:"-"`
	Desktop        string
	State          string
	Detail         string
	Port           int
	CanEnable      bool
	CanDisable     bool
	PlasmaInherits bool
}

// InitializePlasmaProxy records an explicit off mode without enabling a proxy.
// This persistent account setting does not require a running core.
func (a *App) InitializePlasmaProxy(ctx context.Context) error {
	return sysproxy.InitializePlasma(ctx)
}

func (a *App) SetSystemProxy(ctx context.Context, enabled bool) error {
	owner := a.proxyNamespace()
	if !enabled {
		// Restoring the desktop must also work after a remote uninstall or a
		// broken installation. The desktop backend serializes ownership changes.
		return sysproxy.Set(ctx, owner, 0, nil)
	}
	return a.locked(ctx, func() error {
		port, err := a.runningLoopbackPortLocked(ctx, true)
		if err != nil {
			return err
		}
		if err := checkAnonymousListener(ctx, port); err != nil {
			return err
		}
		p, _, err := prefs.Read(a.SettingsDir)
		if err != nil {
			return err
		}
		return sysproxy.Set(ctx, owner, port, configuredSystemBypass(p.BypassRules.For(proxy.SystemBypass)))
	})
}

// port is zero for a confirmed stop/disabled loopback listener. A negative value
// means the service is changing or the control API could not confirm its state.
func (a *App) observeSystemProxy(ctx context.Context, port int, custom string) (Capability, SystemProxyStatus) {
	owner := a.proxyNamespace()
	actual, err := sysproxy.Inspect(ctx, owner)
	if !actual.Available {
		return unavailableDesktop(actual, err)
	}
	bypass := configuredSystemBypass(custom)
	var listenerErr error
	if port > 0 {
		listenerErr = checkAnonymousListener(ctx, port)
		if listenerErr != nil {
			port = -1
		}
	}
	changed := actual.Applied && (port != actual.Port || actual.Bypass != strings.Join(bypass, ","))
	if err == nil && actual.Owned && !actual.Conflict && (actual.Restoring || port >= 0 && (actual.RefreshPending || changed)) {
		writeErr := sysproxy.Reconcile(ctx, owner, port, bypass)
		actual, err = sysproxy.Inspect(ctx, owner)
		err = errors.Join(writeErr, err)
		if !actual.Available {
			return unavailableDesktop(actual, err)
		}
	}
	status := systemProxyStatus(actual, port, err)
	status.Bypass = BypassPreview{Custom: custom, Inherited: actual.InheritedBypass, Current: actual.LiveBypass, Hidden: actual.HiddenBypass, Reversed: actual.ReversedBypass}
	if status.Detail == "" && listenerErr != nil {
		status.Detail = listenerErr.Error()
	}
	return Capability{Supported: true}, status
}

func unavailableDesktop(actual sysproxy.Status, err error) (Capability, SystemProxyStatus) {
	reason := actual.Detail
	if err != nil {
		reason = err.Error()
	}
	return Capability{Reason: reason}, SystemProxyStatus{Desktop: actual.Desktop, Detail: reason}
}

func systemProxyStatus(actual sysproxy.Status, port int, err error) SystemProxyStatus {
	status := SystemProxyStatus{
		Desktop: actual.Desktop, Port: actual.Port, Detail: actual.Detail,
		CanDisable: actual.Owned, PlasmaInherits: actual.PlasmaInherits,
	}
	switch {
	case err != nil:
		status.State, status.Detail = "error", err.Error()
	case actual.Conflict:
		status.State = "conflict"
	case actual.RefreshPending:
		status.State, status.Detail = "error", "running KDE applications still need a proxy reload notification"
	case actual.Applied && actual.Owned && port > 0 && actual.Port == port:
		status.State = "on"
	case actual.Owned && actual.Applied:
		status.State = "unavailable"
	case actual.Owned:
		status.State = "unapplied"
	default:
		status.State, status.CanEnable = "off", port > 0
	}
	return status
}

// Core and desktop transactions have independent commit points. A desktop
// failure is reported after a successful core change and never rolls it back.
func (a *App) reconcileManagedDesktop(ctx context.Context, port int) error {
	var bypass []string
	if port > 0 {
		p, _, err := prefs.Read(a.SettingsDir)
		if err != nil {
			return err
		}
		bypass = configuredSystemBypass(p.BypassRules.For(proxy.SystemBypass))
	}
	err := sysproxy.Reconcile(ctx, a.proxyNamespace(), port, bypass)
	if err != nil {
		return diag.New("diagnostic.systemProxy.sync", "core change completed; could not synchronize the desktop proxy: %w", err)
	}
	return nil
}

func (a *App) syncRunningDesktopLocked(ctx context.Context) error {
	state, err := sysproxy.Inspect(ctx, a.proxyNamespace())
	if err != nil {
		return diag.New("diagnostic.systemProxy.sync", "core change completed; could not synchronize the desktop proxy: %w", err)
	}
	if !state.Owned || (!state.Applied && !state.RefreshPending) || state.Conflict {
		return nil
	}
	if state.Restoring {
		return a.reconcileManagedDesktop(ctx, -1)
	}
	port, err := a.runningLoopbackPortLocked(ctx, true)
	if err == nil {
		err = checkAnonymousListener(ctx, port)
	}
	if err != nil {
		return diag.New("diagnostic.systemProxy.listener", "core change completed; the desktop proxy listener could not be confirmed: %w", err)
	}
	if state.Port == port && state.Applied && !state.RefreshPending {
		return nil
	}
	return a.reconcileManagedDesktop(ctx, port)
}
