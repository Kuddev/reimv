package app

import (
	"fmt"

	"github.com/Kuddev/mujica-ui/ui"
	"github.com/Kuddev/reimv/internal/design"
	"github.com/Kuddev/reimv/internal/uiapi"
)

// The native close callback is the only permission to close. Dismissing a
// dialog, including with Esc, drops that permission and never sends a stop.
type exitPrompt struct {
	open      bool
	allow     func()
	stopping  uint64
	remaining []string
}

func (m *Model) exitDevices() []string {
	var ids []string
	for _, d := range m.state.Devices {
		if isActiveDeviceState(d.State) && releasedSystem(d.System) {
			ids = append(ids, d.ID)
		}
	}
	return ids
}

func (m *Model) creatingDevice() bool {
	if m.form.Open || m.activeTasks() != 0 {
		return true
	}
	for _, op := range m.bgOps {
		if op.action == "provision" {
			return true
		}
	}
	return false
}

func (m *Model) requestExit(allow func()) {
	if m.exit.open {
		return
	}
	if len(m.exitDevices()) == 0 && !m.creatingDevice() && !m.installation.active && !(m.busy && isStartAction(m.lastRequest.Action)) {
		allow()
		return
	}
	m.deviceView.releaseFocus()
	m.exit = exitPrompt{open: true, allow: allow}
	m.invalidator.Invalidate()
}

func (m *Model) exitDialog(c ui.C) {
	if !m.exit.open {
		return
	}
	ids := m.exitDevices()
	stop := len(ids) > 0 && m.settings.CloseBehavior != "tray"
	label := m.tr("退出")
	if stop {
		label = m.tr("关闭所有设备并退出")
	}
	dismissed := ui.ModalWith(c, &m.exit.open, m.tr("退出 ReimV？"), ui.ModalSpec{Width: design.SheetWidth}, func() {
		if m.exit.stopping != 0 {
			ui.Text(c, m.tr("正在关机"))
			return
		}
		if len(ids) > 0 {
			text := fmt.Sprintf(m.tr("有 %d 台设备正在运行，请先保存工作。"), len(ids))
			if !stop {
				text = m.tr("退出后，设备会继续在后台运行。")
			}
			ui.Wrap(c, text).FillWidth()
		}
		if m.creatingDevice() || m.installation.active || m.busy && isStartAction(m.lastRequest.Action) {
			ui.Wrap(c, m.tr("创建或安装尚未完成，退出可能中断当前操作。")).FillWidth().Color(m.palette.Secondary)
		}
	}, func() {
		if ui.Button(c, m.tr("取消")).Outline().Clicked() {
			c.After(func() { m.exit = exitPrompt{} })
		}
		if ui.Button(c, label).Solid().Disabled(m.exit.stopping != 0 || stop && (m.busy || m.backend == nil)).Clicked() {
			c.After(func() {
				if stop {
					m.exit.remaining = ids
				}
				m.continueExit()
			})
		}
	})
	if dismissed {
		m.exit = exitPrompt{}
	}
}

// Stop exactly the devices the user confirmed, one ordinary request at a time.
func (m *Model) continueExit() {
	for len(m.exit.remaining) > 0 {
		id := m.exit.remaining[0]
		m.exit.remaining = m.exit.remaining[1:]
		d := m.deviceByID(id)
		if d == nil || d.State == "stopped" {
			continue
		}
		if !d.Capabilities["stop"].Available || m.busy {
			m.exit = exitPrompt{}
			m.toasts.Show(m.tr("未能确认设备关机"), d.Name, ui.ToastError)
			return
		}
		m.run(uiapi.Request{Action: "stop", ID: id})
		m.exit.stopping = m.operation
		return
	}
	allow := m.exit.allow
	m.exit = exitPrompt{}
	if allow != nil {
		allow()
	}
}

func (m *Model) finishExitStop(event uiapi.Event) {
	d := m.deviceByID(m.lastRequest.ID)
	if event.Err != nil || event.Snapshot == nil || d != nil && d.State != "stopped" {
		m.exit = exitPrompt{}
		if event.Err == nil {
			m.toasts.Show(m.tr("未能确认设备关机"), m.lastRequest.ID, ui.ToastError)
		}
		return
	}
	m.continueExit()
}
