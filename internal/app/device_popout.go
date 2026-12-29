package app

import (
	"errors"
	"fmt"
	"math"
	"time"

	native "github.com/Kuddev/mujica-ui/app"
	"github.com/Kuddev/mujica-ui/gfx"
	"github.com/Kuddev/mujica-ui/ui"
	agentv1 "github.com/Kuddev/reimv/api/sinapis/agent/v1"
	"github.com/Kuddev/reimv/internal/design"
	"github.com/Kuddev/reimv/internal/uiapi"
)

// windowOpener opens an independent native OS window (bound to app.Application.OpenWindow in main).
type windowOpener func(config native.Config, canvas *gfx.Canvas) (*native.Window, error)

// SetWindowOpener enables independent full-bleed portrait OS windows when opening a device.
func (m *Model) SetWindowOpener(fn func(config native.Config, canvas *gfx.Canvas) (*native.Window, error)) {
	m.windowOpener = fn
}

// SetMainWindow stores the primary manager window handle so popout device windows can raise it on demand.
func (m *Model) SetMainWindow(w *native.Window) {
	m.mainWindow = w
}

// popoutDeviceWindow owns one independent full-bleed portrait/landscape emulator window.
type popoutDeviceWindow struct {
	model     *Model
	deviceID  string
	window    *native.Window
	canvas    gfx.Canvas
	invalid   native.Invalidator
	view      deviceView
	preview   *uiapi.Frame
	sourceRev uint64
	previewAt time.Time
	minimized bool
	invisible bool
	theme     gfx.Theme
	now       time.Duration
	homeAt    time.Duration
	landscape bool
	adapted   bool
	pinned    bool
	frozen    bool
	menuOpen  bool
	power     popoutPower
	closed    bool

	cursorPending bool // window thread, cleared by OnWake
	badgeHz       int
	badgeText     string
}

func targetPopoutWindowSize(frameW, frameH int, scale float32) (int, int) {
	ratio := design.PhoneWidthRatio
	if frameW > 0 && frameH > 0 {
		ratio = float32(frameW) / float32(frameH)
	}
	if scale <= 0 {
		scale = 1
	}
	if ratio <= 1 {
		winH := design.PopoutDefaultHeight
		screenH := float32(winH) - design.PopoutTitlebarHeight
		screenW := screenH * ratio
		if frameW > 0 && frameH > 0 {
			nativeW, nativeH := float32(frameW)/scale, float32(frameH)/scale
			if screenW > nativeW && screenH > nativeH {
				screenW, screenH = nativeW, nativeH
				winH = clampInt(roundWindowDimension(screenH+design.PopoutTitlebarHeight), design.PopoutMinHeight, design.DeviceWindowMaxHeight)
			}
		}
		winW := clampInt(roundWindowDimension(screenW+design.PopoutRailWidth), design.PopoutMinWidth, design.DeviceWindowMaxWidth)
		return winW, winH
	}
	winW := design.PopoutLandscapeWidth
	screenW := float32(winW) - design.PopoutRailWidth
	screenH := screenW / ratio
	winH := clampInt(roundWindowDimension(screenH+design.PopoutTitlebarHeight), design.PopoutMinHeight, design.DeviceWindowLandscapeMaxH)
	return winW, winH
}

func fitFullBleedScreen(area gfx.Rect, frameW, frameH int, scale float32) gfx.Rect {
	if area.Width <= 0 || area.Height <= 0 {
		return gfx.Rect{}
	}
	ratio := design.PhoneWidthRatio
	if frameW > 0 && frameH > 0 {
		ratio = float32(frameW) / float32(frameH)
	}
	if scale <= 0 {
		scale = 1
	}
	sw := area.Width
	sh := sw / ratio
	if sh > area.Height {
		sh = area.Height
		sw = sh * ratio
	}
	sx := float32(math.Round(float64((area.X+(area.Width-sw)*design.Half)*scale))) / scale
	sy := float32(math.Round(float64((area.Y+(area.Height-sh)*design.Half)*scale))) / scale
	return gfx.Rect{X: sx, Y: sy, Width: sw, Height: sh}
}

