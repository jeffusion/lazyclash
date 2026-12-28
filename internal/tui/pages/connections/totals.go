package connections

import (
	"strings"

	"github.com/nelvko/lazyclash/internal/i18n"
	"github.com/nelvko/lazyclash/internal/mihomo/controller"
	"github.com/nelvko/lazyclash/internal/termtext"
	"github.com/nelvko/lazyclash/internal/tui/theme"
)

// Totals belong to the observed core, independent of the active/closed tab and
// its search. Pause keeps the same observation on screen.
func Totals(snapshot *controller.ConnectionSnapshot, locale i18n.Localizer, width int, compact bool) string {
	format := termtext.Bytes[int64]
	var download, upload string
	gap := "  "
	// Both values are ASCII. Reserve the largest rounded value, so
	// transitions such as 999.9 MiB to 1.0 GiB do not shift the header.
	field := len("1024.0 MiB")
	if compact {
		download, upload = "↓ ", "↑ "
		// Below 70 columns, actions move onto their own header row.
		if width < 55 || (width >= 70 && width < 95) {
			download, upload, gap = "↓", "↑", " "
			format = termtext.CompactBytes
			field = len("9.9M")
		}
	} else {
		download, upload = locale.T("connections.summary_download")+": ", locale.T("connections.summary_upload")+": "
	}
	down, up := "--", "--"
	if snapshot != nil {
		down, up = format(snapshot.DownloadTotal), format(snapshot.UploadTotal)
	}
	down = strings.Repeat(" ", max(0, field-len(down))) + down
	up = strings.Repeat(" ", max(0, field-len(up))) + up
	return strings.Join([]string{
		theme.Render(download, theme.Muted, theme.Background, false) + theme.Render(down, theme.Accent, theme.Background, false),
		theme.Render(upload, theme.Muted, theme.Background, false) + theme.Render(up, theme.Warning, theme.Background, false),
	}, theme.Render(gap, theme.Foreground, theme.Background, false))
}
