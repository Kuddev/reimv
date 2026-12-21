package app

import (
	"testing"
	"time"

	native "github.com/Kuddev/mujica-ui/app"
	"github.com/Kuddev/mujica-ui/gfx"
	"github.com/Kuddev/reimv/internal/design"
	"github.com/Kuddev/reimv/internal/uiapi"
)

func TestBootWaterRisesInsideLogo(t *testing.T) {
	base := sinapisBrandBitmap()
	previous := 0
	for _, dt := range []time.Duration{0, 10 * time.Second, 30 * time.Second, 90 * time.Second} {
		wave := bootWaterBitmap(dt)
		filled := 0
		for i := 0; i < len(base.Pix); i += 4 {
			if wave.Pix[i+3] != base.Pix[i+3] {
				t.Fatal("changed icon silhouette")
			}
			if wave.Pix[i] > 120 {
				filled++
			}
		}
		if filled <= previous {
			t.Fatalf("fill failed to rise at %v", dt)
		}
		previous = filled
	}
}

func TestOverviewSwitchesFromBootWaterToLiveDisplay(t *testing.T) {
	m, b := displayModel()
	defer m.Close()
	m.page = "detail"
	dev := m.currentDevice()
	dev.State = "stopped"
	m.SetWindowOpener(func(native.Config, *gfx.Canvas) (*native.Window, error) {
		t.Fatal("preview must not open a device window")
		return nil, nil
	})
	m.busy = true
	m.lastRequest = uiapi.Request{Action: "start", ID: dev.ID}
	d := driver(t, m, design.WindowWidth, design.WindowHeight)
	creationSettle(t, d)
	stage := m.stages[dev.ID+"-detail"]
	if delay, pending := m.canvas.NextFrame(); stage.state != "starting" || !pending || delay > design.BootSpinnerFrame {
		t.Fatalf("no immediate start feedback: state=%q next=%v pending=%t", stage.state, delay, pending)
	}
	dev.State, m.busy = "starting", false
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	select {
	case req := <-b.opened:
		if req.ID != dev.ID || req.Interactive || req.FPS > 5 {
			t.Fatalf("unexpected overview subscription %+v", req)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no display")
	}
	for i := uint64(1); i <= 2; i++ {
		f := displayTestFrame(i)
		f.BGRA[0] = byte(i)
		b.updates <- uiapi.DisplayUpdate{Frame: &uiapi.DisplayFrame{Frame: f}}
		pumpDisplay(t, d, func() bool { return m.deviceView.sequence == i })
		if len(stage.bitmap.Pix) == 0 || stage.bitmap.Pix[0] != byte(i) || &stage.bitmap.Pix[0] == &f.BGRA[0] {
			t.Fatal("expected fresh, owned thumbnail")
		}
		dev.State = "running"
	}
	creationSettle(t, d)
	if d.Transitioning() {
		t.Fatal("still animating after first frame")
	}
	dev.State = "stopped"
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	if m.deviceView.stream != nil || len(stage.bitmap.Pix) != 0 {
		t.Fatal("stopped screen kept live pixels")
	}
}