func (m *Model) openPopoutDevice(id string) bool {
	if m.windowOpener == nil {
		return false
	}
	device := m.deviceByID(id)
	if !m.canDisplay(device) {
		return false
	}
	if m.popouts == nil {
		m.popouts = make(map[string]*popoutDeviceWindow)
	}
	if existing, ok := m.popouts[id]; ok && !existing.closed {
		if existing.window != nil {
			existing.window.Show()
		}
		return true
	}

	pw := &popoutDeviceWindow{
		model:    m,
		deviceID: id,
		theme:    m.theme,
	}
	pw.init()
	w, h := targetPopoutWindowSize(0, 0, 1)
	cfg := pw.config(device.Name, w, h)
	win, err := m.windowOpener(cfg, &pw.canvas)
	if err != nil {
		pw.close()
		return false
	}
	pw.window = win
	m.popouts[id] = pw
	pw.syncStream()
	return true
}

func (pw *popoutDeviceWindow) init() {
	pw.view.model = pw.model
	// Auto-open starts in the manager. Its display producer must unbind
	// before the popout attaches to the same device.
	if pw.model.deviceView.bindings == nil {
		pw.model.deviceView.bindings = make(map[string]chan struct{})
	}
	pw.view.bindings = pw.model.deviceView.bindings
	pw.view.pixelScale = 1
	pw.view.input.send = func(events []*agentv1.InputEvent) {
		pw.enqueueInput(uiapi.DisplayInput{Events: events})
	}
	pw.view.textInput = native.TextInput{
		KeyReleases:        true,
		DisableIME:         false,
		HideNativeOverlays: true,
		OnEvent: func(e native.TextEvent) (native.TextState, error) {
			if (e.Kind == native.TextInsert || e.Kind == native.TextPaste) && e.Text != "" {
				pw.sendText(e.Text)
			}
			return native.TextState{}, nil
		},
	}
	pw.view.handlers = ui.Handlers{
		Role:    gfx.RoleTerminal,
		Pointer: pw.pointer,
		Key:     pw.key,
		Scroll:  pw.scroll,
		Text: func(native.TextInputContext) *native.TextInput {
			if !pw.view.focused || !pw.canInput(uiapi.InputKeyboard) {
				return nil
			}
			return &pw.view.textInput
		},
	}
	pw.view.draw = pw.paintScreen
}

func (pw *popoutDeviceWindow) device() *uiapi.Device {
	return pw.model.deviceByID(pw.deviceID)
}

func (pw *popoutDeviceWindow) canInput(capability string) bool {
	d := pw.device()
	return !pw.power.open && !pw.frozen && pw.view.stream != nil && pw.view.frame != nil && pw.view.err == "" && d != nil &&
		(d.State == "running" || d.State == "starting") && d.Capabilities[capability].Available
}

func (pw *popoutDeviceWindow) enqueueInput(input uiapi.DisplayInput) {
	if pw.view.stream == nil {
		return
	}
	if !pw.view.stream.input.push(input) {
		pw.view.err = "输入连接响应超时，请重新连接"
		pw.stopStream()
	}
}

func (pw *popoutDeviceWindow) sendText(text string) {
	d := pw.device()
	if text == "" || !pw.view.focused || pw.view.stream == nil || d == nil || d.State != "running" || d.Endpoint == "" {
		return
	}
	_ = pw.view.stream.input.enqueue(queuedInput{text: text, endpoint: d.Endpoint})
}

func (pw *popoutDeviceWindow) sendButton(name string) {
	d := pw.device()
	if d == nil {
		return
	}
	if name == "back" {
		if pw.canInput(uiapi.InputTouch) {
			pw.view.input.swipeBack()
		}
		return
	}
	if !d.Capabilities["button."+name].Available {
		return
	}
	if name == "home" || name == "multitask" || name == "lock" {
		pw.view.cancelTargetInput()
	}
	pw.enqueueInput(uiapi.DisplayInput{Button: name})
}

func (pw *popoutDeviceWindow) wake() {
	// Called by the stream worker. Invalidator is thread-safe after close.
	pw.invalid.Invalidate()
}

// Minimize and visibility notifications can overlap. A restore must not start
// a second producer while the window is still hidden (OnWake skips paint).
func (pw *popoutDeviceWindow) syncVisibility() {
	hidden := pw.minimized || pw.invisible
	if pw.view.hidden == hidden {
		return
	}
	pw.view.hidden = hidden
	pw.cursorPending = false
	if hidden && !pw.frozen && pw.view.bitmap.Pix == nil {
		// No canvas has seen this lease. A painted frame, by contrast,
		// must survive until its retained draw command is replaced.
		pw.view.retireFrame()
	}
	pw.syncStream()
}

