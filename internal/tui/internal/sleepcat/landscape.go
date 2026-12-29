package sleepcat

import (
	"image/color"
	"math"
	"math/rand/v2"
)

func (g composition) sky(b brush, day float64) {
	w, h := g.width, g.shore
	// Stars stay in the same sky on each reversal and slowly disappear at dawn.
	rng := rand.New(rand.NewPCG(19, 73))
	light := min(1, day*1.5)
	for j := range 105 {
		x, y := rng.Float64()*w, rng.Float64()*h*.65
		if g.insideTitle(x, y) || math.Hypot(x-g.orbX, y-g.orbY) < g.radius*1.35 {
			continue
		}
		c := b.dst.RGBAAt(int(x), int(y))
		t := (1 - light) * (.25 + .7*rng.Float64())
		star := blend(c, rgb(0xfff8dc), t)
		r := max(.55, (.0018+.0024*rng.Float64())*h)
		if j%8 == 0 {
			b.glow(x, y, r*6, star, .37)
			b.sparkle(wash{star, star}, x, y, r*3)
		} else {
			b.oval(wash{star, star}, x, y, r, r)
		}
	}
	// Cloud banks catch the same light as the sky, including at dusk.
	for i, pos := range [][3]float64{{-.04, .42, .185}, {.13, .29, .088}, {.72, .41, .116}, {.927, .27, .15}} {
		if !g.stack && i == 1 {
			continue
		}
		x, y := pos[0]*w, pos[1]*h
		cloud := b.at(x, y, min(w*pos[2], .37*h)/100)
		base := b.dst.RGBAAt(max(0, int(x)), int(y))
		top := blend(base, rgb(0xfffbf4), .10+day*.75)
		cloud.curve(wash{top, blend(base, top, .42)}, 0, 0,
			1, -7, 11, -9, 19, -8, 24, -20, 32, -22, 42, -19,
			54, -40, 80, -28, 79, -12, 90, -13, 97, -9, 100, 0)
	}
	fall := 1 - math.Cos(math.Pi*min(day, 1-day))
	x, y, r := g.orbX, g.orbY+fall*(h-g.orbY), g.radius
	orb := b.at(x, y, r)
	orb.glow(0, 0, 3.8, rgb(0xffdea4), .19+day*.17)
	orb.glow(0, 0, 1.93, rgb(0xffe6a5), .30)
	if day > .5 {
		orb.oval(gradient(0xfffef2, 0xffe17f), 0, 0, 1, 1)
	} else {
		orb.curve(gradient(0xfffbea, 0xffdb94), .19, -.98,
			-.59, -1.09, -1.2, -.37, -.95, .38,
			-.67, 1.24, .61, 1.24, .93, .35,
			.28, .86, -.53, -.17, .19, -.98)
		orb.sparkle(solid(0xfff6d0), .65, -.37, .25)
		orb.sparkle(solid(0xffffec), 1.01, -.82, .105)
	}
}

func (g composition) insideTitle(x, y float64) bool {
	return x > g.titleX-8 && x < g.titleX+260*g.titleScale && y > g.titleY-7 && y < g.titleY+54*g.titleScale
}

func (g composition) ridges(b brush, day float64) {
	w, h := g.width, g.shore
	far := gradient(0x6967ad, 0x444c92).daylight(gradient(0xa8c9e7, 0x82afd7), day)
	shade := gradient(0x4e559a, 0x404589).daylight(gradient(0x87b3d9, 0x7ba6cb), day)
	snow := gradient(0xffc4bb, 0xab96ce).daylight(gradient(0xfffcf3, 0xd3ecf6), day)
	for _, peak := range [][3]float64{{.36, .58, .30}, {.67, .49, .24}, {.84, .37, .22}, {.075, .47, .21}, {.212, .345, .253}, {1.02, .448, .18}} {
		x, y, span := peak[0]*w, peak[1]*h, peak[2]*w
		if !g.stack && x < .5*w {
			y += h * .16
		}
		q := h - y
		b.polygon(far, x-span, h, x-.42*span, y+.39*q, x-.36*span, y+.365*q,
			x, y, x+.25*span, y+.245*q, x+.32*span, y+.22*q, x+span, h)
		b.polygon(shade, x, y, x+.25*span, y+.245*q, x+.32*span, y+.22*q,
			x+span, h, x+.06*span, y+.7*q, x+.14*span, y+.48*q, x+.015*span, y+.35*q, x+.07*span, y+.21*q)
		b.polygon(snow, x-.28*span, y+.288*q, x, y, x+.25*span, y+.245*q,
			x+.117*span, y+.157*q, x+.09*span, y+.201*q, x+.031*span, y+.118*q,
			x-.058*span, y+.241*q, x-.082*span, y+.165*q, x-.154*span, y+.255*q, x-.163*span, y+.224*q)
	}
	// Two overlapping wooded foothills, falling towards the middle of the lake.
	for i := range 2 {
		ink := []wash{gradient(0x364780, 0x273769).daylight(gradient(0x6babc2, 0x598fad), day),
			gradient(0x182f61, 0x102452).daylight(gradient(0x41859d, 0x39778c), day)}[i]
		t := float64(i)
		base := func(x float64) float64 {
			u := x / w
			return h * (.765 + .137*t - .40*math.Abs(u-.52) + .035*math.Sin(13*u+3*t))
		}
		points := []float64{0, h + 1}
		for j := range 65 {
			x := w * float64(j) / 64
			points = append(points, x, base(x))
		}
		points = append(points, w, h+1)
		b.polygon(ink, points...)
		rng := rand.New(rand.NewPCG(391, uint64(i)))
		for x := 0.; x < w; {
			size := (.013 + .061*rng.Float64()) * h
			y := base(x)
			b.polygon(solidColor(ink.top), x-size*.26, y+2, x, y-size, x+size*.26, y+2)
			x += max(1, size*.25)
		}
	}
}

