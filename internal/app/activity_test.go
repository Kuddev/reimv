package app

import (
	"slices"
	"testing"
	"time"

	"github.com/Kuddev/mujica-ui/gfx"
	"github.com/Kuddev/reimv/internal/design"
)

func activityFrame(t *testing.T, kind string, size float32, now time.Duration, reduced, systemReduced bool) *gfx.Canvas {
	t.Helper()
	var c gfx.Canvas
	c.SetClock(func() time.Duration { return now })
	c.SetReduceMotion(systemReduced)
	c.BeginFrame()
	r := gfx.Rect{X: 17, Y: 31, Width: size, Height: size}
	paintActivity(&c, r, kind, design.AppIconAccent, reduced)
	c.EndFrame()
	if delay, pending := c.NextFrame(); pending != (!reduced && !systemReduced) || pending && delay != design.FrameInterval {
		t.Fatalf("%s: unexpected frame scheduling: delay=%v pending=%v", kind, delay, pending)
	}
	for _, rect := range c.Rectangles() {
		b := rect.Bounds
		if b.X < r.X || b.Y < r.Y || b.X+b.Width > r.X+size || b.Y+b.Height > r.Y+size {
			t.Fatalf("%s: rectangle %+v outside %+v", kind, b, r)
		}
	}
	for _, triangle := range c.Triangles() {
		for _, p := range triangle.Points {
			if p.X < r.X || p.Y < r.Y || p.X > r.X+size || p.Y > r.Y+size {
				t.Fatalf("%s: vertex %+v outside %+v", kind, p, r)
			}
		}
	}
	return &c
}

func TestActivityMotion(t *testing.T) {
	for _, size := range []float32{16, 32, 64} {
		frame := func(kind string, percent int) *gfx.Canvas {
			return activityFrame(t, kind, size, design.LEDPeriod*time.Duration(percent)/100, false, false)
		}
		// The three quads paint from bottom to top; compare their top vertices.
		start, first, last := frame("read", 0).Triangles(), frame("read", 17).Triangles(), frame("read", 75).Triangles()
		if len(start) != 6 || len(first) != 6 || len(last) != 6 || first[4].Points[0].Y <= start[4].Points[0].Y || first[2] != start[2] || first[0] != start[0] {
			t.Fatal("top sheet did not descend first")
		}
		if last[2].Points[0].Y <= first[2].Points[0].Y || last[0].Points[0].Y <= first[0].Points[0].Y {
			t.Fatal("lower sheets did not land")
		}

		top, bottom, back := frame("scan", 0).Rectangles(), frame("scan", 50).Rectangles(), frame("scan", 100).Rectangles()
		if len(top) != 6 || len(bottom) != 6 || !slices.Equal(top[:4], bottom[:4]) || bottom[5].Bounds.Y <= top[5].Bounds.Y || !slices.Equal(top, back) {
			t.Fatal("beam should sweep across four fixed rows and return")
		}

		open, joined := frame("link", 0), frame("link", 60)
		a, b := open.Rectangles(), joined.Rectangles()
		if len(a) < 4 || len(b) < 4 || b[1].Bounds.X <= a[1].Bounds.X || b[3].Bounds.X >= a[3].Bounds.X {
			t.Fatal("terminals did not move toward the center")
		}
		if len(joined.Triangles()) != 2 || len(open.Triangles()) != 2 || joined.Triangles()[0].Color.Alpha <= open.Triangles()[0].Color.Alpha {
			t.Fatal("center did not light up on contact")
		}
	}
}

func TestActivityReducedMotion(t *testing.T) {
	for _, kind := range []string{"read", "scan", "link"} {
		a := activityFrame(t, kind, 16, 0, true, false)
		b := activityFrame(t, kind, 16, design.LEDPeriod/2, false, true)
		if len(a.Rectangles())+len(a.Triangles()) == 0 || !slices.Equal(a.Rectangles(), b.Rectangles()) || !slices.Equal(a.Triangles(), b.Triangles()) {
			t.Fatalf("%s: both reduced motion settings should show the same static mark", kind)
		}
	}
}