func (pw *popoutDeviceWindow) syncStream() {
	if pw.closed || pw.view.hidden || pw.frozen {
		pw.stopStream()
		return
	}
	d := pw.device()
	if !pw.model.canDisplay(d) || d.BootIssue != "" || (d.State != "running" && d.State != "starting" && d.State != "paused") {
		pw.stopStream()
		pw.view.retireFrame()
		return
	}
	if pw.view.stream != nil || pw.view.err != "" {
		return
	}
	pw.view.stream = pw.view.newDisplayStream(pw.model.ctx, pw.model.backend.(uiapi.DisplayBackend), pw.deviceID, uint32(d.DisplayHz), pw.wake)
	pw.view.sequence = 0
	pw.view.freshFrame = false
	pw.view.input.sequence = 0
	pw.view.foregroundApp = ""
}

func (pw *popoutDeviceWindow) stopStream() {
	pw.dropOverview()
	if pw.view.stream != nil {
		pw.view.stream.stop()
		pw.view.stream = nil
	}
	send := pw.view.input.send
	pw.view.input.send = nil
	pw.view.input.reset()
	pw.view.input.send = send
	pw.view.focused, pw.view.pointerInside = false, false
}

func (pw *popoutDeviceWindow) drain() {
	pw.cursorPending = false
	v := &pw.view
	if v.stream == nil {
		return
	}
	u, ok := v.stream.take()
	if !ok {
		return
	}
	if u.HealthKnown {
		v.healthKnown, v.healthy = true, u.Healthy
	}
	if u.PixelsPerPoint > 0 {
		v.pixelsPerPoint = u.PixelsPerPoint
	}
	if u.Frame != nil {
		f := u.Frame.Frame
		if !validDisplayFrame(f) {
			releaseDisplayFrame(u.Frame)
			u.Err = errors.New("设备返回了无效的画面")
		} else if v.staleFrame(u.Frame) {
			releaseDisplayFrame(u.Frame)
		} else {
			isLandscape := f.Width > f.Height
			if !pw.adapted || pw.landscape != isLandscape {
				pw.adapted = true
				pw.landscape = isLandscape
				if pw.window != nil {
					tw, th := targetPopoutWindowSize(f.Width, f.Height, v.pixelScale)
					_ = pw.window.SetSize(tw, th)
				}
			}
			if v.frame == nil {
				v.revealAt = -1
			}
			v.retireFrame()
			v.frame, v.sequence = u.Frame, f.Revision
			v.frameID = pw.deviceID
			v.version++
			v.freshFrame = true
			m := pw.model
			if !m.showingOverview(pw.deviceID) {
				pw.dropOverview()
			} else if pw.preview == nil || time.Since(pw.previewAt) >= design.DetailPreviewInterval {
				m.wake()
			}
		}
	}
	if u.Err != nil {
		v.err = u.Err.Error()
		pw.stopStream()
	}
}

func (pw *popoutDeviceWindow) close() {
	if pw.closed {
		return
	}
	pw.closed = true
	pw.stopStream()
	pw.view.retireFrame()
	pw.view.releaseRetired()
	if pw.model.popouts != nil {
		delete(pw.model.popouts, pw.deviceID)
		pw.model.invalidator.Invalidate()
	}
}

