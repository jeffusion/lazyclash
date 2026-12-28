package tui

import (
	"image"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestPictureKeysOnDashboard(t *testing.T) {
	m := trafficImageModel(t)
	cell := tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20}
	m, _ = update(m, tea.EnvMsg{"TERM=xterm-kitty"}, cell)
	seen := map[string]image.Image{}
	check := func(repeat bool) {
		t.Helper()
		view := m.View()
		count := 0
		for _, placement := range view.Images {
			if placement.Key == "" {
				continue
			}
			src, exists := seen[placement.Key]
			if exists && src != placement.Image {
				t.Fatal("reused a dashboard key for different pixels")
			}
			if repeat && !exists {
				t.Fatal("new key for an unchanged dashboard surface")
			}
			seen[placement.Key] = placement.Image
			count++
		}
		if count == 0 || count != len(m.surfaces) {
			t.Fatalf("keyed %d placements for %d dashboard surfaces", count, len(m.surfaces))
		}
	}
	check(false)
	m.layout()
	check(true)
	cell.CellWidth, cell.CellHeight = 13, 27
	m, _ = update(m, cell)
	check(false)
	m, _ = update(m, tea.ImageSupportMsg{})
	if len(m.View().Images) > 0 {
		t.Fatal("old dashboard images survived graphics fallback")
	}
}
