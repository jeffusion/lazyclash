package sleepcat

import (
	"bytes"
	_ "embed"
	"image"
	"math"
	"sync"

	"golang.org/x/image/draw"
	"golang.org/x/image/math/f64"
	"golang.org/x/image/webp"
)

// Original transparent 840 × 420 mascot from the lazyclash homepage.
// Keep the face, paws and silhouette from the same artwork as docs/images/logo.svg.
//
//go:embed mascot.webp
var mascot []byte

var original = sync.OnceValues(func() (image.Image, error) {
	return webp.Decode(bytes.NewReader(mascot))
})

// Resample only when the terminal changes size. Each frame then interpolates
// at screen resolution, including the thin white strokes in the face.
func (i *Illustration) prepareCat(width int) bool {
	if i.cat != nil && i.cat.Rect.Dx() == width {
		return true
	}
	src, err := original()
	if err != nil {
		return false
	}
	bounds := image.Rect(0, 0, width, width/2)
	layer := image.NewRGBA(bounds)
	draw.CatmullRom.Scale(layer, bounds, src, src.Bounds(), draw.Src, nil)
	// Bake the rim light into the same layer so it tracks every motion.
	i.cat = image.NewRGBA(bounds)
	draw.DrawMask(i.cat, bounds, image.NewUniform(rgb(0x4b87bc)), image.Point{}, layer, image.Pt(0, max(1, width/190)), draw.Src)
	draw.Draw(i.cat, bounds, layer, image.Point{}, draw.Over)
	return true
}

func (b brush) kitten(cat *image.RGBA, seconds, pet, day float64) {
	b.oval(solid(0x08122f).daylight(solid(0x133f59), day), 157, 156, 151, 4)
	if seconds == 0 && pet == 0 {
		at := image.Pt(int(math.Round(b.x)), int(math.Round(b.y)))
		draw.Draw(b.dst, cat.Bounds().Add(at), cat, image.Point{}, draw.Over)
		return
	}
	w, h := float64(cat.Rect.Dx()), float64(cat.Rect.Dy())
	pat := math.Sin(math.Pi * pet)
	// The paws rest on the bank. Inhale slowly, then tuck the head down
	// under a pat. The ear and tail have their own, delayed motion.
	breath := .5 - .5*math.Cos(math.Pi*seconds)
	rise := .033*breath - .088*pat
	flick := math.Exp(-24*math.Pow(seconds-.48, 2)) * math.Sin(4*math.Pi*seconds)
	ear := .15*flick + .26*pat
	tail := .14*breath*math.Sin(math.Pi*seconds-.9) + .36*pat*math.Sin(2*math.Pi*pet)
	x := math.Round(b.x)
	// Below the neck the chin and both paws stay still while the cat sleeps.
	// The positive half of the breath and the flick both pivot on this line.
	neck := int(math.Round(b.y + h*225/420))
	scale := 1 + rise
	y := float64(neck) - (float64(neck)-math.Round(b.y))*scale

	// The dividing lines go through transparent space between the ears
	// and beside the tail. All pieces share the same base transform at
	// their joints, even when the terminal uses fractional font scaling.
	left := int(x - .05*w)
	right := int(x + 1.06*w)
	top := int(y) - 1
	bottom := int(b.y+h) + 1
	tip := int(x + w*620/840)
	brow := int(y + h*scale*96/420)
	split := int(x + w*364/840)
	shape := func(clip image.Rectangle, swing float64) {
		dst := b.dst.SubImage(clip).(*image.RGBA)
		tx := f64.Aff3{1, swing * scale, x - swing*(float64(clip.Max.Y)-y), 0, scale, y}
		draw.ApproxBiLinear.Transform(dst, tx, cat, cat.Bounds(), draw.Over, nil)
	}
	shape(image.Rect(left, top, split, brow), ear)
	shape(image.Rect(split, top, tip, brow), 0)
	shape(image.Rect(left, brow, tip, neck), 0)
	shape(image.Rect(tip, top, right, neck), tail)
	body := image.Rect(left, neck, right, bottom)
	draw.Draw(b.dst, body, cat, body.Min.Sub(image.Pt(int(x), int(math.Round(b.y)))), draw.Over)
}

func (b brush) heartShape() {
	b.curve(gradient(0xffb4b0, 0xff477a), 0, 11,
		-3, 8, -16, 1, -12, -7,
		-10, -12, -3, -12, 0, -6,
		3, -12, 10, -12, 12, -7,
		16, 1, 3, 8, 0, 11)
	b.oval(solid(0xffeedf), -7, -5, 2, 1.5)
}