func (pw *popoutDeviceWindow) config(title string, width, height int) native.Config {
	p := ui.NewPage(ui.PageConfig{View: pw.render, Theme: &pw.theme})
	cfg := p.Config(native.Config{
		Title:          title,
		Icon:           design.WindowIcon(),
		Width:          width,
		Height:         height,
		MinWidth:       design.PopoutMinWidth,
		MinHeight:      design.PopoutMinHeight,
		WindowMode:     native.WindowCustomTitlebar,
		TitlebarHeight: design.PopoutTitlebarHeight,
		Invalidator:    &pw.invalid,
		OnWake:         pw.drain,
		OnClosed:       pw.close,
		OnFileDrop:     pw.fileDrop,
		OnMinimize: func(minimized bool) {
			pw.minimized = minimized
			pw.syncVisibility()
		},
		OnVisibility: func(visible bool) {
			pw.invisible = !visible
			pw.syncVisibility()
		},
	})
	pw.bindPower(&cfg)
	cfg.WindowControls = func() native.WindowControlsStyle {
		pal := pw.model.palette
		return native.WindowControlsStyle{
			Foreground: pal.Text, Hover: pal.Hover, Pressed: pal.Pressed,
			Close: pal.Error, CloseForeground: design.White,
			Minimize: pw.model.tr("最小化"), Maximize: pw.model.tr("最大化"),
			Restore: pw.model.tr("还原"), CloseName: pw.model.tr("关闭"),
		}
	}
	// Exit and non-screen events have no screen target, so ui.Control cannot
	// clear the cursor on its own. Never steal a captured drag from the screen.
	pointer := cfg.OnPointer
	cfg.OnPointer = func(e gfx.PointerEvent) gfx.EventResult {
		res := pointer(e)
		if e.Kind == gfx.PointerExit || e.Target != pw.view.screenID && !e.Captured {
			if pw.view.pointerInside {
				pw.view.pointerInside = false
				res.Repaint = true
			}
			if e.Kind == gfx.PointerExit && !e.Captured {
				pw.view.input.cancelTouch()
			}
			if e.Kind == gfx.PointerDown && pw.view.focused {
				pw.view.releaseFocus()
			}
		}
		return res
	}
	paint := cfg.Paint
	cfg.Paint = func(canvas *gfx.Canvas, size gfx.Size) {
		pw.theme = pw.model.theme
		pw.now = canvas.Now()
		pw.view.pixelScale = canvas.PixelScale()
		paint(canvas, size)
		pw.view.releaseRetired()
	}
	return cfg
}

func firstIPAPath(paths []string) string {
	for _, p := range paths {
		if len(p) > 4 && (p[len(p)-4:] == ".ipa" || p[len(p)-4:] == ".IPA") {
			return p
		}
	}
	return ""
}

func (pw *popoutDeviceWindow) fileDrop(e gfx.FileDropEvent) gfx.EventResult {
	if pw.power.open || pw.frozen || e.Phase != gfx.FileDropDrop || len(e.Paths) == 0 {
		return gfx.EventResult{}
	}
	d := pw.device()
	if d == nil || d.State != "running" || !d.Capabilities["app.install"].Available {
		return gfx.EventResult{}
	}
	if path := firstIPAPath(e.Paths); path != "" {
		pw.model.run(uiapi.Request{Action: "install", ID: d.ID, Endpoint: d.Endpoint, Path: path, Launch: pw.model.launchAfter})
		return gfx.EventResult{Handled: true, Repaint: true}
	}
	return gfx.EventResult{}
}

func (pw *popoutDeviceWindow) pointer(e gfx.PointerEvent) gfx.EventResult {
	_, inside := normalizedPoint(pw.view.geometry.screen, e.X, e.Y)
	if e.Kind == gfx.PointerExit {
		inside = false
	}
	wasInside, previous := pw.view.pointerInside, pw.view.cursor
	pw.view.pointerInside = inside
	pw.view.cursor = gfx.Point{X: e.X, Y: e.Y}
	if e.Kind == gfx.PointerDown && e.Button == gfx.PointerButtonPrimary {
		if !inside {
			pw.view.releaseFocus()
			return gfx.EventResult{Handled: true, Repaint: true, Blur: true}
		}
		if e.Modifiers&gfx.ModifierAlt != 0 && !pw.canInput("input.pointer") && !pw.canInput(uiapi.InputMultitouch) {
			return gfx.EventResult{Handled: true, Repaint: true}
		}
		pw.view.focused = pw.canInput(uiapi.InputKeyboard)
	}
	handled := false
	if pw.canInput("input.pointer") {
		handled = pw.view.input.tablet(e, pw.view.geometry.screen)
	} else if pw.canInput(uiapi.InputTouch) {
		handled = pw.view.input.pointer(e, pw.view.geometry.screen)
	}
	// Dispatch every input immediately, but draw the latest touch cursor on
	// the same coalesced native wake as the guest frame, not per mouse packet.
	repaint := e.Kind != gfx.PointerMove || inside != wasInside || pw.view.err != ""
	if !repaint && inside && !pw.cursorPending && !pw.view.systemCursor && previous != pw.view.cursor && pw.canInput(uiapi.InputTouch) {
		pw.cursorPending = true
		pw.wake()
	}
	res := gfx.EventResult{Handled: handled, Repaint: repaint}
	if inside && e.Kind == gfx.PointerDown && e.Button == gfx.PointerButtonPrimary {
		res.Focus = pw.view.screenID
		res.Handled = true
	}
	return res
}

