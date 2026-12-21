package app

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/Kuddev/reimv/internal/design"
	"github.com/Kuddev/reimv/internal/uiapi"
)

func TestInstallTransferMeasuredWindow(t *testing.T) {
	task := uiapi.Task{ID: "runtime:one", State: "running", Steps: []uiapi.Step{{State: "running", Total: 1000}}}
	s := &task.Steps[0]
	var tr installTransfer
	for i := 0; i <= 20; i++ {
		s.Bytes, s.Rate, s.ETA = int64(i*25), 100, time.Second
		if i == 8 {
			s.Rate = 100000
		}
		rate, eta := tr.observe(&task, 0, time.Duration(i)*installRateSample)
		if i >= 4 && (rate != 100 || eta != time.Duration(1000-s.Bytes)*time.Second/100) {
			t.Fatalf("sample %d: %v, %s", i, rate, eta)
		}
	}
	// Neither a repaint nor a repeated rate renews a frozen counter.
	for _, now := range []time.Duration{6 * time.Second, 7 * time.Second, 8 * time.Second} {
		rate, eta := tr.observe(&task, 0, now)
		if now == 8*time.Second && (rate != 0 || eta != 0) {
			t.Fatalf("stale transfer: %v, %s", rate, eta)
		}
	}
}

func TestInstallTransferNativeAndReset(t *testing.T) {
	task := uiapi.Task{ID: "one", State: "running", Steps: []uiapi.Step{{ID: "a", State: "running", Total: 1000, Rate: 100}}}
	s := &task.Steps[0]
	var tr installTransfer
	check := func(second int, want float64, remaining time.Duration) {
		t.Helper()
		rate, eta := tr.observe(&task, 0, time.Duration(second)*time.Second)
		if rate != want || eta != remaining {
			t.Fatalf("at %ds: got %v, %s; want %v, %s", second, rate, eta, want, remaining)
		}
	}
	check(0, 100, 10*time.Second)
	s.Bytes, s.Rate, s.ETA = 100, 120, 8*time.Second
	check(1, 120, 8*time.Second) // Do not average a valid native estimate again.
	s.Bytes, s.Rate, s.ETA = 200, 9000, time.Millisecond
	check(2, 100, 8*time.Second)
	s.Bytes, s.Rate, s.ETA = 300, math.NaN(), 0
	check(3, 100, 7*time.Second)
	task.State = "paused"
	check(4, 0, 0)
	task.State, s.Rate = "running", 100
	check(5, 0, 0)
	s.Bytes, task.ETA = 400, time.Minute
	check(6, 100, time.Minute)
	s.Bytes, task.ETA = 50, 0
	check(7, 0, 0) // Retry with a rolled-back byte counter.
	s.ID, s.Bytes, s.Rate = "b", 200, math.Inf(1)
	check(8, 0, 0)
	task.ID, s.Bytes = "two", 300
	check(9, 0, 0)
	s.Bytes, s.Rate = 1000, 100
	check(10, 0, 0)
	task.State, s.Bytes = "completed", 400
	check(11, 0, 0)
}

func TestInstallTransferExpiresWithReducedMotion(t *testing.T) {
	m := configured(1)
	m.page, m.settings.ReduceMotion = "tasks", true
	d := driver(t, m, design.MinWidth, design.MinHeight)
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	visible := func() bool {
		for _, label := range d.Snapshot().Labels {
			if strings.Contains(label.Value, "/s") || strings.Contains(label.Value, m.formatStepETA(m.state.Tasks[0].Steps[1].ETA)) {
				return true
			}
		}
		return false
	}
	if !visible() {
		t.Fatal("missing initial transfer label")
	}
	if err := d.Advance(installRateWindow + time.Second); err != nil {
		t.Fatal(err)
	}
	if visible() {
		t.Fatal("stale transfer label")
	}
}
