package app

import (
	"math"

	"github.com/Kuddev/mujica-ui/gfx"
	"github.com/Kuddev/mujica-ui/ui"
	"github.com/Kuddev/reimv/internal/design"
)

func (m *Model) activity(c ui.C, kind string, size float32, color gfx.Color) {
	ui.Slot(c).Size(size, size).Draw(func(d *ui.DrawContext) {
		paintActivity(d.Canvas, d.Rect, kind, color, m.settings.ReduceMotion)
	})
}

func paintActivity(c *gfx.Canvas, r gfx.Rect, kind string, color gfx.Color, reduced bool) {
	side := min(r.Width, r.Height)
	if side <= 0 || color.Alpha <= 0 {
		return
	}
	// At three quarters the sheets are seated, the beam is centered and the link is lit.
	phase := float32(.75)
	animate := !reduced && !c.ReduceMotion() && c.HasClock()
	if animate {
		phase = float32(c.Now()%design.LEDPeriod) / float32(design.LEDPeriod)
	}

	// Coordinates are fractions of a centered square, relative to its midpoint.
	cx, cy := r.X+r.Width*design.Half, r.Y+r.Height*design.Half
	round := func(x, y, w, h float32, tint gfx.Color) {
		left, top := cx+(x-w*design.Half)*side, cy+(y-h*design.Half)*side
		c.Rounded(gfx.Rect{X: left, Y: top, Width: w * side, Height: h * side}, design.RFull, tint)
	}
	diamond := func(y, w, h, alpha float32) {
		mid := cy + y*side
		dx, dy := w*side*design.Half, h*side*design.Half
		tint := color.WithAlpha(color.Alpha * alpha)
		c.FillQuad(gfx.Quad{
			Points: [4]gfx.Point{{X: cx, Y: mid - dy}, {X: cx + dx, Y: mid}, {X: cx - dx, Y: mid}, {X: cx, Y: mid + dy}},
			Tint:   [4]gfx.Color{tint, tint, tint, tint},
		})
	}
	fade := func(alpha float32) gfx.Color { return color.WithAlpha(color.Alpha * alpha) }

	switch kind {
	case "read":
		// Paint back to front, but land the top sheet first.
		lift := easeInOutCubicF((phase - .78) / .22)
		for i := 2; i >= 0; i-- {
			layer := float32(i)
			land := easeInOutCubicF((phase-.18*layer)/.29) - lift
			y := .22*(layer-1) + .04 - .13*(1-land)
			diamond(y, .84, .32, (.34+.66*land)*(1-.24*layer))
		}
	case "scan":
		for i, width := range [...]float32{.62, .48, .65, .39} {
			round(width*design.Half-.32, .19*(float32(i)-1.5), width, .075, fade(.35))
		}
		y := -.35 * float32(math.Cos(2*math.Pi*float64(phase)))
		beam := design.AppIconAccent.WithAlpha(color.Alpha)
		glow := color.Alpha * .16
		round(0, y, .92, .23, beam.WithAlpha(glow))
		round(0, y, .86, .09, beam)
	case "link":
		join := easeInOutCubicF(phase/.52) - easeInOutCubicF((phase-.78)/.22)
		lit := easeInOutCubicF((join - .8) / .2)
		x := .37 - .19*join
		stem := .46 - x
		for _, sign := range [...]float32{-1, 1} {
			round(sign*(x+stem*design.Half), 0, stem, .09, fade(.46+.54*join))
			round(sign*x, 0, .15, .38, fade(.72+.28*join))
		}
		glow := .24 + .32*lit
		round(0, 0, glow, glow, fade(.16*lit))
		diamond(0, .14+.1*lit, .19+.15*lit, .2+.8*lit)
	default:
		return
	}
	if animate {
		c.RequestFrameIn(design.FrameInterval)
	}
}
