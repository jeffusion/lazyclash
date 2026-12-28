package terminal

import (
	"image"
	"reflect"
	"strconv"
	"sync"

	tea "charm.land/bubbletea/v2"
)

// PictureKeys lets Bubble Tea match repeated panel decorations without
// recursively comparing their image values for every pair of placements.
// One instance belongs to one TUI, including copies of its model.
type PictureKeys struct {
	mu         sync.Mutex
	last, next map[image.Image]string
	serial     uint64
}

// Assign labels the new frame's placements. Sources must be immutable.
// Bubble Tea checks position, clip, fit and size separately. Reserve the
// lc-picture- prefix for these generated keys.
func (k *PictureKeys) Assign(images []tea.Image) {
	if k == nil {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(images) == 0 {
		k.last, k.next = nil, nil
		return
	}
	if k.next == nil {
		k.next = make(map[image.Image]string)
	}
	for i := range images {
		im := &images[i]
		// Match Bubble Tea's value equality, including images with
		// interface fields that could contain an unhashable value.
		if im.Key != "" || im.Image == nil || !reflect.ValueOf(im.Image).Comparable() {
			continue
		}
		key := k.next[im.Image]
		if key == "" {
			key = k.last[im.Image]
			if key == "" {
				k.serial++
				key = "lc-picture-" + strconv.FormatUint(k.serial, 10)
			}
			k.next[im.Image] = key
		}
		im.Key = key
	}
	// Keep only this frame's sources. Never recycle a key: the
	// renderer may still be painting an older frame.
	clear(k.last)
	k.last, k.next = k.next, k.last
}
