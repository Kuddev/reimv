package app

import (
	"context"
	"errors"
	"testing"
	"time"

	native "github.com/Kuddev/mujica-ui/app"
	"github.com/Kuddev/mujica-ui/gfx"
	"github.com/Kuddev/reimv/internal/uiapi"
)

type exitRecorder struct {
	immediateBackend
	state    uiapi.Snapshot
	requests chan uiapi.Request
	fail     bool
}

func (b *exitRecorder) Run(_ context.Context, req uiapi.Request, _ func(uiapi.Event)) (uiapi.Event, error) {
	b.requests <- req
	if b.fail {
		return uiapi.Event{}, errors.New("shutdown failed")
	}
	s := b.state
	s.Devices = append([]uiapi.Device(nil), s.Devices...)
	for i := range s.Devices {
		if s.Devices[i].ID == req.ID {
			s.Devices[i].State = "stopped"
		}
	}
	b.state = s
	return uiapi.Event{Snapshot: &s}, nil
}

func TestCloseManagerWithActiveDevices(t *testing.T) {
	for _, mode := range []string{"exit", "tray", "failure"} {
		t.Run(mode, func(t *testing.T) {
			m := configured(3)
			defer m.Close()
			m.state.Tasks = nil
			m.state.Devices[0].State = "running"
			m.state.Devices[2].State = "starting"
			if mode == "tray" {
				m.settings.CloseBehavior = "tray"
			}
			backend := &exitRecorder{state: m.state, requests: make(chan uiapi.Request, 4), fail: mode == "failure"}
			m.backend, m.loadStarted = backend, true
			cfg := m.Config()
			d, err := native.NewDriver(cfg, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			closed := 0
			request := func() {
				cfg.OnCloseRequest(func() { closed++ })
				if err := d.Advance(time.Second); err != nil {
					t.Fatal(err)
				}
			}
			request()
			request()
			click(t, d, "取消")
			if closed != 0 || m.exit.open || len(backend.requests) != 0 {
				t.Fatal("cancel sent a stop or closed manager")
			}
			request()
			if mode == "tray" {
				click(t, d, "退出")
				if closed != 1 || len(backend.requests) != 0 {
					t.Fatal("background mode must keep devices running")
				}
				return
			}
			click(t, d, "关闭所有设备并退出")
			pumpDisplay(t, d, func() bool { return !m.exit.open })
			if mode == "failure" {
				if closed != 0 || !m.failed || len(backend.requests) != 1 {
					t.Fatal("failed stop must not close or keep stopping devices")
				}
				return
			}
			if closed != 1 || len(backend.requests) != 2 {
				t.Fatalf("closed=%d requests=%d", closed, len(backend.requests))
			}
			for _, id := range []string{"device-0", "device-2"} {
				req := <-backend.requests
				if req.ID != id || req.Action != "stop" || req.Force {
					t.Fatalf("wrong shutdown: %+v", req)
				}
			}
		})
	}
}

func TestCloseDuringCreationCanCancel(t *testing.T) {
	m := v2Scenario("wizard-config", "light")
	m.state.Tasks = nil
	cfg := m.Config()
	d, err := native.NewDriver(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.Advance(time.Second); err != nil {
		t.Fatal(err)
	}
	closed := false
	cfg.OnCloseRequest(func() { closed = true })
	if err := d.Advance(time.Second); err != nil {
		t.Fatal(err)
	}
	if _, ok := a11yHighestHit(d.Snapshot(), "退出"); !ok {
		t.Fatal("missing close warning")
	}
	if err := d.Key(gfx.KeyEscape, 0); err != nil {
		t.Fatal(err)
	}
	if err := d.Advance(time.Second); err != nil {
		t.Fatal(err)
	}
	if closed || m.exit.open || !m.form.Open || m.form.Step != 1 {
		t.Fatal("Escape did not preserve the creation form")
	}
}
