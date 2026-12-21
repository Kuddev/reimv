package app

import (
	"context"
	"errors"
	"testing"
	"time"

	native "github.com/Kuddev/mujica-ui/app"
	"github.com/Kuddev/mujica-ui/gfx"
	"github.com/Kuddev/reimv/internal/design"
	"github.com/Kuddev/reimv/internal/uiapi"
)

type powerBackend struct {
	immediateBackend
	requests chan uiapi.Request
	results  chan uiapi.Event
}

func (b *powerBackend) Run(ctx context.Context, r uiapi.Request, _ func(uiapi.Event)) (uiapi.Event, error) {
	b.requests <- r
	select {
	case e := <-b.results:
		return e, e.Err
	case <-ctx.Done():
		return uiapi.Event{}, ctx.Err()
	}
}

func powerFixture(t *testing.T, state string) (*popoutDeviceWindow, native.Config, *powerBackend) {
	t.Helper()
	m := configured(2)
	t.Cleanup(m.Close)
	b := &powerBackend{requests: make(chan uiapi.Request, 4), results: make(chan uiapi.Event, 1)}
	m.backend, m.selected = b, "device-1"
	m.state.Devices[0].State = state
	m.state.Devices[0].Capabilities["start"] = uiapi.Capability{}
	pw := &popoutDeviceWindow{model: m, deviceID: "device-0", theme: m.theme}
	pw.init()
	m.popouts = map[string]*popoutDeviceWindow{pw.deviceID: pw}
	return pw, pw.config("Phone", design.PopoutMinWidth, design.PopoutMinHeight), b
}

