package app

import (
	"fmt"
	"slices"

	"github.com/Kuddev/mujica-ui/gfx"
	"github.com/Kuddev/mujica-ui/icons/lucide"
	"github.com/Kuddev/mujica-ui/ui"
	"github.com/Kuddev/reimv/internal/design"
	"github.com/Kuddev/reimv/internal/uiapi"
)

func dockRank(state string) int {
	switch state {
	case "running":
		return 0
	case "starting", "preparing", "provisioning", "waiting":
		return 1
	case "paused":
		return 2
	case "failed", "crashed", "needs_attention":
		return 3
	default:
		return 4
	}
}
func (m *Model) indexDock() {
	// The dock displays only the first few rows. Insert in input order so
	// equal state and last-use timestamps keep the library's stable order.
	m.dockDevices = m.dockDevices[:0]
	m.dockCount = 0
	for i := range m.state.Devices {
		d := &m.state.Devices[i]
		if !releasedSystem(d.System) {
			continue
		}
		m.dockCount++
		rank := dockRank(d.State)
		pos := len(m.dockDevices)
		for pos > 0 {
			prev := &m.state.Devices[m.dockDevices[pos-1]]
			if r := dockRank(prev.State); r < rank || r == rank && !d.LastUsed.After(prev.LastUsed) {
				break
			}
			pos--
		}
		if pos < design.SidebarLimit {
			if len(m.dockDevices) == design.SidebarLimit {
				m.dockDevices = m.dockDevices[:design.SidebarLimit-1]
			}
			m.dockDevices = slices.Insert(m.dockDevices, pos, i)
		}
	}
}

func (m *Model) deviceDock(c ui.C, compact bool) {
	if !compact {
		ui.Row(c).FillWidth().Height(design.ButtonS).PadX(design.S12).MarginTop(design.S20).Items(ui.Center).Children(func() {
			ui.Text(c, m.tr("我的设备")).FontSize(design.FontCaption).Color(m.palette.Tertiary).Grow(1)
			if ui.Button(c, m.tr("新建 iPhone")).Icon(lucide.Plus).IconOnly().Ghost().Size(design.Icon20, design.Icon20).Tooltip(m.tr("新建 iPhone")).Clicked() {
				c.After(func() { m.openWizard("ios") })
			}
		})
	} else {
		ui.Slot(c).Width(design.S24).Height(design.Hairline).Self(ui.Center).Background(m.palette.Hairline).MarginTop(design.S16).MarginBottom(design.S8)
	}
	if len(m.dockDevices) == 0 {
		if !compact && !m.loading {
			ui.Text(c, m.tr("暂无设备")).PadX(design.S12).FontSize(design.FontCaption).Color(m.palette.Secondary)
		}
		return
	}
	limit := design.SidebarLimit
	if m.dockCount > limit {
		limit--
	}
	for _, index := range m.dockDevices[:min(limit, len(m.dockDevices))] {
		device := &m.state.Devices[index]
		// A keyed container gives each row's cached LED and children their own
		// identity, so painting a stopped row cannot overwrite a running row.
		ui.Column(c.Key(device.ID)).FillWidth().Children(func() { m.dockRow(c, device, compact) })
	}
	if m.dockCount > design.SidebarLimit {
		label := fmt.Sprintf(m.tr("全部设备 · %d"), m.dockCount)
		b := ui.Button(c, label).Ghost().Small().FillWidth()
		if compact {
			b.Icon(lucide.ChevronRight).IconOnly().Tooltip(label)
		}
		if b.Clicked() {
			c.After(func() { m.navigate("library") })
		}
	}
}

