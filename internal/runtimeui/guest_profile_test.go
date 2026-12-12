package runtimeui

import (
	"testing"

	"github.com/Kuddev/sinapis/internal/vm"
)

func TestAgentReadyDoesNotAdvertiseIOSOnMacOS(t *testing.T) {
	r := vm.Record{Spec: vm.Spec{System: "macos", Engine: "sinapis-ios", Directory: t.TempDir(), Runtime: t.TempDir(), Endpoint: "vsock://3:1339"}, State: "running", GuestReady: true}
	if d := device(r, true); d.Endpoint != "" || d.Capabilities["app.install"].Available {
		t.Fatal(d)
	}
	r.System = ""
	if d := device(r, true); d.Endpoint != r.Endpoint || !d.Capabilities["app.install"].Available {
		t.Fatal(d)
	}
}
