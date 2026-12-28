package widget

import (
	"math"

	"github.com/nelvko/lazyclash/internal/tui/internal/graphics"
)

// Fallbacks for the short time a graphic layout can be visible as text
// (for example, behind a dimmed modal). Each occupies exactly one cell.
var pageSymbols = map[string]string{
	"overview": "▦", "proxies": "◎", "profiles": "▤", "connections": "⇄",
	"rules": "⑂", "logs": "≡", "settings": "⚙︎",
}

var cardSymbols = map[CardIcon]string{
	CardCore: "chip", CardProfile: "profiles", CardNetwork: IconTune,
	CardRoute: "rules", CardLatency: IconSortDelay, CardIP: "proxies", CardTraffic: "chart",
}

// Original paths, all in the same 24-unit view box. The key for an action
// is its basic UI glyph. Page and card identifiers never come from user data.
var iconPaths = map[string]func(*graphics.Pen){
	"/": func(p *graphics.Pen) { p.Ring(10, 10, 7); p.Line(15, 15, 21, 21) },
	"overview": func(p *graphics.Pen) {
		p.Box(3, 3, 7, 10, 1.5, false)
		p.Box(14, 3, 7, 6, 1.5, false)
		p.Box(3, 17, 7, 4, 1.5, false)
		p.Box(14, 13, 7, 8, 1.5, false)
	},
	"proxies": func(p *graphics.Pen) {
		p.Ring(12, 12, 9)
		p.Arc(12, 12, 4, 9, 0, 360)
		p.Line(3, 12, 21, 12)
	},
	"profiles": func(p *graphics.Pen) {
		p.Line(5, 8, 3, 8, 3, 21, 15, 21, 15, 19)
		p.Box(7, 3, 14, 14, 2, false)
		p.Line(11, 8, 17, 8)
		p.Line(11, 12, 15, 12)
	},
	"connections": func(p *graphics.Pen) {
		p.Line(3, 8, 21, 8, 16, 3)
		p.Line(21, 16, 3, 16, 8, 21)
	},
	"rules": func(p *graphics.Pen) {
		p.Ring(6, 5, 2.5)
		p.Ring(6, 19, 2.5)
		p.Ring(18, 5, 2.5)
		p.Line(6, 8, 6, 16)
		p.Line(6, 15, 10, 12, 15, 12, 18, 9, 18, 8)
	},
	"logs": func(p *graphics.Pen) {
		p.Box(2.5, 4, 19, 16, 3, false)
		p.Line(7, 9, 10, 12, 7, 15)
		p.Line(13, 15, 17, 15)
	},
	"settings": drawCog,
	"chip": func(p *graphics.Pen) {
		p.Box(5, 5, 14, 14, 2, false)
		p.Box(9, 9, 6, 6, 1, false)
		for _, v := range []float64{9, 15} {
			p.Line(2, v, 5, v)
			p.Line(19, v, 22, v)
			p.Line(v, 2, v, 5)
			p.Line(v, 19, v, 22)
		}
	},
	"chart": func(p *graphics.Pen) {
		p.Line(3, 4, 3, 20, 21, 20)
		p.Line(7, 14, 11, 9, 15, 12, 21, 5)
	},
	IconRefresh: func(p *graphics.Pen) {
		p.Arc(12, 12, 8.3, 8.3, -46, 238)
		p.Line(14, 6, 20, 6, 20, 1.9)
	},
	IconTest: func(p *graphics.Pen) { p.Line(14, 2, 4, 14, 11, 14, 10, 22, 20, 10, 13, 10, 14, 2) },
	IconCopy: func(p *graphics.Pen) {
		p.Box(8, 8, 13, 13, 2.5, false)
		p.Line(4, 15, 3, 14, 3, 5, 5, 3, 14, 3, 15, 4)
	},
	IconPaste: func(p *graphics.Pen) {
		p.Line(8, 5, 6, 5, 4, 7, 4, 19, 6, 21, 18, 21, 20, 19, 20, 7, 18, 5, 16, 5)
		p.Box(8, 2.5, 8, 5, 1.5, false)
		p.Line(9, 12, 15, 12)
		p.Line(9, 16, 13, 16)
	},
	IconLocate: func(p *graphics.Pen) {
		p.Ring(12, 12, 7)
		p.Dot(12, 12, 2.5)
		p.Line(12, 2, 12, 5)
		p.Line(12, 19, 12, 22)
		p.Line(2, 12, 5, 12)
		p.Line(19, 12, 22, 12)
	},
	IconSort: func(p *graphics.Pen) {
		p.Line(3, 6, 21, 6)
		p.Line(3, 12, 16, 12)
		p.Line(3, 18, 11, 18)
	},
	IconSortDelay: func(p *graphics.Pen) {
		p.Arc(12, 14, 9, 9, 146, 394)
		p.Line(12, 14, 17, 9)
		p.Dot(12, 14, 2)
	},
	IconSortName: func(p *graphics.Pen) {
		p.Line(2, 17, 7, 5, 12, 17)
		p.Line(4, 13, 10, 13)
		p.Line(14, 6, 21, 6, 14, 17, 21, 17)
	},
	IconShuffle: func(p *graphics.Pen) {
		p.Line(3, 6, 7, 6, 16, 18, 21, 18, 18, 15)
		p.Line(21, 18, 18, 21)
		p.Line(3, 18, 7, 18, 10, 14)
		p.Line(14, 10, 17, 6, 21, 6, 18, 3)
		p.Line(21, 6, 18, 9)
	},
	IconAdd:       func(p *graphics.Pen) { p.Line(4, 12, 20, 12); p.Line(12, 4, 12, 20) },
	IconCheck:     func(p *graphics.Pen) { p.Line(3, 12, 9, 18, 21, 5) },
	IconUnchecked: drawCheckbox,
	IconChecked: func(p *graphics.Pen) {
		drawCheckbox(p)
		p.Line(7.5, 12, 11, 15.5, 17, 9)
	},
	IconSelectOpen:   func(p *graphics.Pen) { p.Line(4, 16, 12, 8, 20, 16) },
	IconSelectClosed: func(p *graphics.Pen) { p.Line(4, 8, 12, 16, 20, 8) },
	"↖":              func(p *graphics.Pen) { p.Line(19, 19, 5, 5, 16, 5); p.Line(5, 5, 5, 16) },
	"↗":              func(p *graphics.Pen) { p.Line(5, 19, 19, 5, 8, 5); p.Line(19, 5, 19, 16) },
	"↘":              func(p *graphics.Pen) { p.Line(5, 5, 19, 19, 8, 19); p.Line(19, 19, 19, 8) },
	"↙":              func(p *graphics.Pen) { p.Line(19, 5, 5, 19, 16, 19); p.Line(5, 19, 5, 8) },
	IconClose:        drawCross, IconClear: drawCross,
	IconPause: func(p *graphics.Pen) {
		p.Box(6, 5, 2, 14, 1, true)
		p.Box(16, 5, 2, 14, 1, true)
	},
	IconResume: func(p *graphics.Pen) { p.Line(6, 4, 20, 12, 6, 20, 6, 4) },
	IconStop:   func(p *graphics.Pen) { p.Box(6, 6, 12, 12, 2, true) },
	IconMore:   func(p *graphics.Pen) { p.Dot(5, 12, 1.75); p.Dot(12, 12, 1.75); p.Dot(19, 12, 1.75) },
	IconGrip: func(p *graphics.Pen) {
		for _, y := range []float64{5, 12, 19} {
			p.Dot(8.5, y, 1.75)
			p.Dot(15.5, y, 1.75)
		}
	},
	IconAdjust: drawCog,
	IconTune: func(p *graphics.Pen) {
		p.Line(3, 7, 8, 7)
		p.Ring(10, 7, 2.4)
		p.Line(12.5, 7, 21, 7)
		p.Line(3, 17, 12, 17)
		p.Ring(14, 17, 2.4)
		p.Line(16.5, 17, 21, 17)
	},
	IconConfig: func(p *graphics.Pen) {
		p.Line(13, 3, 5, 3, 5, 21, 19, 21, 19, 9, 13, 3, 13, 9, 19, 9)
		p.Line(9, 13, 15, 13)
		p.Line(9, 17, 13, 17)
	},
	IconCollection: func(p *graphics.Pen) {
		p.Line(2, 8, 12, 3, 22, 8, 12, 13, 2, 8)
		p.Line(3, 13, 12, 17, 21, 13)
		p.Line(3, 17, 12, 21, 21, 17)
	},
	IconZoom: func(p *graphics.Pen) {
		p.Line(4, 9, 4, 4, 9, 4)
		p.Line(15, 4, 20, 4, 20, 9)
		p.Line(4, 15, 4, 20, 9, 20)
		p.Line(15, 20, 20, 20, 20, 15)
	},
	IconRestore: func(p *graphics.Pen) {
		p.Line(4, 9, 9, 9, 9, 4)
		p.Line(15, 4, 15, 9, 20, 9)
		p.Line(4, 15, 9, 15, 9, 20)
		p.Line(15, 20, 15, 15, 20, 15)
	},
	IconExternal: func(p *graphics.Pen) {
		p.Line(10, 5, 5, 5, 3, 7, 3, 19, 5, 21, 17, 21, 19, 19, 19, 14)
		p.Line(10, 14, 21, 3, 14, 3)
		p.Line(21, 3, 21, 10)
	},
	IconUndo: func(p *graphics.Pen) {
		p.Line(8, 4, 3, 9, 8, 14)
		p.Line(3, 9, 15, 9)
		p.Arc(15, 14, 5, 5, -90, 90)
		p.Line(15, 19, 9, 19)
	},
	IconFormat: drawSpark, IconFormatActive: drawSpark,
	IconPrepend: func(p *graphics.Pen) {
		p.Line(4, 4, 20, 4)
		p.Line(12, 21, 12, 9, 7, 14)
		p.Line(12, 9, 17, 14)
	},
	IconAppend: func(p *graphics.Pen) {
		p.Line(4, 20, 20, 20)
		p.Line(12, 3, 12, 15, 7, 10)
		p.Line(12, 15, 17, 10)
	},
	IconBack: func(p *graphics.Pen) {
		p.Line(21, 12, 3, 12, 10, 5)
		p.Line(3, 12, 10, 19)
	},
	IconEnter: func(p *graphics.Pen) {
		p.Line(3, 12, 21, 12, 14, 5)
		p.Line(21, 12, 14, 19)
	},
	IconReturn: func(p *graphics.Pen) { p.Line(15, 5, 8, 12, 15, 19) },
	IconDetail: drawChevron, IconLink: drawChevron,
	IconScrollDown: func(p *graphics.Pen) { p.Line(12, 3, 12, 21, 5, 14); p.Line(12, 21, 19, 14) },
	IconScrollUp:   func(p *graphics.Pen) { p.Line(12, 21, 12, 3, 5, 10); p.Line(12, 3, 19, 10) },
	IconExpand:     func(p *graphics.Pen) { p.Line(5, 9, 12, 16, 19, 9) },
	IconCollapse:   func(p *graphics.Pen) { p.Line(5, 15, 12, 8, 19, 15) },
	TooltipIcon:    drawInfo, IconInfo: drawInfo,
	IconOn:          func(p *graphics.Pen) { p.Dot(12, 12, 10) },
	IconOff:         func(p *graphics.Pen) { p.Ring(12, 12, 9) },
	IconWaiting:     func(p *graphics.Pen) { p.Ring(12, 12, 9); p.Line(12, 7, 12, 12, 16, 14) },
	IconUnavailable: func(p *graphics.Pen) { p.Ring(12, 12, 8); p.Line(6, 6, 18, 18) },
	IconAlert: func(p *graphics.Pen) {
		p.Line(12, 3, 2, 20, 22, 20, 12, 3)
		p.Line(12, 9, 12, 13)
		p.Dot(12, 16.5, 1.1)
	},
}

func drawCog(p *graphics.Pen) {
	p.Ring(12, 12, 3)
	p.Ring(12, 12, 7.2)
	for i := range 8 {
		s, c := math.Sincos(float64(i) * math.Pi / 4)
		p.Line(12+7*c, 12+7*s, 12+10*c, 12+10*s)
	}
}

func drawCheckbox(p *graphics.Pen) { p.Box(2.5, 2.5, 19, 19, 4, false) }

func drawCross(p *graphics.Pen) {
	p.Line(6, 6, 18, 18)
	p.Line(6, 18, 18, 6)
}

func drawSpark(p *graphics.Pen) {
	p.Line(10, 4, 13, 10, 19, 13, 13, 16, 10, 22, 7, 16, 2, 13, 7, 10, 10, 4)
	p.Line(19, 2, 19, 8)
	p.Line(16, 5, 22, 5)
}

func drawInfo(p *graphics.Pen) {
	p.Ring(12, 12, 9)
	p.Dot(12, 8, 1.35)
	p.Line(12, 12, 12, 16)
}

func drawChevron(p *graphics.Pen) { p.Line(9, 6, 15, 12, 9, 18) }
