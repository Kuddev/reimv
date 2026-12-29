package app

import (
	"strings"
	"testing"
	"time"

	native "github.com/Kuddev/mujica-ui/app"
	"github.com/Kuddev/mujica-ui/gfx"
	"github.com/Kuddev/reimv/internal/design"
	"github.com/Kuddev/reimv/internal/uiapi"
)

// Memoized controls must invalidate without a new device pointer, while the
// screen always receives the newest frame, never a retained bitmap replay.
func TestPopoutLiveFrameKeepsControlsCurrent(t *testing.T) {
	pw, driver, backend := railDriver(t, design.PopoutDefaultHeight)
	d := pw.device()
	d.DisplayHz = 60
	var released int
	for seq := uint64(1); seq <= 6; seq++ {
		f := displayTestFrame(seq)
		backend.updates <- uiapi.DisplayUpdate{Frame: &uiapi.DisplayFrame{Frame: f, Release: func() { released++ }}}
		pumpDisplay(t, driver, func() bool { return pw.view.sequence == seq })
		if len(pw.view.bitmap.Pix) == 0 || &pw.view.bitmap.Pix[0] != &f.BGRA[0] || released != int(seq-1) {
			t.Fatalf("stale bitmap or lease after frame %d: released=%d", seq, released)
		}
	}
	check := func(label string, disabled bool, hint string) {
		t.Helper()
		if err := driver.Paint(); err != nil {
			t.Fatal(err)
		}
		h, ok := a11yHighestHit(driver.Snapshot(), label)
		if !ok || h.Disabled != disabled || !strings.Contains(h.Hint, hint) {
			t.Fatalf("stale tool %q: %+v", label, h)
		}
	}
	check("音量 +", true, "Volume not supported")
	d.Capabilities["button.volume_up"] = uiapi.Capability{Available: true}
	check("音量 +", false, "Ctrl")
	d.Capabilities["button.home"] = uiapi.Capability{Reason: "offline"}
	check("主屏幕", true, "offline")
	pw.model.busy = true
	check("快捷快照", true, "请等待")
	pw.model.busy = false
	check("快捷快照", false, "")
	d.DisplayHz = 120
	if text, _, _ := pw.statusBadge(d, pw.model.palette); text != "120 Hz" {
		t.Fatal(text)
	}
	if err := driver.Resize(design.PopoutMinWidth, design.PopoutMinHeight); err != nil {
		t.Fatal(err)
	}
	if _, ok := a11yHighestHit(driver.Snapshot(), "快捷快照"); ok {
		t.Fatal("compact window retained desktop controls")
	}
	click(t, driver, "更多")
	check("快捷快照", false, "")
}

// The actual popout paint path with rotating full-resolution BGRA leases.
// No guest, RPC, GPU upload or Present is included in this window-thread cost.
func BenchmarkPopoutLiveFrame(b *testing.B) {
	for _, tc := range []struct {
		name   string
		height int
		drag   bool
	}{{"Live", design.PopoutDefaultHeight, false}, {"Drag", design.PopoutDefaultHeight, true}, {"Compact", design.PopoutMinHeight, true}} {
		b.Run(tc.name, func(b *testing.B) {
			m, _ := displayModel()
			defer m.Close()
			d := &m.state.Devices[0]
			d.DisplayHz = 60
			pw := &popoutDeviceWindow{model: m, deviceID: d.ID, theme: m.theme}
			pw.init()
			pw.view.stream = &displayStream{id: d.ID, input: newDisplayInputs(deviceInputQueue), cancel: func() {}}
			driver, err := native.NewDriver(pw.config("Test phone", design.PopoutMinWidth, tc.height), &pw.canvas)
			if err != nil {
				b.Fatal(err)
			}
			defer driver.Close()
			var frames [3]uiapi.DisplayFrame
			for i := range frames {
				frames[i].Frame = &uiapi.Frame{Width: 786, Height: 1704, Stride: 3144, BGRA: make([]byte, 3144*1704)}
				frames[i].Release = func() {}
			}
			pw.view.pointerInside, pw.view.input.touch = tc.drag, tc.drag
			paint := func() {
				seq := pw.view.sequence + 1
				f := &frames[seq%3]
				f.Frame.Revision = seq
				pw.view.cursor = gfx.Point{X: 100, Y: 100 + float32(seq%240)}
				pw.view.stream.publish(uiapi.DisplayUpdate{Frame: f}, func() {})
				pw.drain()
				if err := driver.Paint(); err != nil {
					b.Fatal(err)
				}
			}
			for range 6 {
				paint()
				if err := driver.Advance(time.Second); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportAllocs()
			for b.Loop() {
				paint()
			}
		})
	}
}