func (b *powerBackend) complete(t *testing.T, pw *popoutDeviceWindow, action string, result uiapi.Event) {
	t.Helper()
	select {
	case r := <-b.requests:
		if r.Action != action || (action != "settings" && r.ID != pw.deviceID) {
			t.Fatalf("wrong request: %+v", r)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("missing %s request", action)
	}
	b.results <- result
	select {
	case msg := <-pw.model.inbox:
		pw.model.accept(msg)
	case <-time.After(2 * time.Second):
		t.Fatal("missing completion")
	}
}

func powerSnapshot(state string) uiapi.Event {
	s := fixture(2)
	s.Devices[0].State = state
	return uiapi.Event{Snapshot: &s}
}

func TestPopoutPowerNativeCloseCancel(t *testing.T) {
	for _, state := range []string{"running", "starting", "paused"} {
		t.Run(state, func(t *testing.T) {
			pw, cfg, _ := powerFixture(t, state)
			d, err := native.NewDriver(cfg, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			allowed := 0
			pw.menuOpen, pw.view.focused = true, true
			cfg.OnCloseRequest(func() { allowed++ })
			if !pw.power.open || pw.menuOpen || pw.view.focused || allowed != 0 {
				t.Fatal("active device close not intercepted")
			}
			if err := d.Advance(time.Second); err != nil {
				t.Fatal(err)
			}
			click(t, d, "取消")
			if pw.power.open || pw.power.allow != nil {
				t.Fatal("cancel left a pending close")
			}
			if err := d.Key(gfx.KeyF4, gfx.ModifierAlt); err != nil || !pw.power.open {
				t.Fatal("Alt+F4 bypassed confirmation", err)
			}
			if err := d.Key(gfx.KeyEscape, 0); err != nil || pw.power.open || allowed != 0 || pw.model.operation != 0 {
				t.Fatal("escape did not cancel safely", err)
			}
			pw.device().State = "stopped"
			cfg.OnCloseRequest(func() { allowed++ })
			if allowed != 1 || pw.power.open {
				t.Fatal("stopped device should close normally")
			}
		})
	}
}

func TestPopoutPowerShutdownRetry(t *testing.T) {
	pw, cfg, b := powerFixture(t, "running")
	pw.model.settings.Language = "en"
	d, err := native.NewDriver(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	allowed := 0
	cfg.OnCloseRequest(func() { allowed++ })
	if err := d.Advance(time.Second); err != nil {
		t.Fatal(err)
	}
	click(t, d, "Shut down")
	pw.confirmPower(true)
	cfg.OnCloseRequest(func() { t.Fatal("duplicate close request superseded the original") })
	pw.model.accept(message{operation: pw.model.operation, observation: true, event: uiapi.Event{Finished: true}})
	pw.model.accept(message{operation: pw.model.operation, event: uiapi.Event{Stage: "stopping"}})
	if pw.power.operation != 1 || allowed != 0 {
		t.Fatal("unexpected early completion or duplicate operation")
	}
	b.complete(t, pw, "stop", uiapi.Event{Err: errors.New("stop failed")})
	if allowed != 0 || !pw.power.open || pw.power.err != "stop failed" || pw.power.operation != 0 {
		t.Fatal("stop error did not leave a retryable dialog")
	}
	if err := d.Advance(time.Second); err != nil {
		t.Fatal(err)
	}
	click(t, d, "Shut down")
	b.complete(t, pw, "stop", powerSnapshot("stopped"))
	if allowed != 1 || pw.power.open || pw.model.selected != "device-1" || pw.model.busy {
		t.Fatal("confirmed stop did not close only the right window")
	}
}

func TestPopoutPowerRestart(t *testing.T) {
	for _, direct := range []bool{false, true} {
		pw, cfg, b := powerFixture(t, "paused")
		pw.device().Capabilities["restart"] = uiapi.Capability{Available: direct}
		pw.view.err = "disconnected"
		cfg.OnCloseRequest(func() { t.Fatal("restart closed the window") })
		d, err := native.NewDriver(cfg, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		if err := d.Advance(time.Second); err != nil {
			t.Fatal(err)
		}
		click(t, d, "重启")
		if direct {
			b.complete(t, pw, "restart", powerSnapshot("running"))
		} else {
			pw.model.pendingSettings = &pw.model.settings
			b.complete(t, pw, "stop", powerSnapshot("stopped"))
			cfg.OnCloseRequest(func() { t.Fatal("closed between stop and start") })
			if pw.model.deviceView.autoOpen != "" || pw.power.operation == 0 {
				t.Fatal("start should stay bound to the same popout")
			}
			b.complete(t, pw, "start", powerSnapshot("starting"))
			b.complete(t, pw, "settings", uiapi.Event{})
		}
		if pw.power.open || pw.view.err != "" || pw.closed || pw.model.busy || pw.model.selected != "device-1" {
			t.Fatal("restart should keep the existing window and permit reconnection")
		}
	}
}

func TestPopoutPowerRestartRequiresConfirmation(t *testing.T) {
	for _, tc := range []string{"error", "missing", "wrong-device", "running", "stale", "start-unavailable", "start-failed"} {
		t.Run(tc, func(t *testing.T) {
			pw, _, b := powerFixture(t, "running")
			pw.requestPower()
			pw.confirmPower(true)
			e := powerSnapshot("stopped")
			switch tc {
			case "error":
				e.Err = errors.New("stop failed")
			case "missing":
				e.Snapshot = nil
			case "wrong-device":
				e.Snapshot.Devices = e.Snapshot.Devices[1:]
			case "running":
				e.Snapshot.Devices[0].State = "running"
			case "stale":
				pw.model.state.Revision = 5
			case "start-unavailable":
				e.Snapshot.Devices[0].Capabilities["start"] = uiapi.Capability{}
			}
			b.complete(t, pw, "stop", e)
			if tc == "start-failed" {
				b.complete(t, pw, "start", uiapi.Event{Err: errors.New("not started")})
			} else if pw.model.operation != 1 {
				t.Fatal("unexpected start")
			}
			if pw.closed || !pw.power.open || pw.power.err == "" || pw.power.operation != 0 || pw.model.busy {
				t.Fatal("invalid restart result reported as success")
			}
		})
	}
}

func TestPopoutPowerNoUnsafeFallback(t *testing.T) {
	pw, _, _ := powerFixture(t, "starting")
	pw.requestPower()
	pw.model.busy = true
	pw.confirmPower(false)
	pw.model.busy = false
	pw.device().Capabilities["start"] = uiapi.Capability{Reason: "missing runtime"}
	pw.confirmPower(true)
	delete(pw.device().Capabilities, "start")
	pw.confirmPower(true)
	delete(pw.device().Capabilities, "stop")
	pw.device().Capabilities["force-stop"] = uiapi.Capability{Available: true}
	pw.confirmPower(false)
	if pw.model.operation != 0 || pw.power.operation != 0 || !pw.power.open {
		t.Fatal("busy, unavailable, or unsafe power action reached the backend")
	}
}