func solidColor(c color.RGBA) wash { return wash{c, c} }

func (b brush) pine(ink wash) {
	b.polygon(ink, 0, -102, 14, -60, 9, -62, 20, -37, 13, -39, 26, -11, 5, -14, 3, 0, -3, 0, -5, -14, -26, -11, -13, -39, -20, -37, -9, -62, -14, -60)
}

func (g composition) bank(b brush, day float64) {
	w, h := g.width, g.shore
	ink := gradient(0x112954, 0x081832).daylight(gradient(0x226879, 0x105267), day)
	grass := gradient(0x153865, 0x0a1a3a).daylight(gradient(0x34958f, 0x176675), day)
	b.curve(grass, 0, h*.90, .18*w, h*.83, .31*w, h*1.04, .50*w, h*.956,
		.73*w, h*.925, .92*w, h*.873, w, h*.91, w, h*.91, w, h+1, w, h+1, w, h+1, 0, h+1, 0, h+1)
	for j, v := range []float64{.005, .062, .1, .147, .203, .253, .307, .704, .737, .935, .97, .997} {
		if !g.stack && v > .5 {
			continue
		}
		size := []float64{.54, .34, .225, .34, .235, .16, .25, .24, .16, .25, .435, .53}[j]
		b.at(v*w, h*.95, min(h*size, w*.205)/100).pine(ink)
	}
	if g.stack {
		g.cabin(b, day)
	}
	b.curve(ink, 0, h*.93, .20*w, h*.90, .41*w, h, .58*w, h*.96,
		.78*w, h*.916, .84*w, h*.945, w, h*.926, w, h*.926, w, h+2, w, h+2, w, h+2, 0, h+2, 0, h+2)
	ledge := b.at(g.catX, g.catY, g.scale)
	ledge.oval(ink, 155, 154, 214, 13)
	ledge.oval(grass, 155, 150, 202, 10)
	for j := range 39 {
		x := (float64(j) + .4*math.Sin(float64(j)*36)) * w / 38
		if x > g.catX && x < g.catX+320*g.scale {
			continue
		}
		y := h * (.972 + .017*math.Sin(float64(j)*7.3))
		f := b.at(x, y, h/346)
		f.polygon(grass, 0, 0, -5, -11, 0, -5, 2, -16, 3, -4, 8, -10, 5, 0)
		if day > .6 && j%3 == 0 {
			f.oval(solid(0xffefab), 2, -14, 2.4, 2)
		}
	}
}

func (g composition) cabin(b brush, day float64) {
	c := b.at(g.width*.805, g.shore*.935, min(.155*g.width, .31*g.shore)/100)
	c.polygon(gradient(0x203458, 0x15274a).daylight(gradient(0xe6a474, 0xb87556), day), 8, 0, 8, -36, 39, -63, 90, -40, 90, 0)
	c.polygon(solid(0x16244a).daylight(solid(0x965861), day), 57, -35, 90, -35, 90, 0, 57, 0)
	c.polygon(solid(0x1b2854).daylight(solid(0x945466), day), 69, -47, 69, -69, 77, -69, 77, -47)
	roof := gradient(0x364677, 0x111f4a).daylight(gradient(0xd47361, 0x903f4d), day)
	c.polygon(roof, 0, -33, 34, -68, 71, -68, 101, -33, 61, -33, 34, -59, 8, -33)
	c.line(solid(0x94a3d7).daylight(solid(0xffcca1), day), 2, 1, -33, 34, -68, 71, -68)
	c.polygon(solid(0x111d3e).daylight(solid(0x624353), day), 40, 0, 40, -26, 52, -26, 52, 0)
	for _, x := range []float64{17, 66} {
		c.glow(x+7, -19, 33, rgb(0xffb363), .43*(1-day))
		window := gradient(0xfff5b1, 0xffad5b).daylight(gradient(0xb7eaff, 0x5591b0), day)
		c.polygon(window, x, -26, x+15, -26, x+15, -12, x, -12)
		c.line(roof, 1.5, x+7, -26, x+7, -12)
		c.line(roof, 1.5, x, -20, x+15, -20)
	}
	c.oval(solid(0xffd581).daylight(solid(0x587fa3), day), 34, -39, 4, 4)
}

