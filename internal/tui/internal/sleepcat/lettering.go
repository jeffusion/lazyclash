package sleepcat

// The same rounded strokes form the name in the sky and the drifting Z's.
// Leave the version, URL and key labels to the terminal's own font.
func (b brush) lettering(light bool) {
	ink, z := solid(0xf2f7ff), solid(0x70e0ff)
	if light {
		ink, z = solid(0x133760), solid(0x036bdd)
	}
	const stroke = 6.8
	l := func(x float64) {
		b.line(ink, stroke, x, 3, x, 29)
		b.arc(ink, stroke, x, 29, x, 35, x+5, 35)
	}
	a := func(x float64) {
		b.arc(ink, stroke, x+20, 24, x+20, 13, x+10, 13)
		b.arc(ink, stroke, x+10, 13, x, 13, x, 24)
		b.arc(ink, stroke, x, 24, x, 35, x+10, 35)
		b.arc(ink, stroke, x+10, 35, x+20, 35, x+20, 24)
		b.line(ink, stroke, x+20, 14, x+20, 35)
	}
	l(4)
	a(18)
	b.line(z, 7.6, 49, 5, 75, 5, 49, 35, 75, 35)
	b.line(ink, stroke, 85, 14, 95, 34)
	b.line(ink, stroke, 106, 14, 95, 37)
	b.arc(ink, stroke, 95, 37, 92, 46, 84, 45)
	b.arc(ink, stroke, 141, 8, 137, 3, 130, 3)
	b.arc(ink, stroke, 130, 3, 115, 3, 115, 19)
	b.arc(ink, stroke, 115, 19, 115, 35, 130, 35)
	b.arc(ink, stroke, 130, 35, 137, 35, 141, 30)
	l(153)
	a(167)
	b.arc(ink, 6, 215, 15, 212, 13, 207, 13)
	b.arc(ink, 6, 207, 13, 199, 13, 199, 18)
	b.arc(ink, 6, 199, 18, 199, 22, 208, 24)
	b.arc(ink, 6, 208, 24, 216, 25, 216, 30)
	b.arc(ink, 6, 216, 30, 216, 35, 208, 35)
	b.arc(ink, 6, 208, 35, 203, 35, 199, 32)
	b.line(ink, stroke, 227, 3, 227, 35)
	b.arc(ink, stroke, 227, 23, 227, 13, 238, 13)
	b.arc(ink, stroke, 238, 13, 247, 13, 247, 23)
	b.line(ink, stroke, 247, 23, 247, 35)
}