func (pw *popoutDeviceWindow) key(e gfx.KeyEvent) gfx.EventResult {
	if res := pw.handleShortcut(e); res.Handled {
		return res
	}
	if !pw.view.focused || !pw.canInput(uiapi.InputKeyboard) {
		return gfx.EventResult{}
	}
	return gfx.EventResult{Handled: pw.view.input.key(e)}
}

func (pw *popoutDeviceWindow) handleShortcut(e gfx.KeyEvent) gfx.EventResult {
	d := pw.device()
	if pw.power.open || pw.frozen || d == nil {
		return gfx.EventResult{}
	}
	if e.Key == gfx.KeyEscape && pw.view.focused {
		if !e.Release {
			pw.view.releaseFocus()
		}
		return gfx.EventResult{Handled: true, Repaint: true, Blur: true}
	}
	if e.Modifiers == gfx.ModifierAlt && e.Key == gfx.KeyLeft {
		if !e.Release && !e.Repeat {
			pw.sendButton("back")
		}
		return gfx.EventResult{Handled: true, Repaint: true}
	}
	if e.Modifiers == gfx.ModifierControl && matchCtrlLetter(e.Text, 's') {
		if !e.Release && !e.Repeat && pw.railReason(d, uiapi.GuestReady) == "" {
			pw.model.captureScreenshotFor(d)
		}
		return gfx.EventResult{Handled: true}
	}
	button := ""
	if e.Modifiers == gfx.ModifierControl|gfx.ModifierShift && matchCtrlLetter(e.Text, 'h') {
		button = "home"
		if pw.homeAt > 0 && pw.now-pw.homeAt <= design.DeviceHomeDouble {
			button = "multitask"
		}
	} else if e.Modifiers == gfx.ModifierControl {
		switch e.Key {
		case gfx.KeyUp:
			button = "volume_up"
		case gfx.KeyDown:
			button = "volume_down"
		case gfx.KeyLeft:
			button = "rotate_left"
		case gfx.KeyRight:
			button = "rotate_right"
		}
		if matchCtrlLetter(e.Text, 'l') {
			button = "lock"
		}
	}
	if button != "" && d.Capabilities["button."+button].Available {
		if !e.Release && !e.Repeat {
			pw.sendButton(button)
			if button == "home" {
				pw.homeAt = pw.now
			}
		}
		return gfx.EventResult{Handled: true, Repaint: true}
	}
	return gfx.EventResult{}
}

func (pw *popoutDeviceWindow) scroll(e gfx.ScrollEvent) gfx.EventResult {
	if !pw.canInput(uiapi.InputTouch) || pw.view.frame == nil {
		return gfx.EventResult{}
	}
	f := pw.view.frame.Frame
	// The first event starts tick's frame loop. Further wheel packets only
	// change its target and deadline; they need no synchronous paint.
	active := pw.view.input.wheel
	now := max(pw.now, pw.canvas.Now())
	handled := pw.view.input.scroll(e, pw.view.geometry.screen, f.Width, f.Height, pw.view.pixelsPerPoint, now)
	return gfx.EventResult{Handled: handled, Repaint: handled && !active}
}

