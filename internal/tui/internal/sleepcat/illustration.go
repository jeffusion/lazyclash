package sleepcat

import (
	"image"
	"image/color"
	"image/draw"
	"math"

	"charm.land/lipgloss/v2"

	"github.com/nelvko/lazyclash/internal/tui/internal/graphics"
	"github.com/nelvko/lazyclash/internal/tui/layout"
)

// Illustration belongs to one About visit. The landscape only changes on
// resize and during a sky transition. The moving layers reuse a work canvas.
type Illustration struct {
	background, frame, cat *image.RGBA
	place                  composition
	daylight               int
	resting                bool
}

type composition struct {
	width, height, shore       float64
	catX, catY, scale          float64
	orbX, orbY, radius         float64
	titleX, titleY, titleScale float64
	stack                      bool
}

func compose(o Options, water int, cell image.Point) composition {
	w, h := float64(o.Width*cell.X), float64((o.Height+water)*cell.Y)
	g := composition{width: w, height: h, shore: min(h*.85, float64(o.Height*cell.Y)), stack: o.geometry().stack}
	g.orbX, g.orbY, g.radius = w*.847, g.shore*.21, min(w*.052, g.shore*.102)
	if g.stack {
		g.scale = min(w*.52/320, g.shore*.58/160)
		g.catX = w*.5 - 160*g.scale
		g.titleScale = min(.49*w/255, .24*g.shore/48)
		g.titleX, g.titleY = w*.5-127.5*g.titleScale, .18*g.shore-21*g.titleScale
	} else {
		g.scale = min(w*.47/320, g.shore*.69/160)
		g.catX = .715*w - 160*g.scale
		g.titleScale = min(.37*w/255, .34*g.shore/48)
		g.titleX, g.titleY = .245*w-127.5*g.titleScale, .37*g.shore-22*g.titleScale
		g.orbX, g.orbY, g.radius = w*.87, g.shore*.19, min(w*.039, g.shore*.097)
	}
	g.catY = g.shore - 157*g.scale
	return g
}

func (g composition) regions(cell image.Point) (layout.Region, layout.Region) {
	region := func(x, y, w, h float64) layout.Region {
		left, top := int(x)/cell.X, int(y)/cell.Y
		return layout.Region{X: left, Y: top, W: int(math.Ceil((x+w)/float64(cell.X))) - left, H: int(math.Ceil((y+h)/float64(cell.Y))) - top}
	}
	r := g.radius
	return region(g.catX, g.catY, 320*g.scale, 160*g.scale), region(g.orbX-r, g.orbY-r, 2*r, 2*r)
}

// Large identifies canvases where a single breath could otherwise send
// several hundred thousand changed pixels to the terminal every tick.
func (i *Illustration) Large() bool {
	return i.frame != nil && len(i.frame.Pix) > 4*640_000
}

// Draw returns a borrowed frame, valid until the next call. The terminal
// snapshots only the tiles whose pixels changed before handing them to Tea.
func (i *Illustration) Draw(o Options, water int, cell image.Point, halfStep bool) (*image.RGBA, layout.Region, layout.Region) {
	size := graphics.PixelSize(image.Pt(o.Width, o.Height+water), cell)
	if !o.valid() || water < 0 || size.X == 0 {
		*i = Illustration{}
		return nil, layout.Region{}, layout.Region{}
	}
	g := compose(o, water, cell)
	if g.scale < .21 || !i.prepareCat(int(math.Round(160*g.scale))*2) {
		*i = Illustration{}
		return nil, layout.Region{}, layout.Region{}
	}
	resting := o.Quiet && o.Pet == 0
	changed := i.background == nil || i.place != g || i.daylight != o.Daylight() || i.resting != resting
	if changed {
		bounds := image.Rect(0, 0, int(g.width), int(g.height))
		if i.background == nil || i.background.Bounds() != bounds {
			i.background = image.NewRGBA(bounds)
			i.frame = image.NewRGBA(bounds)
		}
		i.place, i.daylight, i.resting = g, o.Daylight(), resting
		g.landscape(paint(i.background), o)
		// Reflect the resting cat, independent of which frame was first
		// rendered at this size. Keep the light path and ripples separate.
		copy(i.frame.Pix, i.background.Pix)
		b := paint(i.frame)
		day := float64(o.Daylight()) / 10
		b.at(g.catX, g.catY, g.scale).kitten(i.cat, 0, 0, day)
		g.reflection(b, day, 0)
		start := (int(g.shore) + 1) * i.frame.Stride
		if resting {
			// Retain the stationary cat and landscape together to avoid
			// re-uploading a large part of the sky on every remote tick.
			g.motion(b, 3, day)
			g.glints(b, day, 3)
			start = 0
		}
		copy(i.background.Pix[start:], i.frame.Pix[start:])
	}
	copy(i.frame.Pix, i.background.Pix)
	b := paint(i.frame)
	frame := float64(o.Frame)
	pet := float64(o.Pet)
	if halfStep {
		frame += .5
		if pet > 0 {
			pet += .5
		}
	}
	seconds, day := frame/8, float64(o.Daylight())/10
	cat := b.at(g.catX, g.catY, g.scale)
	if !resting {
		sceneTime, catTime := seconds, seconds
		if o.Quiet {
			sceneTime, catTime = 3, 0
		} else {
			// Leave a quiet interval between breaths, longer on a large
			// canvas. Each cycle starts and ends in the original pose.
			period := 4.
			if i.Large() {
				period = 8
			}
			catTime = math.Mod(seconds, period)
			if catTime >= 2 {
				catTime = 0
			}
		}
		g.motion(b, sceneTime, day)
		cat.kitten(i.cat, catTime, pet/9, day)
		if pet > 0 {
			g.reflection(b, day, pet/9)
		}
		g.glints(b, day, math.Floor(sceneTime*4)/4)
	}
	cat.dream(seconds, pet/9, o.Daytime(), g.stack)
	petArea, skyArea := g.regions(cell)
	return i.frame, petArea, skyArea
}

