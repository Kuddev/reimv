package app

import (
	"testing"
	"time"

	"github.com/Kuddev/reimv/internal/uiapi"
)

func TestForceStopNeedsTimeoutAndConfirmation(t *testing.T) {
	m := configured(1)
	defer m.Close()
	m.page, m.selected = "detail", "device-0"
	v := &m.state.Devices[0]
	v.Engine, v.State = uiapi.NativeIOSEngine, "stopping"
	backend := requestRecorder{requests: make(chan uiapi.Request, 2)}
	m.backend, m.loadStarted = backend, true
	d := driver(t, m, 1280, 820)
	creationSettle(t, d)
	if _, ok := a11yHighestHit(d.Snapshot(), "强制关机"); ok {
		t.Fatal("no timeout yet")
	}
	v.Capabilities["force-stop"] = uiapi.Capability{Available: true}
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	creationSettle(t, d)
	click(t, d, "强制关机")
	creationSettle(t, d)
	click(t, d, "继续等待")
	creationSettle(t, d)
	if m.forceStopOpen || m.operation != 0 {
		t.Fatal("dismissal must not send any request")
	}
	click(t, d, "强制关机")
	creationSettle(t, d)
	click(t, d, "强制关机")
	select {
	case req := <-backend.requests:
		if req.Action != "force-stop" || req.ID != v.ID || !req.Force {
			t.Fatalf("incorrect request: %+v", req)
		}
	case <-time.After(time.Second):
		t.Fatal("missing confirmed request")
	}
}
