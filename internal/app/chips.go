package app

import (
	"github.com/Kuddev/mujica-ui/gfx"
	"github.com/Kuddev/mujica-ui/icons/lucide"
	"github.com/Kuddev/mujica-ui/ui"
	"github.com/Kuddev/reimv/internal/design"
	"github.com/Kuddev/reimv/internal/uiapi"
)

func (m *Model) led(c ui.C, state string, pulse bool) {
	color := m.palette.Stopped
	switch state {
	case "running":
		color = m.palette.Running
	case "paused":
		color = m.palette.Paused
	case "failed", "needs_attention", "crashed":
		color = m.palette.Error
	case "preparing", "provisioning", "waiting", "starting":
		color = m.palette.Accent
	}
	id := ui.ID(c.Part("status-led"))
	v := m.leds[id]
	if v == nil {
		v = newLED()
		m.leds[id] = v
	}
	v.color, v.running, v.reduced = color, pulse && state == "running", m.settings.ReduceMotion
	ui.Slot(c).Size(design.LED, design.LED).Draw(v.draw)
}
func (m *Model) statusPill(c ui.C, state string) {
	ui.Row(c).Gap(design.S6).Items(ui.Center).Children(func() {
		m.led(c, state, state == "running")
		color := m.palette.Tertiary
		switch state {
		case "running":
			color = m.palette.RunningText
		case "paused":
			color = m.palette.PausedText
		case "starting":
			color = m.palette.Accent
		case "failed", "needs_attention", "crashed":
			color = m.palette.ErrorText
		}
		ui.Text(c, m.tr(stateLabel(state))).FontSize(design.FontCaption).Color(color)
	})
}

func (m *Model) deviceStatusPill(c ui.C, device *uiapi.Device) {
	if m.displayConnected(device) {
		ui.Row(c).Gap(design.S6).Items(ui.Center).Children(func() {
			m.led(c, "running", false)
			ui.Text(c, m.tr("画面已连接")).FontSize(design.FontCaption).Color(m.palette.RunningText)
		})
		return
	}
	m.statusPill(c, device.State)
}
func (m *Model) osBadge(c ui.C, system, version string) {
	color := design.OSAccent[system]
	ui.Text(c, m.badgeLabel(system, version)).FontSize(design.FontMicro).Bold().Height(design.BadgeHeight).PadX(design.S6).Radius(design.RBadge).Self(ui.Start).Background(color.WithAlpha(design.SelectionAlpha)).Color(color)
}
func (m *Model) specChip(c ui.C, icon gfx.Icon, label string) {
	ui.Row(c).Height(design.SpecChipHeight).PadX(design.S8).Gap(design.S4).Radius(design.RSM).Background(m.palette.Chip).Items(ui.Center).Children(func() {
		ui.Icon(c, icon).Size(design.IconTiny, design.IconTiny).Color(m.palette.Tertiary)
		ui.Text(c, label).FontSize(design.FontCaption).Color(m.palette.Secondary)
	})
}
func (m *Model) engineDrawer(c ui.C) {
	ui.Drawer(c, &m.engineOpen, m.tr("详细信息"), ui.DrawerSpec{Size: design.SheetWidth, TopInset: design.TitlebarHeight}, func() {
		ui.Text(c, m.tr(m.engineSelected)).FontSize(design.FontH2).Bold()
		r := m.iosRuntime()
		m.property(c, "主机平台", r.Platform)
		m.property(c, "引擎状态", m.tr(runtimeLabel(r.State)))
		if r.Version != "" {
			m.property(c, "组件版本", r.Version)
		}
		if r.Path != "" && (r.State == "installed" || r.State == "configured") {
			ui.Wrap(c, r.Path).FillWidth().FontSize(design.FontMono).Mono().Color(m.palette.Secondary)
		}
		if r.Detail != "" {
			ui.Wrap(c, m.tr(r.Detail)).FillWidth().FontSize(design.FontSmall).Color(m.palette.Secondary)
		}
		if ui.Button(c, m.tr("组件版本与第三方许可")).Link().Disabled(m.busy).Clicked() {
			m.call(c, "notices", "")
		}
	}, nil)
}
func (m *Model) helpPage(c ui.C) {
	if ui.Button(c, m.tr("返回")).Icon(lucide.ChevronLeft).Ghost().Small().Clicked() {
		c.After(func() { m.settingsSection = "关于"; m.navigate("settings") })
	}
	m.title(c, "帮助与关于", "")
	ui.Scroll(c).Fill().Gap(design.S20).Children(func() {
		for _, item := range []struct{ q, a string }{{"在非 Apple 电脑上运行 macOS / iOS 合法吗？", "请查阅相应版本的软件许可，确认硬件和虚拟化限制。ReimV 的开源许可不授予使用或分发 Apple 软件的权利。"}, {"为什么 iOS 在这台电脑上较慢？", "运行 iOS 需要占用较多处理器和内存。可以关闭其他占用资源的应用，或在关机后调低分辨率。"}, {"能运行 App Store 下载的应用吗？", "不能。加密的 IPA 不受支持，ReimV 也不提供解密。"}} {
			m.panel(c, func() {
				ui.Text(c, m.tr(item.q)).FontSize(design.FontH3).Bold()
				ui.Wrap(c, m.tr(item.a)).FillWidth().FontSize(design.FontBody)
			})
		}
	})
}

type ledPaint struct {
	color            gfx.Color
	running, reduced bool
	draw             func(*ui.DrawContext)
}

func newLED() *ledPaint { v := &ledPaint{}; v.draw = v.paint; return v }
func (v *ledPaint) paint(d *ui.DrawContext) {
	if v.running && !v.reduced && !d.Canvas.ReduceMotion() {
		p := float32(d.Canvas.Now()%design.LEDPeriod) / float32(design.LEDPeriod)
		scale := design.One + (design.LEDMaxScale-design.One)*p
		size := d.Rect.Width * scale
		d.Canvas.Rounded(gfx.Rect{X: d.Rect.X + (d.Rect.Width-size)*design.Half, Y: d.Rect.Y + (d.Rect.Height-size)*design.Half, Width: size, Height: size}, design.RFull, v.color.WithAlpha(design.LEDStartAlpha*(design.One-p)))
		d.Canvas.RequestFrameIn(design.FrameInterval)
	}
	d.Canvas.Rounded(d.Rect, design.RFull, v.color)
}