func (g composition) landscape(b brush, o Options) {
	day := float64(o.Daylight()) / 10
	ramp := skyRamps[o.Daylight()]
	var stops [8]color.RGBA
	for i, value := range ramp {
		stops[i] = color.RGBAModel.Convert(lipgloss.Color(value)).(color.RGBA)
	}
	for y := 0; y <= int(g.shore); y++ {
		t := min(6.999, float64(y)/g.shore*8.5)
		k := int(t)
		row := image.Rect(0, y, int(g.width), y+1)
		draw.Draw(b.dst, row, image.NewUniform(blend(stops[k], stops[k+1], t-float64(k))), image.Point{}, draw.Src)
	}
	g.sky(b, day)
	g.ridges(b, day)
	g.bank(b, day)

	title := b.at(g.titleX, g.titleY, g.titleScale)
	title.lettering(o.Daytime())
}

// A clipped radial falloff keeps the glow continuous across cell boundaries.
func (b brush) glow(x, y, radius float64, ink color.RGBA, strength float64) {
	x, y, radius = b.x+x*b.scale, b.y+y*b.scale, radius*b.scale
	r := image.Rect(int(x-radius), int(y-radius), int(x+radius)+1, int(y+radius)+1).Intersect(b.dst.Rect)
	for py := r.Min.Y; py < r.Max.Y; py++ {
		dy := (float64(py) + .5 - y) / radius
		for px := r.Min.X; px < r.Max.X; px++ {
			dx := (float64(px) + .5 - x) / radius
			t := 1 - dx*dx - dy*dy
			if t > 0 {
				b.dst.SetRGBA(px, py, blend(b.dst.RGBAAt(px, py), ink, strength*t*t*t))
			}
		}
	}
}

func (b brush) sparkle(ink wash, x, y, r float64) {
	b.polygon(ink, x, y-r, x+.2*r, y-.23*r, x+.8*r, y, x+.2*r, y+.2*r, x, y+r, x-.2*r, y+.2*r, x-.8*r, y, x-.2*r, y-.2*r)
}

func (b brush) dream(t, pet float64, light, stack bool) {
	x, y := 73., 28.
	if stack {
		x, y = 52, 45
	}
	if pet > 0 {
		f := math.Sin(math.Pi * pet)
		b.at(x-6*pet, y-39*pet, 1.6*f).heartShape()
		for i := range 3 {
			a := float64(i)*.9 - 2.5
			b.sparkle(solid(0xffebac), x+math.Cos(a)*(20+24*pet), y-25*pet+math.Sin(a)*(20+24*pet), 5*f)
		}
		return
	}
	for i := range 3 {
		f := math.Mod(t*.34+float64(i)/3, 1)
		ink := solid(0x70e0ff)
		if light {
			ink = solid(0x036bdd)
		}
		u, v := x-28*f+math.Sin(f*math.Pi*2)*3, y-62*f
		if !stack {
			u, v = x-35*f, y-51*f
		}
		z := b.at(u, v, (.64+.53*f)*math.Pow(math.Sin(math.Pi*f), .4))
		if z.scale > .1 {
			z.line(ink, 2.25, 0, 0, 8, 0, 0, 8, 8, 8)
		}
	}
}