func (pw *popoutDeviceWindow) render(c ui.C) {
	pw.now = c.Canvas().Now()
	pw.syncStream()
	if pw.view.input.tick(pw.now) {
		c.Canvas().RequestFrame()
	}
	d := pw.device()
	pal := pw.model.palette

	ui.Column(c.Part("popout-root")).Fill().Background(design.DeviceCanvas).Children(func() {
		// Minimal 34px draggable top chrome with clean single bottom hairline
		ui.Row(c.Part("popout-bar")).FillWidth().Height(design.PopoutTitlebarHeight).PadSides(design.Zero, design.S6, design.Zero, design.S12).Gap(design.S8).Items(ui.Center).Background(pal.Surface).MovesWindow().Children(func() {
			ui.Slot(c).Size(design.Icon18, design.Icon18).Draw(drawReimVMark)
			title := pw.deviceID
			if d != nil {
				title = d.Name
			}
			ui.Text(c, title).FontSize(design.FontCaption).Bold().Ellipsis().Shrink(1)
			if d != nil {
				statusText, statusColor, ledState := pw.statusBadge(d, pal)
				pw.model.led(c, ledState, false)
				ui.Text(c, statusText).FontSize(design.FontMicro).Color(statusColor).Mono()
			}
			ui.Spacer(c)
			ui.Slot(c).Width(design.ToolbarCaptionWidth).Height(design.PopoutTitlebarHeight)
		})
		ui.Slot(c).FillWidth().Height(design.Hairline).Background(pal.Hairline)

		// Full-bleed guest screen + tightly attached 42px right rail with bottom-right 3 nav keys
		ui.Row(c.Part("popout-body")).FillWidth().Grow(1).Children(func() {
			bounds := c.Bounds()
			vpW := max(design.One, bounds.Width-design.PopoutRailWidth-design.Hairline)
			vpH := max(design.One, bounds.Height-design.PopoutTitlebarHeight-design.Hairline)
			fw, fh := 0, 0
			if pw.view.frame != nil && pw.view.frame.Frame != nil {
				fw, fh = pw.view.frame.Frame.Width, pw.view.frame.Frame.Height
			}
			vpArea := gfx.Rect{X: design.Zero, Y: design.PopoutTitlebarHeight + design.Hairline, Width: vpW, Height: vpH}
			screenRect := fitFullBleedScreen(vpArea, fw, fh, pw.view.pixelScale)
			pw.view.area = vpArea
			pw.view.geometry = deviceGeometry{body: screenRect, screen: screenRect}
			ui.Stack(c.Part("popout-vp")).Grow(1).FillHeight().Clip().Background(design.DeviceCanvas).Children(func() {
				// The hit ID and the handler registration must use the same parent scope.
				pw.view.screenID = ui.ID(c.Part("popout-screen"))
				cursor := gfx.PointerCursorDefault
				if !pw.view.systemCursor && pw.canInput(uiapi.InputTouch) {
					cursor = gfx.PointerCursorHidden
				}
				ui.Control(c.Part("popout-screen"), pw.model.tr("设备画面"), &pw.view.handlers).Absolute().
					Left(screenRect.X).Top(screenRect.Y-vpArea.Y).
					Size(screenRect.Width, screenRect.Height).
					HitWith(pw.view.screenID, pw.model.tr("设备画面"), gfx.HitOptions{Role: gfx.RoleTerminal, Cursor: cursor}).
					Draw(pw.view.draw)
				pw.renderOverlay(c, d, screenRect, vpArea.Y)
			})

			ui.Slot(c).Width(design.Hairline).FillHeight().Background(pal.Hairline)
			pw.renderRightRail(c, d, vpH)
		})
	})
	pw.renderPower(c)
}

func (pw *popoutDeviceWindow) statusBadge(d *uiapi.Device, pal design.Palette) (string, gfx.Color, string) {
	if d.BootIssue != "" && d.State == "starting" {
		return pw.model.tr("启动失败"), pal.ErrorText, "failed"
	}
	if d.State == "starting" && pw.view.readyToPresent(pw.deviceID) {
		return pw.model.tr("画面已连接"), pal.RunningText, "running"
	}
	if d.State == "running" {
		if d.DisplayHz > 0 {
			if pw.badgeHz != d.DisplayHz {
				pw.badgeText = fmt.Sprintf("%d Hz", d.DisplayHz)
				pw.badgeHz = d.DisplayHz
			}
			return pw.badgeText, pal.RunningText, "running"
		}
		return pw.model.tr("运行中"), pal.RunningText, "running"
	}
	if d.State == "starting" {
		return pw.model.tr("正在启动"), pal.Accent, "starting"
	}
	if d.State == "paused" {
		return pw.model.tr("已暂停"), pal.PausedText, "paused"
	}
	if d.State == "failed" || d.State == "crashed" {
		return pw.model.tr(stateLabel(d.State)), pal.ErrorText, d.State
	}
	return pw.model.tr(stateLabel(d.State)), pal.Secondary, d.State
}