func (g composition) reflection(b brush, day, pet float64) {
	shore := int(g.shore)
	bottom := blend(rgb(0x091333), rgb(0x449dc2), day)
	for y := shore + 1; y < int(g.height); y++ {
		t := float64(y-shore) / (g.height - g.shore)
		source := max(0, shore-int(t*g.shore*.53)-1)
		wave := math.Sin(math.Pi * pet)
		mirror := int((math.Sin(144*t+wave) + math.Sin(67*t-wave)) * (1 + 4*t))
		water := blend(rgb(0x345597), rgb(0x84d7e6), day)
		water = blend(water, bottom, t)
		for x := 0; x < int(g.width); x++ {
			v := b.dst.RGBAAt(max(0, min(int(g.width)-1, x+mirror)), source)
			b.dst.SetRGBA(x, y, blend(v, water, .32+.6*t))
		}
	}
	tone := solid(0x53769e).daylight(solid(0xb1e8ec), day)
	b.line(tone, 1, 0, g.shore, g.width, g.shore)
	rng := rand.New(rand.NewPCG(5, 512))
	for j := range 130 {
		x, y := rng.Float64()*g.width, g.shore+rng.Float64()*(g.height-g.shore)
		width := (.004 + .037*rng.Float64()) * g.width
		ink := blend(b.dst.RGBAAt(int(x), int(y)), tone.top, .2+.24*float64(j%2))
		b.line(solidColor(ink), max(1., g.height*.0024), x, y, x+width, y)
	}
}

func (g composition) glints(b brush, day, seconds float64) {
	rng := rand.New(rand.NewPCG(6, 312))
	// The nearer streaks move faster. The light path follows the orb.
	strength := math.Abs(day*2 - 1)
	for range 36 {
		v := rng.Float64()
		y := g.shore + 2 + (g.height-g.shore-2)*v
		x := g.orbX + (rng.Float64()-.5)*g.radius*(1+v*1.2) + math.Sin(seconds*(1+v)+v*30)*g.radius*.22
		w := g.radius * (.12 + .6*rng.Float64())
		c := b.dst.RGBAAt(int(x), int(y))
		tone := blend(c, rgb(0xffeab2), strength*(.8-.52*v))
		b.line(solidColor(tone), max(1, g.height*.0035), x, y, x+w, y)
	}
}

func (g composition) motion(b brush, t, day float64) {
	rng := rand.New(rand.NewPCG(723, 12))
	if day < .6 {
		for _, v := range [][2]float64{{.13, .15}, {.21, .06}, {.63, .34}, {.72, .092}, {.95, .30}} {
			x, y := g.width*v[0], g.shore*v[1]
			if g.insideTitle(x, y) {
				continue
			}
			phase := .5 + .5*math.Sin(math.Floor(t*2)*1.1+v[0]*40)
			b.sparkle(solid(0xffefcd), x, y, (.008+.008*phase)*g.shore)
		}
		// A brief meteor traverses the clear strip at upper left.
		f := math.Mod(t+.3, 12.)
		if f < 1.5 {
			for j := range 12 {
				u := f - .022*float64(j)
				if u < 0 || u > 1.2 {
					continue
				}
				x, y := g.width*(.245-.123*u), g.shore*(.02+.218*u)
				c := b.dst.RGBAAt(int(x), int(y))
				b.line(solidColor(blend(c, rgb(0xfdeaff), .96-.079*float64(j))), max(1, g.shore*.004), x, y, x+.0028*g.width, y-.005*g.shore)
			}
		}
	}
	t = math.Floor(t*4) / 4
	if g.stack {
		unit := min(.155*g.width, .31*g.shore) / 100
		for j := range 5 {
			f := math.Mod(t*.26+float64(j)/5, 1.)
			x := g.width*.805 + unit*(73+26*f+math.Sin(9*f)*3)
			y := g.shore*.935 - unit*(74+43*f)
			b.glow(x, y, (6+9*f)*unit, rgb(0xfff4fc), .65*(1-f))
		}
	}
	if day >= .6 {
		return
	}
	for j := range 10 {
		x := g.width * rng.Float64()
		if x > g.catX && x < g.catX+320*g.scale {
			continue
		}
		phase := float64(j)*7 + t*1.3
		y := (.928 - .092*rng.Float64() + .016*math.Sin(phase)) * g.shore
		r := (1.1 + .47*math.Cos(phase*1.4)) * max(.8, g.height/360)
		b.glow(x, y, 6*r, rgb(0xffcd59), .32)
		b.oval(solid(0xffeb9e), x, y, r, r)
	}
}
