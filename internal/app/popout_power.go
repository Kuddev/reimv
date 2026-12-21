package app

import (
	"errors"

	native "github.com/Kuddev/mujica-ui/app"
	"github.com/Kuddev/mujica-ui/gfx"
	"github.com/Kuddev/mujica-ui/ui"
	"github.com/Kuddev/reimv/internal/design"
	"github.com/Kuddev/reimv/internal/uiapi"
)

type popoutPower struct {
	open, restart bool
	operation     uint64
	allow         func()
	err           string
}

func (pw *popoutDeviceWindow) bindPower(cfg *native.Config) {
	cfg.OnCloseRequest = func(allow func()) {
		if pw.power.operation != 0 {
			return
		}
		if d := pw.device(); pw.closed || d == nil || !isActiveDeviceState(d.State) {
			allow()
			return
		}
		pw.requestPower()
		if pw.power.allow == nil {
			pw.power.allow = allow
		}
	}
	key := cfg.OnKey
	cfg.OnKey = func(e gfx.KeyEvent) gfx.EventResult {
		// Windows may deliver Alt+F4 as a normalized key instead of WM_CLOSE.
		if e.Key == gfx.KeyF4 && e.Modifiers&gfx.ModifierAlt != 0 {
			if !e.Release && !e.Repeat {
				cfg.OnCloseRequest(pw.window.Close)
			}
			return gfx.EventResult{Handled: true, Repaint: true}
		}
		if pw.power.open && e.Key == gfx.KeyEscape {
			if !e.Release && pw.power.operation == 0 {
				pw.power = popoutPower{}
			}
			return gfx.EventResult{Handled: true, Repaint: true}
		}
		return key(e)
	}
}

func (pw *popoutDeviceWindow) requestPower() {
	d := pw.device()
	if pw.closed || pw.power.open || d == nil || (!isActiveDeviceState(d.State) && !canForceStopDevice(d)) {
		return
	}
	pw.menuOpen = false
	pw.view.releaseFocus()
	pw.power = popoutPower{open: true}
	pw.wake()
}

func (pw *popoutDeviceWindow) powerAction(restart bool) string {
	d := pw.device()
	if pw.closed || !pw.power.open || pw.power.operation != 0 || d == nil || !isActiveDeviceState(d.State) ||
		pw.model.busy || pw.model.loading || pw.model.backend == nil {
		return ""
	}
	if restart {
		if d.Capabilities["restart"].Available {
			return "restart"
		}
		// runtimeui gates start by state. A missing capability or an explicit
		// engine restriction, unlike the running-state gate, rules out restart.
		if start, ok := d.Capabilities["start"]; !ok || (!start.Available && start.Reason != "") {
			return ""
		}
	}
	if d.Capabilities["stop"].Available {
		return "stop"
	}
	return ""
}

func (pw *popoutDeviceWindow) confirmPower(restart bool) {
	if action := pw.powerAction(restart); action != "" {
		pw.power.restart, pw.power.err = restart, ""
		pw.runPower(action)
	}
}

func (pw *popoutDeviceWindow) runPower(action string) {
	m := pw.model
	m.run(uiapi.Request{Action: action, ID: pw.deviceID, Force: action == "force-stop"})
	pw.power.operation = m.operation
	if action == "start" {
		// This window already owns the display; don't auto-open a second view.
		m.deviceView.autoOpen = ""
	}
	pw.wake()
}

