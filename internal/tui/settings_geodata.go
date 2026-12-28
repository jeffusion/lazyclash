package tui

import (
	"context"
	"errors"

	tea "charm.land/bubbletea/v2"

	"github.com/nelvko/lazyclash/internal/diag"
	"github.com/nelvko/lazyclash/internal/download"
	"github.com/nelvko/lazyclash/internal/tui/pages/settings"
)

func (m *Model) manageGeo() tea.Cmd {
	if m.busy {
		if m.notification.operation.Key == settings.GeoID && m.cancel != nil {
			m.cancel()
		}
		return nil
	}
	if m.quitting || !m.snapshotReady || !m.snapshot.Installed {
		return nil
	}
	backend, locale, network := m.backend, m.locale, m.downloads.Saved
	running := m.snapshot.Service.Active
	label := locale.T(settings.GeoAction(running, false))
	var report func(download.Progress)
	if m.geo != nil {
		m.geo.running, m.geo.result, m.geo.failed = running, "", false
		report = m.geo.start()
	}
	// An active update writes only Mihomo's databases, which are not
	// part of Snapshot. The manager reads its own inventory on completion.
	live := m.hasWatchedSnapshot()
	return m.beginAction(label, func(ctx context.Context) resultMsg {
		if !running {
			result, err := backend.PrepareDefaultGeo(ctx, network, report)
			return resultMsg{success: result.Summary(locale), err: err}
		}
		if err := backend.UpdateActiveGeo(ctx); err != nil {
			var issue *diag.Error
			if errors.As(err, &issue) && issue.Code == "diagnostic.geo.updateWaitStopped" {
				// Stopping the wait leaves the update running in Mihomo.
				return resultMsg{success: locale.T("geo.result.stoppedWaiting"), err: err, keepSnapshot: live}
			}
			return resultMsg{err: err}
		}
		return resultMsg{success: locale.T("geo.result.checked"), keepSnapshot: live}
	}, notificationOperation{Key: settings.GeoID, Context: label})
}
