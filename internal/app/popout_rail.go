package app

import (
	"bytes"
	"time"

	"github.com/Kuddev/mujica-ui/gfx"
	"github.com/Kuddev/mujica-ui/icons/lucide"
	"github.com/Kuddev/mujica-ui/ui"
	agentv1 "github.com/Kuddev/reimv/api/sinapis/agent/v1"
	"github.com/Kuddev/reimv/internal/design"
	"github.com/Kuddev/reimv/internal/uiapi"
)

// Freeze only this viewport, not the VM. Retire the canvas reference normally:
// neither the still nor its bitmap may retain the frame-bus lease or texture.
func (pw *popoutDeviceWindow) toggleFrame() {
	v := &pw.view
	if pw.frozen {
		v.retireFrame()
		pw.frozen = false
		pw.syncStream()
		return
	}
	if !v.readyToPresent(pw.deviceID) || !validDisplayFrame(v.frame.Frame) {
		return
	}
	still := *v.frame.Frame
	still.BGRA = bytes.Clone(still.BGRA)
	v.cancelTargetInput()
	v.releaseFocus()
	pw.stopStream()
	v.retireFrame()
	v.frame = &uiapi.DisplayFrame{Frame: &still}
	v.version++
	v.freshFrame = false
	pw.frozen = true
}

func (pw *popoutDeviceWindow) pullControlCenter() {
	if !pw.canInput(uiapi.InputTouch) {
		return
	}
	i := &pw.view.input
	i.cancelTouch()
	i.mode = 0
	// Start inside the top-right gesture strip, not the scroll-safe inset.
	x, startY := float32(.9), float32(.004)
	p := gfx.Point{X: x, Y: startY}
	i.fingers(agentv1.Touch_BEGIN, p)
	for range design.SwipeBackSteps {
		p.Y += .1
		i.fingers(agentv1.Touch_MOVE, p)
	}
	i.fingers(agentv1.Touch_END, p)
}

func (pw *popoutDeviceWindow) railReason(d *uiapi.Device, capability string) string {
	m := pw.model
	if d == nil {
		return m.tr("设备未运行")
	}
	switch capability {
	case "stop", "snapshot", "pause", "resume":
		if capability == "snapshot" && d.State != "running" && d.State != "paused" && d.State != "stopped" && d.State != "failed" {
			return m.tr("设备未运行")
		}
		if m.busy || m.loading {
			return m.tr("请等待当前操作完成")
		}
	case uiapi.GuestReady, "app.install":
		if pw.frozen {
			return m.tr("请先切回实时画面")
		}
		if d.State == "starting" {
			return m.tr("等待客体代理连接")
		}
		if d.State != "running" {
			return m.tr("设备未运行")
		}
		if m.busy || m.loading {
			return m.tr("请等待当前操作完成")
		}
		if capability == uiapi.GuestReady && !d.Capabilities[capability].Available {
			return m.tr("等待客体代理连接")
		}
	default: // Hardware buttons and touch gestures require a live viewport.
		if pw.frozen {
			return m.tr("请先切回实时画面")
		}
		if d.State != "running" && d.State != "starting" {
			return m.tr("设备未运行")
		}
		if pw.view.stream == nil || pw.view.err != "" || pw.view.frame == nil {
			return m.tr("等待实时画面")
		}
	}
	if cap := d.Capabilities[capability]; !cap.Available {
		if cap.Reason != "" {
			return m.tr(cap.Reason)
		}
		return m.tr("当前设备不支持此操作")
	}
	return ""
}

func (m *Model) quickSnapshot(id string) {
	d := m.deviceByID(id)
	if d == nil || m.busy || !d.Capabilities["snapshot"].Available {
		return
	}
	live := d.State == "running" || d.State == "paused"
	if !live && d.State != "stopped" && d.State != "failed" {
		return
	}
	m.run(uiapi.Request{Action: "snapshot.create", ID: id, Name: time.Now().Format("quick-20060102-150405.000"), SnapshotLive: live, SnapshotCold: !live})
}