func (m *Model) dockRow(c ui.C, device *uiapi.Device, compact bool) {
	height, iconSize := design.SidebarDeviceHeight, design.SidebarDeviceIcon
	if compact {
		height, iconSize = design.SidebarCompactDeviceHeight, design.SidebarDeviceCompactIcon
	}
	justify := ui.Start
	if compact {
		justify = ui.Center
	}
	row := ui.ButtonBase(c, device.Name).FillWidth().Height(height).PadX(design.S8).Gap(design.S12).Radius(design.RMD).Items(ui.Center).Justify(justify).Hover(ui.Look{}.Background(m.palette.Hover)).Pressed(ui.Look{}.Background(m.palette.Pressed)).Focus(ui.Look{}.Ring(design.FocusWidth, m.palette.Accent))
	selected := (m.page == "detail" || m.page == "device") && m.selected == device.ID
	if selected {
		row.Background(m.palette.Selected).Border(design.Hairline, m.palette.Hairline)
	}
	preparing := isPreparingState(device.State)
	progress := device.Progress
	if preparing {
		for i := range m.state.Tasks {
			t := &m.state.Tasks[i]
			if t.DeviceID == device.ID && !taskComplete(t) && t.State != "cancelled" && t.State != "canceled" {
				progress, _, _ = taskOverallProgress(t)
				break
			}
		}
	}
	row.Children(func() {
		ui.Column(c).Size(iconSize, iconSize).Center().Children(func() {
			if compact && preparing {
				ui.Slot(c).Size(design.Icon18, design.Icon18).Draw(func(d *ui.DrawContext) {
					ring(d.Canvas, d.Rect, progress, design.Stroke, m.palette.Pressed, m.palette.Accent)
				})
			} else {
				ink := m.palette.Secondary
				if selected || preparing {
					ink = m.palette.Accent
				}
				ui.Icon(c, design.DockPhoneIcon).Size(design.Icon18, design.Icon18).Color(ink)
			}
			if !preparing && device.State != "stopped" && device.State != "" {
				ledState := device.State
				if m.displayConnected(device) {
					ledState = "running"
				}
				ui.Row(c).Absolute().Right(-design.S2).Bottom(-design.S2).Pad(design.S2).Radius(design.RFull).Background(m.palette.Sidebar).Children(func() { m.led(c, ledState, false) })
			}
		})
		if !compact {
			color := m.palette.Secondary
			if selected || dockRank(device.State) < 2 {
				color = m.palette.Text
			}
			ui.Text(c, device.Name).FontSize(design.FontSmall).Weight(gfx.WeightMedium).Color(color).Grow(1).Ellipsis()
			if preparing {
				ui.Text(c, fmt.Sprintf("%.0f%%", max(design.Zero, min(design.One, progress))*design.Percent)).FontSize(design.FontCaption).Mono().Color(m.palette.Accent)
				return
			}
			visible := row.State().HoverWithin || row.State().FocusWithin
			ui.Stack(c).Size(design.SidebarDeviceIcon, design.SidebarDeviceIcon).Children(func() {
				if isActiveDeviceState(device.State) && m.canDisplay(device) {
					if ui.Button(c, m.tr("打开画面")).Icon(lucide.Monitor).IconOnly().Ghost().Size(design.SidebarDeviceIcon, design.SidebarDeviceIcon).Reveal(visible).Clicked() {
						c.After(func() { m.openDevice(device.ID) })
					}
				} else if device.Capabilities["start"].Available && (device.State == "stopped" || device.State == "failed") {
					if ui.Button(c, m.tr("启动")).Icon(lucide.Play).IconOnly().Ghost().Size(design.SidebarDeviceIcon, design.SidebarDeviceIcon).Disabled(m.busy).Reveal(visible).Clicked() {
						m.call(c, "start", device.ID)
					}
				}
			})
		}
	})
	if compact {
		row.Tooltip(m.labels(device).DockHint)
	}
	if row.DoubleClicked() {
		if isPreparingState(device.State) {
			c.After(func() { m.navigate("tasks") })
		} else if isActiveDeviceState(device.State) && m.canDisplay(device) {
			c.After(func() { m.openDevice(device.ID) })
		} else if (device.State == "stopped" || device.State == "failed") && device.Capabilities["start"].Available {
			m.call(c, "start", device.ID)
		}
	} else if row.Clicked() {
		c.After(func() {
			m.selected = device.ID
			if isPreparingState(device.State) {
				m.navigate("tasks")
			} else {
				m.showOverview(device.ID)
			}
		})
	}
	ui.ContextMenu(c, row, func(menu *ui.MenuItems) { m.deviceMenu(c, menu, device) })
}
