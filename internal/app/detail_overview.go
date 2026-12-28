package app

import (
	"fmt"
	"sync/atomic"
	"time"

	"github.com/Kuddev/mujica-ui/icons/lucide"
	"github.com/Kuddev/mujica-ui/ui"
	"github.com/Kuddev/reimv/internal/design"
	"github.com/Kuddev/reimv/internal/uiapi"
)

func (m *Model) deviceOverview(c ui.C, d *uiapi.Device) {
	compact := c.Bounds().Width < design.DetailStackWidth
	content := func() {
		if compact {
			ui.Row(c).FillWidth().Gap(design.S16).Items(ui.Center).Children(func() {
				m.overviewPhone(c, d, true)
				ui.Column(c).Fluid().Children(func() { m.detailIdentity(c, d) })
			})
			m.detailResources(c, d)
			m.overviewLinks(c, d)
			return
		}
		ui.Row(c).FillWidth().MaxWidth(design.DetailWorkspaceWidth).Self(ui.Center).Gap(design.DetailCleanGap).Items(ui.Center).Children(func() {
			m.overviewPhone(c, d, false)
			ui.Column(c).Fluid().Children(func() {
				m.detailIdentity(c, d)
				m.detailResources(c, d)
				m.overviewLinks(c, d)
			})
		})
	}
	if m.failed || compact {
		ui.Scroll(c.Part("overview")).FillWidth().Grow(1).Shrink(1).Children(content)
	} else {
		ui.Column(c).Fill().Justify(ui.Center).Children(content)
	}
}

// A displayed lock screen is evidence of a working framebuffer, not of a
// successful guest-agent probe. Never change the device's actual capabilities.
func (m *Model) displayConnected(d *uiapi.Device) bool {
	if d == nil || d.State != "starting" || d.BootIssue != "" {
		return false
	}
	if pw := m.popouts[d.ID]; pw != nil && pw.view.readyToPresent(d.ID) {
		return true
	}
	return m.deviceView.readyToPresent(d.ID)
}

func (m *Model) startRequested(d *uiapi.Device) bool {
	return m.busy && m.lastRequest.ID == d.ID && isStartAction(m.lastRequest.Action) && (d.State == "stopped" || d.State == "failed")
}

func (m *Model) overviewStatus(d *uiapi.Device) string {
	if m.startRequested(d) {
		return m.tr("正在启动")
	}
	if canForceStopDevice(d) {
		return m.tr("关机超时")
	}
	if d.State == "starting" && d.BootIssue != "" {
		return m.tr("启动失败")
	}
	if m.displayConnected(d) {
		return m.tr("画面已连接")
	}
	label := m.tr(stateLabel(d.State))
	if d.State == "running" && d.DisplayHz > 0 {
		label += fmt.Sprintf(" · %d Hz", d.DisplayHz)
	}
	return label
}

func (m *Model) showingOverview(id string) bool {
	return !m.deviceView.hidden && m.page == "detail" && m.nextPage == "" && m.detailTab == "overview" && m.selected == id
}

// A stage survives navigation. Its last live snapshot need not: the canvas
// holds its own slice until the next paint replaces the draw command.
func (m *Model) clearOverviewPixels(id string) {
	if stage := m.stages[id+"-detail"]; stage != nil {
		stage.bitmap.Pix = nil
	}
}

func (pw *popoutDeviceWindow) dropOverview() {
	if pw.preview != nil {
		pw.preview = nil
		pw.model.clearOverviewPixels(pw.deviceID)
	}
}

// The stage can outlive the transport lease. Own pixels only on first use;
// superseded frames and frames discarded by navigation never get copied.
func (v *deviceView) overviewSnapshot() *uiapi.Frame {
	if v.stream.previewPending {
		owned := v.frame.Frame.Clone()
		owned.Revision = overviewRevision.Add(1)
		releaseDisplayFrame(v.frame)
		v.frame = &uiapi.DisplayFrame{Frame: owned}
		v.stream.previewPending = false
	}
	return v.frame.Frame
}

