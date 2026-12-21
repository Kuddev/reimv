package app

import (
	"fmt"

	"github.com/Kuddev/mujica-ui/icons/lucide"
	"github.com/Kuddev/mujica-ui/ui"
	"github.com/Kuddev/reimv/internal/design"
	"github.com/Kuddev/reimv/internal/uiapi"
)

// Keep the common phone display choices beside CPU and memory. An edit only
// changes the draft: do not rewrite display settings until explicitly applied.
func (m *Model) quickDisplay(c ui.C, d *uiapi.Device, editable bool) {
	ui.Row(c.Part("quick-display")).FillWidth().Items(ui.Center).Gap(design.S8).MarginTop(design.S4).Children(func() {
		if ui.Button(c, m.tr("显示设置")).Icon(lucide.Monitor).Ghost().Small().Clicked() {
			c.After(func() { m.detailTab = "hardware" })
		}
		ui.Spacer(c)
		if !editable || d.DisplayScale < 1 || d.DisplayScale > 3 || d.DisplayHz <= 0 {
			value := d.Display
			if d.DisplayScale >= 1 && d.DisplayScale <= 3 && d.DisplayHz > 0 {
				value = fmt.Sprintf("%s · %d Hz", resolutionForScale(d.DisplayScale), d.DisplayHz)
			}
			ui.Text(c, known(value)).FontSize(design.FontCaption).Color(m.palette.Secondary).Shrink(1).Ellipsis()
			if !editable {
				ui.Text(c, m.tr("关机后可修改")).FontSize(design.FontCaption).Color(m.palette.Secondary)
			}
			return
		}
		ui.Select(c, &m.hwScale, []int{1, 2, 3}, resolutionForScale).Label(m.tr("分辨率")).Width(design.SelectMinWidth).Small().Disabled(m.busy)
		ui.Select(c, &m.hwHz, displayHzPresets, func(v int) string { return fmt.Sprintf("%d Hz", v) }).Label(m.tr("刷新率")).Width(design.S64 + design.S32).Small().Disabled(m.busy)
		dirty := d.DisplayScale != m.hwScale || d.DisplayHz != m.hwHz
		if ui.Button(c, m.tr("撤销更改")).Ghost().Small().Icon(lucide.RotateCcwClock).IconOnly().Tooltip(m.tr("撤销更改")).Disabled(!dirty || m.busy).Clicked() {
			c.After(func() { m.hwScale, m.hwHz = d.DisplayScale, d.DisplayHz })
		}
		if ui.Button(c, m.tr("保存显示设置")).Solid().Small().Icon(lucide.Check).IconOnly().Tooltip(m.tr("保存显示设置")).Disabled(!dirty || m.busy).Clicked() {
			req := uiapi.Request{Action: "vm.display-scale", ID: d.ID, Directory: d.Directory, DisplayScale: m.hwScale, DisplayHz: m.hwHz}
			// A refresh-rate-only change must not rewrite the guest NVRAM.
			if m.hwScale == d.DisplayScale {
				req.Action, req.DisplayScale = "vm.configure", 0
			}
			c.After(func() { m.run(req) })
		}
	})
}
