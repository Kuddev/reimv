package daemon

import (
	"context"
	"os"
	"testing"

	"github.com/Kuddev/sinapis/internal/vm"
)

type migrationProbe struct {
	guestProbe
	done chan struct{}
}

func (p migrationProbe) Shutdown(context.Context) error { close(p.done); return nil }

func TestFirstBootProcessOwnership(t *testing.T) {
	m := NewManager(t.TempDir())
	p := &process{record: vm.Record{Spec: vm.Spec{ID: "vm", Engine: "sinapis-ios"}, State: "starting"}, done: make(chan struct{}), channels: &nativeChannels{}}
	p.channels.probe = migrationProbe{done: p.done}
	m.active["vm"] = p
	manual, err := m.FirstBoot(t.Context(), "vm", false)
	if err != nil || manual.Stop != nil {
		t.Fatal("manual launch", err)
	}
	p.bootLog, err = os.Stat("first_boot_test.go")
	if err != nil {
		t.Fatal(err)
	}
	w, err := m.FirstBoot(t.Context(), "vm", false)
	if err != nil || w.Stop == nil {
		t.Fatal(err)
	}
	m.active["vm"] = &process{}
	if w.Stop(t.Context()) == nil {
		t.Fatal("stopped replacement")
	}
	m.active["vm"] = p
	p.control.Lock()
	if w.Stop(t.Context()) == nil {
		t.Fatal("overlapping control")
	}
	p.control.Unlock()
	if err := w.Stop(t.Context()); err != nil || p.recovering {
		t.Fatal(err)
	}
	if err := w.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
}