func (m *Model) overviewPhone(c ui.C, d *uiapi.Device, compact bool) {
	width, height, phone := design.DetailCleanStageWidth, design.DetailCleanStageHeight, design.DetailCleanPhoneHeight
	if compact {
		width, height, phone = design.DetailCompactWidth, design.DetailCompactHeight, design.DetailPhoneHeight
	}
	ui.Column(c).Fixed(width).Items(ui.Center).Gap(design.S6).Children(func() {
		preview := *d
		if !isActiveDeviceState(d.State) || d.BootIssue != "" {
			preview.Thumbnail = nil
		} else if pw := m.popouts[d.ID]; pw != nil && pw.view.readyToPresent(d.ID) {
			preview.Thumbnail = pw.overviewFrame()
		} else if m.deviceView.readyToPresent(d.ID) && m.deviceView.stream.preview {
			preview.Thumbnail = m.deviceView.overviewSnapshot()
		}
		if m.startRequested(d) {
			preview.State = "starting"
		} else if d.BootIssue != "" {
			preview.State, preview.Thumbnail = "failed", nil
		}
		stage := m.stageClean(c.Key(d.ID), d.ID+"-detail", &preview, height, phone, design.DetailLaptopWidth).Width(width)
		cue, action := "", ""
		switch {
		case m.startRequested(d):
			cue, action = m.tr("正在启动设备"), "start"
		case d.State == "paused" && d.Capabilities["resume"].Available:
			cue, action = m.tr("点击机身恢复窗口"), "resume"
		case d.BootIssue != "" && isActiveDeviceState(d.State):
			return
		case isActiveDeviceState(d.State) && m.canDisplay(d):
			cue, action = m.tr("点击机身打开画面"), "open"
			if d.State == "running" && d.Capabilities["app.install"].Available {
				cue = m.tr("点击切到独立竖屏窗 · 可拖入 .ipa 到机身")
			}
		case isPreparingState(d.State):
			cue, action = m.tr("查看任务进度"), "tasks"
		case !isActiveDeviceState(d.State) && d.Capabilities["start"].Available:
			cue, action = m.tr("点击机身启动设备"), "start"
		}
		if m.dropActive && m.dropDevice == d.ID {
			color := m.palette.Accent
			if m.dropInvalid {
				color = m.palette.Error
			}
			stage.Ring(design.FocusWidth, color)
		}
		if action == "" {
			return
		}
		stage.Hit(ui.ID(c.Part("open-screen")), cue).Disabled(m.busy && action != "open" && action != "tasks").Focus(ui.Look{}.Ring(design.FocusWidth, m.palette.Accent))
		if stage.Clicked() {
			switch action {
			case "open":
				c.After(func() { m.openDevice(d.ID) })
			case "tasks":
				c.After(func() { m.navigate("tasks") })
			default:
				m.call(c, action, d.ID)
			}
		}
		if !compact {
			ui.Wrap(c, cue).FillWidth().FontSize(design.FontCaption).Color(m.palette.Secondary).TextCenter()
		}
	})
}

// The stage reuses its bitmap ID across reconnects and reopened popouts. Give
// each published preview a distinct renderer version, independent of the stream.
var overviewRevision atomic.Uint64

// Window callbacks share the native event loop. Keep a small owned copy only:
// the renderer may cache a draw past the lifetime of the popout's frame lease.
func (pw *popoutDeviceWindow) overviewFrame() *uiapi.Frame {
	if pw.view.frame == nil {
		return nil
	}
	f := pw.view.frame.Frame
	if !validDisplayFrame(f) {
		return nil
	}
	// syncStream clears preview when the producer's revision sequence restarts.
	if pw.preview != nil && (pw.sourceRev == f.Revision || time.Since(pw.previewAt) < design.DetailPreviewInterval) {
		return pw.preview
	}
	scale := max(1, (max(f.Width, f.Height)+design.DetailPreviewHeight-1)/design.DetailPreviewHeight)
	w, h := max(1, f.Width/scale), max(1, f.Height/scale)
	stride, step := w*4, scale*4
	pixels := make([]byte, stride*h)
	for y := range h {
		src := f.BGRA[y*scale*f.Stride:]
		dst := pixels[y*stride : (y+1)*stride]
		switch scale {
		case 1:
			copy(dst, src)
			continue
		case 2:
			for len(dst) >= 16 {
				src = sampleOverview4(dst, src, 2*4)
				dst = dst[16:]
			}
		case 3:
			for len(dst) >= 16 {
				src = sampleOverview4(dst, src, 3*4)
				dst = dst[16:]
			}
		}
		for i, j := 0, 0; i < len(dst); i, j = i+4, j+step {
			copy(dst[i:i+4], src[j:j+4])
		}
	}
	pw.sourceRev = f.Revision
	pw.preview = &uiapi.Frame{Revision: overviewRevision.Add(1), Width: w, Height: h, Stride: stride, BGRA: pixels, Captured: f.Captured}
	pw.previewAt = time.Now()
	return pw.preview
}

// Constant steps let the compiler check a group of four BGRA samples at
// once. Each input row has at least four complete steps per output group.
func sampleOverview4(dst, src []byte, step int) []byte {
	_ = src[4*step-1]
	copy(dst[:4], src[:4])
	copy(dst[4:8], src[step:step+4])
	copy(dst[8:12], src[2*step:2*step+4])
	copy(dst[12:16], src[3*step:3*step+4])
	return src[4*step:]
}

