package app

import (
	"fmt"

	"github.com/Kuddev/mujica-ui/ui"
	"github.com/Kuddev/reimv/internal/design"
	"github.com/Kuddev/reimv/internal/uiapi"
)

// Only a fresh backend capability after a real shutdown timeout may offer this.
// Never infer eligibility from a local timer, a stale error or a process name.
func canForceStopDevice(d *uiapi.Device) bool {
	return d != nil && d.State == "stopping" && d.Engine == uiapi.NativeIOSEngine && d.System == "ios" && d.Capabilities["force-stop"].Available
}

func (m *Model) forceStopWarning(d *uiapi.Device) string {
	return fmt.Sprintf(m.tr("“%s”未能按时关机。强制关机可能丢失未保存的数据或损坏虚拟磁盘。"), d.Name)
}

func (m *Model) forceStopDialog(c ui.C) {
	if !m.forceStopOpen {
		return
	}
	d := m.deviceByID(m.forceStopID)
	if !canForceStopDevice(d) {
		m.forceStopOpen = false
		return
	}
	ui.ModalWith(c, &m.forceStopOpen, m.tr("关机超时"), ui.ModalSpec{Width: design.SheetWidth}, func() {
		ui.Wrap(c, m.forceStopWarning(d)).FillWidth()
	}, func() {
		if ui.Button(c, m.tr("继续等待")).Outline().Clicked() {
			c.After(func() { m.forceStopOpen = false })
		}
		if ui.Button(c, m.tr("强制关机")).Destructive().Disabled(m.busy).Clicked() {
			c.After(func() {
				m.forceStopOpen = false
				if canForceStopDevice(m.deviceByID(d.ID)) {
					m.run(uiapi.Request{Action: "force-stop", ID: d.ID, Force: true})
				}
			})
		}
	})
}
