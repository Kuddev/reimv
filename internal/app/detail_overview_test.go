package app

import (
	"bytes"
	"testing"
	"time"

	"github.com/Kuddev/reimv/internal/design"
	"github.com/Kuddev/reimv/internal/framebus"
	"github.com/Kuddev/reimv/internal/uiapi"
)

func TestPopoutOverviewFrameSamples(t *testing.T) {
	for _, tc := range []struct {
		name        string
		w, h, scale int
	}{
		{"unscaled", 7, 5, 1},
		{"landscape", 853, 11, 2},
		{"phone", 786, 1704, 2},
		{"exact group", 8, 854, 2},
		{"three trailing pixels", 21, 1707, 3},
		{"portrait", 1179, 2556, 3},
		{"narrow", 1, 2557, 4},
		{"larger step", 20, 2557, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &uiapi.Frame{Revision: 42, Width: tc.w, Height: tc.h, Stride: tc.w*4 + 7, Captured: time.Now()}
			// Padding is not pixel data; the last row need not include it.
			f.BGRA = make([]byte, f.Stride*(tc.h-1)+tc.w*4)
			for i := range f.BGRA {
				f.BGRA[i] = byte(i*37 + i/251)
			}
			var pw popoutDeviceWindow
			pw.view.frame = &uiapi.DisplayFrame{Frame: f}
			got := pw.overviewFrame()
			w, h := max(1, tc.w/tc.scale), max(1, tc.h/tc.scale)
			if got == nil || got.Width != w || got.Height != h || got.Stride != w*4 || len(got.BGRA) != w*h*4 || got.Captured != f.Captured {
				t.Fatal("invalid preview dimensions or capture time")
			}
			for y := range h {
				for x := range w {
					i, j := y*got.Stride+x*4, y*tc.scale*f.Stride+x*tc.scale*4
					if !bytes.Equal(got.BGRA[i:i+4], f.BGRA[j:j+4]) {
						t.Fatalf("wrong BGRA at (%d, %d)", x, y)
					}
				}
			}
		})
	}
}

func TestPopoutOverviewFrameCache(t *testing.T) {
	var pw popoutDeviceWindow
	if pw.overviewFrame() != nil {
		t.Fatal("preview without a lease")
	}
	f := &uiapi.Frame{Revision: 17, Width: 1, Height: 1, Stride: 4, BGRA: []byte{1, 2, 3, 4}}
	pw.view.frame = &uiapi.DisplayFrame{Frame: f, Release: func() { clear(f.BGRA) }}
	first := pw.overviewFrame()
	pw.previewAt = time.Now().Add(-design.DetailPreviewInterval)
	if pw.overviewFrame() != first {
		t.Fatal("unchanged revision was resampled")
	}
	pw.view.retireFrame()
	next := &uiapi.Frame{Revision: 18, Width: 1, Height: 1, Stride: 4, BGRA: []byte{5, 6, 7, 8}}
	pw.view.frame = &uiapi.DisplayFrame{Frame: next}
	pw.previewAt = time.Now()
	if pw.overviewFrame() != first {
		t.Fatal("new revision bypassed throttle")
	}
	pw.previewAt = time.Now().Add(-design.DetailPreviewInterval)
	if got := pw.overviewFrame(); got == first || !bytes.Equal(got.BGRA, next.BGRA) || !bytes.Equal(first.BGRA, []byte{1, 2, 3, 4}) {
		t.Fatal("preview lost its owned pixels across release or refresh")
	}
	next.BGRA = next.BGRA[:3]
	if pw.overviewFrame() != nil {
		t.Fatal("invalid input returned a cached preview")
	}
}

func TestPopoutOverviewFrameReconnect(t *testing.T) {
	m, _ := displayModel()
	defer m.Close()
	pw := &popoutDeviceWindow{model: m, deviceID: m.selected}
	defer pw.close()
	connect := func(blue byte) *uiapi.Frame {
		pw.syncStream()
		f := &uiapi.Frame{Revision: 1, Width: 1, Height: 1, Stride: 4, BGRA: []byte{blue, 2, 3, 255}}
		pw.view.stream.publish(uiapi.DisplayUpdate{Frame: &uiapi.DisplayFrame{Frame: f}}, func() {})
		pw.drain()
		return pw.overviewFrame()
	}
	first := connect(1)
	pw.stopStream()
	second := connect(9)
	if first.BGRA[0] != 1 || second.BGRA[0] != 9 || uint32(first.Revision) == uint32(second.Revision) {
		t.Fatal("reused stream revision left stale preview pixels or stage bitmap version")
	}
}

// Measure a live overview refresh separately from repainting a cached preview.
func BenchmarkPopoutOverviewFrame(b *testing.B) {
	b.Run("786x1704", func(b *testing.B) { benchmarkPopoutOverviewFrame(b, 786, 1704) })
	b.Run("1179x2556", func(b *testing.B) { benchmarkPopoutOverviewFrame(b, 1179, 2556) })
}

func benchmarkPopoutOverviewFrame(b *testing.B, w, h int) {
	stride, _, err := framebus.Layout(w, h)
	if err != nil {
		b.Fatal(err)
	}
	f := &uiapi.Frame{Revision: 1, Width: w, Height: h, Stride: stride, BGRA: make([]byte, stride*h)}
	for i := range f.BGRA {
		f.BGRA[i] = byte(i)
	}
	var pw popoutDeviceWindow
	pw.view.frame = &uiapi.DisplayFrame{Frame: f}
	pw.overviewFrame()
	b.Run("Refresh", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			f.Revision++
			pw.view.version++
			pw.previewAt = time.Time{}
			pw.overviewFrame()
		}
	})
	b.Run("Cached", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			pw.overviewFrame()
		}
	})
}

func TestOverviewSnapshotOnlyCopiesPresentedFrame(t *testing.T) {
	m, _ := displayModel()
	defer m.Close()
	v := &m.deviceView
	v.stream = &displayStream{id: m.selected, preview: true, cancel: func() {}}
	var released [4]int
	deliver := func(seq uint64) *uiapi.Frame {
		f := &uiapi.Frame{Revision: seq, Width: 1, Height: 1, Stride: 4, BGRA: []byte{byte(seq), 2, 3, 255}}
		v.stream.publish(uiapi.DisplayUpdate{Frame: &uiapi.DisplayFrame{Frame: f, Release: func() {
			released[seq]++
			clear(f.BGRA)
		}}}, func() {})
		m.drainDisplay()
		if v.frame.Frame != f || released[seq] != 0 {
			t.Fatal("copied or released before an overview requested the frame")
		}
		return f
	}
	deliver(1)
	second := deliver(2)
	if released[1] != 1 {
		t.Fatal("superseded preview lease retained")
	}
	got := v.overviewSnapshot()
	if got == second || got.BGRA[0] != 2 || released[2] != 1 || v.overviewSnapshot() != got || v.sequence != 2 {
		t.Fatal("overview must own one stable snapshot and preserve source sequencing")
	}
	stage := newStage()
	stage.bitmap.Pix = got.BGRA
	m.stages[m.selected+"-detail"] = stage
	deliver(3)
	m.minimizeDevice(true)
	if stage.bitmap.Pix != nil || v.frame != nil || released != [4]int{0, 1, 1, 1} || got.BGRA[0] != 2 {
		t.Fatal("hidden overview retained a frame or damaged canvas pixels", released)
	}
}