func (m *Model) openDetailPanel(d *uiapi.Device, tab string) {
	m.detailTab = tab
	if tab == "apps" && d.State == "running" {
		m.run(uiapi.Request{Action: "apps.list", ID: d.ID, Endpoint: d.Endpoint})
	}
}

func (m *Model) detailMenu(c ui.C, d *uiapi.Device) {
	more := ui.Button(c, m.tr("更多")).Icon(lucide.Ellipsis).IconOnly().Outline().Tooltip(m.tr("更多"))
	if more.Clicked() {
		c.After(func() { m.detailMenuOpen = true })
	}
	ui.Menu(c, more, &m.detailMenuOpen, func(menu *ui.MenuItems) {
		for _, tab := range detailTabs {
			if tab.id == m.detailTab || (d.System != "ios" && (tab.id == "apps" || tab.id == "ai")) {
				continue
			}
			if menu.Item(m.tr(tab.label)).Clicked() {
				c.After(func() { m.openDetailPanel(d, tab.id) })
			}
		}
		menu.Separator()
		if d.Directory != "" && menu.Item(m.tr("打开设备目录")).Icon(lucide.FolderOpen).Disabled(m.busy).Clicked() {
			c.After(func() { m.run(uiapi.Request{Action: "path.open", Path: d.Directory}) })
		}
		if d.State == "running" && d.Capabilities[uiapi.GuestReady].Available && menu.Item(m.tr("截图")).Icon(design.CameraIcon).Disabled(m.busy).Clicked() {
			c.After(func() { m.captureScreenshotFor(d) })
		}
		if d.Capabilities["start"].Available {
			if d.Capabilities["start.warm"].Available && menu.Item(m.tr("冷启动")).Clicked() {
				m.call(c, "start.cold", d.ID)
			}
			if menu.Item(m.tr("忽略内存预留并启动")).Clicked() {
				c.After(func() { m.run(uiapi.Request{Action: "start", ID: d.ID, Force: true}) })
			}
		}
		if menu.Item(m.tr("日志")).Clicked() {
			m.call(c, "logs", d.ID)
			c.After(func() { m.logsOpen = true })
		}
	})
}

func (m *Model) overviewLinks(c ui.C, d *uiapi.Device) {
	row := func(title, caption string, actions func()) {
		ui.Slot(c).FillWidth().Height(design.Hairline).Background(m.palette.Hairline)
		ui.Row(c).FillWidth().PadY(design.S16).Gap(design.S8).Items(ui.Center).Children(func() {
			ui.Column(c).Fluid().Gap(design.S4).Children(func() {
				ui.Text(c, title).FontSize(design.FontBody).Bold()
				ui.Text(c, caption).FillWidth().FontSize(design.FontCaption).Color(m.palette.Secondary).Ellipsis()
			})
			actions()
		})
	}
	if d.System == "ios" {
		canInstall := d.State == "running" && d.Capabilities["app.install"].Available
		caption := fmt.Sprintf(m.tr("已装 %d 个"), len(d.Apps))
		if canInstall {
			caption = fmt.Sprintf(m.tr("已装 %d 个 · 支持直接拖入 .ipa 到机身安装"), len(d.Apps))
		}
		row(m.tr("应用与 IPA"), caption, func() {
			if ui.Button(c, m.tr("安装 IPA")).Link().Small().Disabled(m.busy || !canInstall).Clicked() {
				c.After(func() { m.chooseDeviceIPA(d) })
			}
			if ui.Button(c, m.tr("管理")).Ghost().Small().Clicked() {
				c.After(func() { m.openDetailPanel(d, "apps") })
			}
		})
		agent := m.tr("启动设备后自动连接")
		if d.State == "paused" {
			agent = m.tr("已暂停")
		} else if isActiveDeviceState(d.State) {
			agent = m.tr("等待客体代理连接")
			if d.Capabilities[uiapi.GuestReady].Available {
				agent = m.tr("客体代理已连接")
			}
		}
		row(m.tr("客体代理"), agent, func() {
			if ui.Button(c, m.tr("AI 通信")).Link().Small().Clicked() {
				c.After(func() { m.detailTab = "ai" })
			}
		})
	}
	snap := m.tr("尚未保存基线")
	if len(d.Snapshots) > 0 {
		snap = d.Snapshots[0].Name + " · " + formatSnapshotBytes(d.Snapshots[0].SizeBytes)
	}
	row(m.tr("快照基线"), snap, func() {
		if d.Capabilities["snapshot"].Available && ui.Button(c, m.tr("快捷快照")).Link().Small().Disabled(m.busy).Clicked() {
			c.After(func() { m.quickSnapshot(d.ID) })
		}
		if ui.Button(c, m.tr("管理快照")).Ghost().Small().Clicked() {
			c.After(func() { m.detailTab = "snapshots" })
		}
	})
}
