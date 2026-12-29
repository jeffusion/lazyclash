package terminal

import (
	"image"
	"image/color"
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"
)

type grayPicture uint8

func (grayPicture) Bounds() image.Rectangle   { return image.Rect(0, 0, 4, 1) }
func (grayPicture) ColorModel() color.Model   { return color.GrayModel }
func (c grayPicture) At(x, y int) color.Color { return color.Gray{Y: uint8(c)} }

func TestPictureKeysFollowPixels(t *testing.T) {
	// Value images may be recreated on each frame. Clipping and the screen
	// position belong to the individual placement.
	var keys PictureKeys
	clip := image.Rect(0, 0, 3, 1)
	a := tea.Image{Image: grayPicture(1), Width: 4, Height: 1, Clip: &clip}
	b := tea.Image{Image: grayPicture(1), X: 7, Width: 8, Height: 1, Fit: tea.FitStretch}
	c := tea.Image{Image: grayPicture(2)}
	images := []tea.Image{a, b, c}
	keys.Assign(images)
	first, other := images[0].Key, images[2].Key
	if first == "" || first != images[1].Key || other == "" || first == other {
		t.Fatal("only identical sources should share a key")
	}
	for i, want := range []tea.Image{a, b, c} {
		got := images[i]
		got.Key = ""
		if got != want {
			t.Fatalf("changed placement %d", i)
		}
	}
	next := []tea.Image{b}
	keys.Assign(next)
	if next[0].Key != first || len(keys.last) != 1 || len(keys.next) != 0 {
		t.Fatal("keep only sources in the new frame")
	}
	last := []tea.Image{c, a}
	keys.Assign(last)
	if last[0].Key == "" || last[0].Key == other || last[0].Key == first || last[1].Key != first {
		t.Fatal("a returning source should receive a fresh key")
	}
	keys.Assign(nil)
	if len(keys.last)+len(keys.next) > 0 {
		t.Fatal("text-only frames retained images")
	}
	resume := []tea.Image{a}
	keys.Assign(resume)
	if resume[0].Key == "" || resume[0].Key == first {
		t.Fatal("graphics resumed with an old key")
	}
}

func TestPictureKeysRespectExternalKeysAndUncomparableImages(t *testing.T) {
	// Checking the type alone would miss the slice stored in the interface.
	type dynamic struct{ image.Image }
	src := image.NewUniform(color.Black)
	unhashable := struct {
		image.Image
		bytes []byte
	}{src, []byte{1}}
	imgs := []tea.Image{{Image: src, Key: "caller"}, {}, {Image: unhashable}, {Image: dynamic{unhashable}}, {Image: src}}
	var keys PictureKeys
	keys.Assign(imgs)
	if imgs[0].Key != "caller" || imgs[1].Key != "" || imgs[2].Key != "" || imgs[3].Key != "" || imgs[4].Key == "" || imgs[4].Key == "caller" {
		t.Fatal("unexpected key for external, absent or unhashable source")
	}
}

func TestPictureKeysConcurrentFrames(t *testing.T) {
	var keys PictureKeys
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 20 {
				images := []tea.Image{{Image: image.White}, {Image: image.Black}, {Image: image.White}}
				keys.Assign(images)
				if images[0].Key == "" || images[0].Key != images[2].Key || images[0].Key == images[1].Key {
					t.Error("inconsistent keys in a single frame")
					return
				}
			}
		})
	}
	wg.Wait()
}
