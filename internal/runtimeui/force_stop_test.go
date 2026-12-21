package runtimeui

import (
	"context"
	"testing"

	"github.com/Kuddev/reimv/internal/uiapi"
	"github.com/Kuddev/reimv/internal/vm"
)

type forceStopProbe struct {
	fakeController
	eligible bool
	id       string
	force    bool
}

func (c *forceStopProbe) CanForceStop(id string) bool { return id == "phone" && c.eligible }
func (c *forceStopProbe) ForceStop(_ context.Context, id string, force bool) (vm.Record, error) {
	c.id, c.force = id, force
	return vm.Record{Spec: vm.Spec{ID: id, Engine: uiapi.NativeIOSEngine}, State: "stopped"}, nil
}

func TestForceStopCapabilityAndDispatch(t *testing.T) {
	b := testBackend(t)
	c := &forceStopProbe{}
	b.Controller = c
	for _, tc := range []struct {
		state, system  string
		eligible, want bool
	}{
		{"stopping", "ios", false, false},
		{"stopping", "macos", true, false},
		{"running", "ios", true, false},
		{"stopping", "ios", true, true},
	} {
		c.eligible = tc.eligible
		b.setRecords([]vm.Record{{Spec: vm.Spec{ID: "phone", Engine: uiapi.NativeIOSEngine, System: tc.system}, State: tc.state}})
		snapshot, err := b.Load(t.Context())
		if err != nil || len(snapshot.Devices) != 1 {
			t.Fatal(snapshot, err)
		}
		cap, ok := snapshot.Devices[0].Capabilities["force-stop"]
		if ok != tc.want || cap.Available != tc.want {
			t.Fatal(tc, cap)
		}
	}
	for _, r := range []uiapi.Request{{Action: "force-stop", ID: "phone"}, {Action: "force-stop", Force: true}, {Action: "stop", ID: "phone", Force: true}} {
		if _, err := b.Run(t.Context(), r, nil); err == nil || c.id != "" || c.force || len(c.calls) != 0 {
			t.Fatal("unconfirmed dispatch", r, err)
		}
	}
	event, err := b.Run(t.Context(), uiapi.Request{Action: "force-stop", ID: "phone", Force: true}, nil)
	if err != nil || c.id != "phone" || !c.force || event.Snapshot == nil || event.Snapshot.Devices[0].State != "stopped" {
		t.Fatal(event, err)
	}
}
