package app

import (
	"testing"
	"time"

	"github.com/Kuddev/mujica-ui/gfx"
	"github.com/Kuddev/reimv/internal/uiapi"
)

func TestPopoutHiddenStopsUntilVisibleAndRestored(t *testing.T) {
	m, _ := displayModel()
	defer m.Close()
	pw := &popoutDeviceWindow{model: m, deviceID: m.selected}
	pw.init()
	cfg := pw.config("test", 400, 800)
	defer cfg.OnClosed()
	pending := 0
	old := &displayStream{id: m.selected, cancel: func() {}}
	pw.view.stream = old
	pw.view.frame = &uiapi.DisplayFrame{Frame: displayTestFrame(1)}
	pw.view.bitmap.Pix = pw.view.frame.Frame.BGRA
	pw.overviewFrame()
	old.publish(uiapi.DisplayUpdate{Frame: &uiapi.DisplayFrame{Release: func() { pending++ }}}, func() {})
	cfg.OnVisibility(false)
	cfg.OnWake()
	pw.syncStream()
	if !pw.view.hidden || pw.view.stream != nil || pending != 1 || pw.preview != nil || pw.view.frame == nil {
		t.Fatal("hidden popout must stop, drop pending work, and keep only the displayed lease")
	}
	old.publish(uiapi.DisplayUpdate{Frame: &uiapi.DisplayFrame{Release: func() { pending++ }}}, func() { t.Fatal("late update woke hidden window") })
	cfg.OnMinimize(true)
	cfg.OnVisibility(true)
	if pw.view.stream != nil || pending != 2 {
		t.Fatal("visible notification bypassed minimize or late lease leaked")
	}
	cfg.OnMinimize(false)
	restored := pw.view.stream
	cfg.OnVisibility(true)
	if restored == nil || pw.view.hidden || pw.view.stream != restored || pw.view.freshFrame {
		t.Fatal("restore must subscribe once and wait for a fresh frame")
	}
	unpainted := 0
	restored.publish(uiapi.DisplayUpdate{Frame: &uiapi.DisplayFrame{Frame: displayTestFrame(2), Release: func() { unpainted++ }}}, func() {})
	pw.drain()
	cfg.OnVisibility(false)
	if unpainted != 1 || len(pw.view.retired) != 1 || pw.view.frame != nil {
		t.Fatal("hide between drain and paint must keep only the canvas lease")
	}
}

func TestPopoutSwipeCoalescesCursorAndWheelPaint(t *testing.T) {
	m, _ := displayModel()
	defer m.Close()
	pw := &popoutDeviceWindow{model: m, deviceID: m.selected}
	pw.init()
	defer pw.close()
	v := &pw.view
	v.geometry.screen = gfx.Rect{Width: 200, Height: 400}
	v.frame = &uiapi.DisplayFrame{Frame: displayTestFrame(1)}
	v.stream = &displayStream{id: m.selected, input: newDisplayInputs(deviceInputQueue), cancel: func() {}}
	pointer := func(kind gfx.PointerEventKind, y float32) gfx.EventResult {
		return pw.pointer(gfx.PointerEvent{Kind: kind, X: 100, Y: y, Button: gfx.PointerButtonPrimary})
	}
	if !pointer(gfx.PointerDown, 350).Repaint || !v.input.touch {
		t.Fatal("missing touch begin")
	}
	for y := 349; y >= 100; y-- {
		if res := pointer(gfx.PointerMove, float32(y)); !res.Handled || res.Repaint {
			t.Fatalf("move forced synchronous paint or lost input: %+v", res)
		}
	}
	if !pw.cursorPending || v.cursor.Y != 100 || v.stream.input.count > 3 {
		t.Fatal("burst did not coalesce", v.stream.input.count)
	}
	pw.drain()
	if pw.cursorPending || !pointer(gfx.PointerUp, 100).Repaint || v.input.touch {
		t.Fatal("missing wake or touch end")
	}
	pw.now = time.Second
	e := gfx.ScrollEvent{X: 100, Y: 200, DeltaY: 1, Precise: true}
	if res := pw.scroll(e); !res.Handled || !res.Repaint {
		t.Fatal("first wheel packet did not start tick")
	}
	before := v.input.wheelTargetY
	if res := pw.scroll(e); !res.Handled || res.Repaint || v.input.wheelTargetY == before {
		t.Fatal("active wheel dropped input or requested another synchronous paint")
	}
}