func (pw *popoutDeviceWindow) renderOverlay(c ui.C, d *uiapi.Device, screen gfx.Rect, topOffset float32) {
	if d == nil {
		return
	}
	// The guest owns the screen from the first frame, including early boot.
	// Do not put a spinner, title or synthetic progress bar over its pixels.
	label := ""
	switch d.State {
	case "paused":
		label = "已暂停 · 点击继续"
	case "stopped":
		label = "设备已停止"
	case "crashed", "failed":
		label = "设备意外停止"
	}
	if d.BootIssue == "root-mount" {
		label = "无法读取启动盘"
	} else if d.State == "stopping" {
		label = "正在关机"
	} else if pw.view.err != "" && isActiveDeviceState(d.State) {
		label = "画面连接已断开"
	}
	if canForceStopDevice(d) {
		label = "关机超时"
	}
	if label == "" {
		return
	}
	ui.Column(c).Absolute().Left(screen.X + design.S12).Top(screen.Y - topOffset).Width(max(design.Zero, screen.Width-design.S24)).Height(screen.Height).Center().Children(func() {
		ui.Column(c).PadX(design.S16).PadY(design.S12).Radius(design.RLG).Background(design.Black.WithAlpha(design.DarkOverlayAlpha)).Border(design.Hairline, design.White.WithAlpha(design.SelectionAlpha)).Center().Gap(design.S8).Children(func() {
			ui.Wrap(c, pw.model.tr(label)).FontSize(design.FontSmall).Bold().Color(design.White).TextCenter()
			if canForceStopDevice(d) {
				if ui.Button(c, pw.model.tr("强制关机")).Destructive().Small().Clicked() {
					c.After(pw.requestPower)
				}
			} else if d.BootIssue != "" && d.State == "starting" && d.Capabilities["stop"].Available {
				if ui.Button(c, pw.model.tr("关机")).Outline().Small().Disabled(pw.model.busy).Clicked() {
					pw.model.call(c, "stop", d.ID)
				}
			} else if label == "画面连接已断开" && ui.Button(c, pw.model.tr("重新连接")).Solid().Small().Clicked() {
				c.After(func() { pw.view.err = ""; pw.syncStream() })
			}
			if d.State == "paused" && d.Capabilities["resume"].Available && ui.Button(c, pw.model.tr("继续")).Solid().Small().Clicked() {
				pw.model.call(c, "resume", d.ID)
			}
			if (d.State == "stopped" || d.State == "crashed" || d.State == "failed") && d.Capabilities["start"].Available && ui.Button(c, pw.model.tr("启动")).Solid().Small().Clicked() {
				pw.model.call(c, "start", d.ID)
			}
		})
	})
}

func (pw *popoutDeviceWindow) paintScreen(d *ui.DrawContext) {
	v := &pw.view
	g := v.geometry
	d.Canvas.Fill(g.screen, design.Black)
	if v.frame == nil {
		// Never display the host's lock-screen clock in place of a guest frame.
		if device := pw.device(); device != nil && (device.State == "starting" || device.State == "running") && device.BootIssue == "" && v.err == "" {
			size := min(design.Icon64, g.screen.Width*design.Half)
			bounds := gfx.Rect{X: g.screen.X + (g.screen.Width-size)*design.Half, Y: g.screen.Y + g.screen.Height*design.Half - size, Width: size, Height: size}
			paintActivity(d.Canvas, bounds, "link", design.White, pw.model.settings.ReduceMotion || d.Canvas.ReduceMotion())
			label := g.screen
			label.Y += design.S24
			d.Canvas.LabelCenter(pw.model.tr("正在连接画面"), label, gfx.TextStyle{Size: design.FontBody, Color: design.White})
		}
		return
	}
	if v.bitmap.Pix == nil || v.bitmap.ID != v.screenID.Bits() {
		f := v.frame.Frame
		dirty, base := v.frameDamage()
		v.bitmap = gfx.Bitmap{
			Pix: f.BGRA, Width: f.Width, Height: f.Height, Stride: f.Stride,
			ID: v.screenID.Bits(), Version: v.version,
			Stream: f.Width*f.Height <= 16*1024*1024, Dirty: dirty, BaseVersion: base,
		}
		v.textures.bind(&v.bitmap, v.frame)
		v.bitmapStream = v.stream
	}
	d.Canvas.DrawBitmap(v.bitmap, g.screen)
	if pw.canInput(uiapi.InputTouch) {
		v.paintTouchCursor(d.Canvas)
	}
}

func (m *Model) closeAllPopouts() {
	for _, pw := range m.popouts {
		if pw != nil {
			pw.close()
			pw.window.Close()
		}
	}
}