type popoutTool struct {
	label, tip, reason string
	icon               gfx.Icon
	active, danger     bool
	run                func()
}

func (pw *popoutDeviceWindow) renderRightRail(c ui.C, d *uiapi.Device, railH float32) {
	m, pal := pw.model, pw.model.palette
	// 14 tools, three fixed navigation keys, two dividers and vertical padding.
	const fullHeight = 17*(design.PopoutToolSize+design.S4) + 2*(design.Hairline+design.S4+design.S6)
	compact := railH < fullHeight
	size, iconSize := design.PopoutToolSize, design.Icon16
	if compact {
		size, iconSize = design.PopoutToolCompactSize, design.Icon14
	}
	button := func(t popoutTool) ui.Box {
		tip := m.tr(t.tip)
		if tip == "" {
			tip = m.tr(t.label)
		}
		if t.reason != "" {
			// Disabled hits are skipped by the pointer router. A non-focusable
			// hover target keeps the reason visible without enabling the button.
			tip += " · " + t.reason
			return ui.Row(c).Size(size, size).Center().
				HitWith(ui.ID(c.Key(t.label)), m.tr(t.label), gfx.HitOptions{Role: gfx.RoleButton, Disabled: true}).Tooltip(tip).Children(func() {
				ui.Row(c).Size(size, size).Center().
					HitWith(ui.ID(c), tip, gfx.HitOptions{Role: gfx.RoleGroup, SkipFocus: true, Cursor: gfx.PointerCursorNotAllowed}).
					Tooltip(tip).TooltipOn(ui.TooltipLeft).Children(func() {
					ui.Icon(c, t.icon).Size(iconSize, iconSize).Color(pal.Disabled)
				})
			})
		}
		color := pal.Secondary
		b := ui.ButtonBase(c.Key(t.label), m.tr(t.label)).Size(size, size).Radius(design.RSM).Center().
			Hover(ui.Look{}.Background(pal.Hover)).Focus(ui.Look{}.Ring(design.FocusWidth, pal.Accent)).Tooltip(tip).TooltipOn(ui.TooltipLeft)
		if t.active {
			b.Background(pal.Accent.WithAlpha(design.PopoutPinBadgeAlpha))
			color = pal.Accent
		} else if t.danger {
			color = pal.Error
		}
		b.Children(func() { ui.Icon(c, t.icon).Size(iconSize, iconSize).Color(color) })
		if b.Clicked() {
			c.After(t.run)
		}
		return b
	}
	var overflow []popoutTool
	secondary := func(t popoutTool) {
		if compact {
			overflow = append(overflow, t)
		} else {
			button(t)
		}
	}
	reason := func(capability string) string { return pw.railReason(d, capability) }
	divider := func() { ui.Slot(c).Width(design.Icon20).Height(design.Hairline).Background(pal.Strong) }
	ui.Column(c.Part("popout-rail")).Width(design.PopoutRailWidth).FillHeight().PadY(design.S6).Gap(design.S4).Items(ui.Center).Background(pal.Sidebar).Children(func() {
		// Reuse the button names, keyboard hints and capability keys of the embedded view.
		for _, b := range deviceButtons {
			if b.group == 0 && b.name != "lock" {
				button(popoutTool{label: b.label, tip: b.tooltip, icon: b.icon, active: b.name == "rotate_right" && pw.landscape, reason: reason(b.capKey), run: func() { pw.sendButton(b.name) }})
			}
		}
		button(popoutTool{label: "截图", tip: "截图  Ctrl+S", icon: design.CameraIcon, reason: reason(uiapi.GuestReady), run: func() { m.captureScreenshotFor(d) }})
		button(popoutTool{label: "安装 IPA", icon: lucide.Download, reason: reason("app.install"), run: func() { m.chooseDeviceIPA(d) }})
		frame := popoutTool{label: "定格实机帧", icon: design.FrameIcon, active: pw.frozen, run: pw.toggleFrame}
		if pw.frozen {
			frame.label = "切回实时画面"
		} else if d == nil || d.State != "running" || !pw.view.readyToPresent(pw.deviceID) {
			frame.reason = m.tr("等待实时画面")
		}
		secondary(frame)
		secondary(popoutTool{label: "快捷快照", icon: design.QuickSnapshotIcon, reason: reason("snapshot"), run: func() {
			m.quickSnapshot(d.ID)
		}})
		button(popoutTool{label: "控制中心", icon: design.ControlCenterIcon, reason: reason(uiapi.InputTouch), run: pw.pullControlCenter})
		divider()
		manager := popoutTool{label: "主窗口", tip: "唤起 ReimV 主窗口", icon: lucide.LayoutGrid, run: func() { m.mainWindow.Show() }}
		if m.mainWindow == nil {
			manager.reason = m.tr("主窗口不可用")
		}
		button(manager)
		secondary(popoutTool{label: "锁定或唤醒", tip: "锁定或唤醒  Ctrl+L", icon: lucide.Lock, reason: reason("button.lock"), run: func() { pw.sendButton("lock") }})
		secondary(popoutTool{label: "重启设备", icon: lucide.RefreshCw, reason: reason("stop"), run: pw.requestPower})
		secondary(popoutTool{label: "关机并关闭窗口", icon: lucide.Power, reason: reason("stop"), danger: true, run: pw.requestPower})
		pin := popoutTool{label: "窗口置顶", icon: design.PinIcon, active: pw.pinned, run: func() {
			if err := pw.window.SetAlwaysOnTop(!pw.pinned); err == nil {
				pw.pinned = !pw.pinned
			} else {
				m.toasts.Show(m.tr("无法设置窗口置顶"), err.Error(), ui.ToastError)
			}
		}}
		if pw.pinned {
			pin.label = "取消置顶"
		}
		if pw.window == nil {
			pin.reason = m.tr("无法设置窗口置顶")
		}
		secondary(pin)
		more := button(popoutTool{label: "更多", tip: "更多工具", icon: lucide.Ellipsis, active: pw.menuOpen, run: func() { pw.menuOpen = true; pw.view.releaseFocus() }})
		ui.Menu(c, more, &pw.menuOpen, func(menu *ui.MenuItems) {
			for _, t := range overflow {
				item := menu.Item(m.tr(t.label)).Icon(t.icon).Disabled(t.reason != "").Description(t.reason)
				if t.danger {
					item.Destructive()
				}
				if item.Clicked() {
					c.After(t.run)
				}
			}
			if compact {
				menu.Separator()
			}
			if menu.Item(m.tr("使用系统光标")).Checked(pw.view.systemCursor).Clicked() {
				c.After(func() { pw.view.systemCursor = !pw.view.systemCursor })
			}
			if d == nil {
				return
			}
			action, label := "pause", "暂停"
			if d.State == "paused" {
				action, label = "resume", "继续"
			}
			why := reason(action)
			if menu.Item(m.tr(label)).Disabled(why != "").Description(why).Clicked() {
				m.call(c, action, d.ID)
			}
			if d.System == "ios" && menu.Item(m.tr("显示设置")).Icon(lucide.Monitor).Disabled(manager.reason != "").Clicked() {
				c.After(func() {
					m.showOverview(d.ID)
					m.detailTab = "hardware"
					m.mainWindow.Show()
					m.invalidator.Invalidate()
				})
			}
			if menu.Item(m.tr("查看设备详情")).Disabled(manager.reason != "").Description(manager.reason).Clicked() {
				c.After(func() { m.showOverview(d.ID); m.mainWindow.Show() })
			}
		})
		ui.Spacer(c)
		divider()
		for _, b := range deviceButtons {
			if b.group == 1 {
				button(popoutTool{label: b.label, tip: b.tooltip, icon: b.icon, reason: reason(b.capKey), run: func() { pw.sendButton(b.name) }})
			}
		}
	})
}