// Validate only the final foreground result for this window, before the model
// applies a snapshot or announces success. Progress and observations never close it.
func (m *Model) popoutPowerResult(msg *message) *popoutDeviceWindow {
	e := &msg.event
	if msg.observation || !e.Finished || msg.operation == 0 {
		return nil
	}
	pw := m.popouts[m.lastRequest.ID]
	if pw == nil || pw.closed || pw.power.operation != msg.operation {
		return nil
	}
	if e.Err != nil {
		return pw
	}
	if e.Snapshot != nil && e.Snapshot.Revision >= m.state.Revision {
		for _, d := range e.Snapshot.Devices {
			if d.ID != pw.deviceID {
				continue
			}
			stopped := (m.lastRequest.Action == "stop" || m.lastRequest.Action == "force-stop") && d.State == "stopped"
			started := (m.lastRequest.Action == "start" || m.lastRequest.Action == "restart") && (d.State == "starting" || d.State == "running")
			if stopped || started {
				return pw
			}
			break
		}
	}
	e.Err = errors.New(m.tr("未确认设备电源状态，请刷新后重试。"))
	return pw
}

func (pw *popoutDeviceWindow) finishPower(err error) {
	pw.power.operation = 0
	if err != nil {
		pw.power.err = err.Error()
		pw.wake()
		return
	}
	if !pw.power.restart {
		allow := pw.power.allow
		pw.power = popoutPower{}
		if allow != nil {
			allow()
		} else {
			pw.window.Close()
		}
		return
	}
	pw.frozen = false
	pw.stopStream()
	pw.view.retireFrame()
	pw.view.err = ""
	if pw.model.lastRequest.Action == "stop" {
		if d := pw.device(); d != nil && d.Capabilities["start"].Available {
			pw.runPower("start")
			return
		}
		pw.power.err = pw.model.tr("设备已停止，暂时无法重新启动。")
	} else {
		pw.power = popoutPower{}
		pw.syncStream()
	}
	pw.wake()
}

func (pw *popoutDeviceWindow) renderPower(c ui.C) {
	p, m := &pw.power, pw.model
	if !p.open {
		return
	}
	pending := p.operation != 0
	force := !pending && canForceStopDevice(pw.device())
	dismissed := ui.ModalWith(c, &p.open, m.tr("电源选项"), ui.ModalSpec{NoClose: true}, func() {
		ui.Column(c).FillWidth().Gap(design.S8).Children(func() {
			if d := pw.device(); d != nil {
				ui.Text(c, d.Name).FillWidth().Bold().Ellipsis()
			}
			switch {
			case pending && p.restart:
				ui.Text(c, m.tr("正在重启设备"))
			case pending:
				ui.Text(c, m.tr("正在关闭设备"))
			case m.busy || m.loading:
				ui.Wrap(c, m.tr("请等待当前操作完成。")).FillWidth()
				c.Canvas().RequestFrameIn(design.Normal)
			case force:
				ui.Wrap(c, m.forceStopWarning(pw.device())).FillWidth()
			case p.err != "":
				ui.Scroll(c).FillWidth().MaxHeight(design.DropHeight).Children(func() {
					ui.Wrap(c, p.err).FillWidth().Color(m.palette.Error)
				})
			default:
				ui.Wrap(c, m.tr("关机将关闭此窗口，重启将保留窗口。")).FillWidth()
			}
		})
	}, func() {
		if ui.Button(c, m.tr("取消")).Ghost().Small().Disabled(pending).Clicked() {
			c.After(func() { pw.power = popoutPower{} })
		}
		if force {
			if ui.Button(c, m.tr("强制关机")).Destructive().Small().Disabled(m.busy || m.loading || m.backend == nil).Clicked() {
				c.After(func() {
					if canForceStopDevice(pw.device()) && !m.busy {
						p.restart = false
						pw.runPower("force-stop")
					}
				})
			}
			return
		}
		if ui.Button(c, m.tr("重启")).Outline().Small().Disabled(pw.powerAction(true) == "").Clicked() {
			c.After(func() { pw.confirmPower(true) })
		}
		if ui.Button(c, m.tr("关机")).Solid().Small().Disabled(pw.powerAction(false) == "").Clicked() {
			c.After(func() { pw.confirmPower(false) })
		}
	})
	if dismissed {
		if pending {
			p.open = true
		} else {
			pw.power = popoutPower{}
		}
	}
}
