package app

import (
	"errors"
	"fmt"
	native "github.com/Kuddev/mujica-ui/app"
	"github.com/Kuddev/mujica-ui/gfx"
	"github.com/Kuddev/mujica-ui/icons/lucide"
	"github.com/Kuddev/mujica-ui/ui"
	"github.com/Kuddev/reimv/internal/design"
	"github.com/Kuddev/reimv/internal/uiapi"
	"runtime"
	"strings"
	"time"
)

// Keep only presentation state: snapshots own the tasks and the log drawer
// has its own selection. Never retain pointers into a replaced snapshot.
type taskDeck struct {
	frontID                     string
	pageAt, leaveAt, enterUntil time.Duration
}

type taskDeckFrame struct {
	front, next   *uiapi.Task
	behind        int
	lift, arrival float32
	wake          time.Duration
}

func taskComplete(t *uiapi.Task) bool {
	return t.State == "completed" || t.State == "complete"
}

func (deck *taskDeck) frame(tasks []uiapi.Task, pageAt, now time.Duration, reduced bool) taskDeckFrame {
	var frame taskDeckFrame
	start := 0
	for i := range tasks {
		if tasks[i].ID == deck.frontID {
			start = i
			break
		}
	}
	// Walk from the current card, wrapping in snapshot order. A successful
	// task gets a short send-off only if it was the visible card this visit.
	for offset := range tasks {
		t := &tasks[(start+offset)%len(tasks)]
		if t.State == "cancelled" || t.State == "canceled" {
			continue
		}
		if taskComplete(t) {
			if deck.frontID == "" || t.ID != deck.frontID || deck.pageAt != pageAt {
				continue
			}
			if deck.leaveAt == 0 {
				deck.leaveAt = now + design.TaskCompletionHold
			}
			switch elapsed := now - deck.leaveAt; {
			case elapsed < 0:
				frame.wake = -elapsed
			case !reduced && elapsed < design.Slow:
				frame.lift = gfx.EaseStandard.At(float32(elapsed) / float32(design.Slow))
				frame.wake = design.FrameInterval
			default:
				deck.enterUntil = deck.leaveAt + design.Slow + design.Normal
				continue
			}
		}
		if frame.front == nil {
			frame.front = t
		} else {
			frame.behind++
			if frame.next == nil {
				frame.next = t
			}
		}
	}
	if frame.front == nil {
		*deck = taskDeck{}
		return frame
	}
	deck.frontID, deck.pageAt = frame.front.ID, pageAt
	if !taskComplete(frame.front) {
		deck.leaveAt = 0
		if !reduced && now < deck.enterUntil {
			frame.arrival = design.One - gfx.EaseStandard.At(design.One-float32(deck.enterUntil-now)/float32(design.Normal))
			frame.wake = design.FrameInterval
		} else {
			deck.enterUntil = 0
		}
	}
	return frame
}

func (m *Model) tasks(c ui.C) {
	if c.Bounds().Width >= design.LinearInstallBreakpoint {
		m.title(c, "任务", "")
	}
	frame := m.taskDeck.frame(m.state.Tasks, m.pageEnterAt, m.now, m.settings.ReduceMotion || c.Canvas().ReduceMotion())
	task := frame.front
	if task == nil {
		ui.Column(c).Fill().Center().Gap(design.S12).Children(func() {
			ui.Icon(c, lucide.Download).Size(design.Icon24, design.Icon24).Color(m.palette.Tertiary)
			ui.Text(c, m.tr("没有进行中的任务")).FontSize(design.FontH2).Bold()
			ui.Wrap(c, m.tr("创建设备后，下载与安装进度会显示在这里。")).FontSize(design.FontBody).Color(m.palette.Secondary).TextCenter()
		})
		return
	}
	if frame.wake > 0 {
		c.Canvas().RequestFrameIn(frame.wake)
	}
	// Keep the card centered when the last item behind it disappears. Error
	// details and user-action guides can scroll without shrinking the stage.
	ui.Scroll(c.Key(task.ID)).Fill().Center().Pad(design.S12).Children(func() {
		deck := ui.Column(c).FillWidth().MaxWidth(design.LinearInstallMaxWidth)
		if frame.next == nil {
			deck.PadBottom(design.S64)
		}
		deck.Children(func() {
			m.taskCard(c, frame)
			if next := frame.next; next != nil {
				label := fmt.Sprintf(m.tr("下一台：%s · 还有 %d 项"), m.taskDeviceName(next), frame.behind)
				b := ui.ButtonBase(c.Part("next-task"), label).FillWidth().Height(design.S64).PadTop(design.S32).
					Center().Disabled(taskComplete(task)).Focus(ui.Look{}.Ring(design.FocusWidth, m.palette.Accent))
				b.Children(func() {
					ui.Text(c, label).FontSize(design.FontCaption).Color(m.palette.Secondary).Ellipsis().TextCenter()
				})
				if b.Clicked() {
					c.After(func() { m.taskDeck.frontID = next.ID })
				}
			}
			if !taskComplete(task) && (task.ActionRequired != nil || task.Error != "") {
				ui.Column(c).FillWidth().PadTop(design.S12).Gap(design.S12).Children(func() { m.taskFeedback(c, task) })
			}
		})
	})
}

func (m *Model) taskCard(c ui.C, frame taskDeckFrame) {
	// Only draw the surfaces behind the current task, never duplicate controls.
	ui.Column(c).FillWidth().Draw(func(dc *ui.DrawContext) {
		for layer := min(frame.behind, 2); layer > 0; layer-- {
			depth := float32(layer) - frame.lift
			r := dc.Rect
			inset := design.LinearInstallStackLayerInsetX * depth
			r.X += inset
			r.Width -= design.Two * inset
			r.Y += design.LinearInstallStackLayerStepY * depth
			m.paintTaskCard(dc.Canvas, r)
		}
	}).Children(func() {
		exit := gfx.VisualTransform{Translate: gfx.Point{Y: -design.S32 * frame.lift}, Fade: true, Opacity: design.One - frame.lift}
		ui.Column(c).FillWidth().Transform(exit).Draw(func(dc *ui.DrawContext) {
			m.paintTaskCard(dc.Canvas, dc.Rect)
		}).Children(func() {
			enter := gfx.VisualTransform{Translate: gfx.Point{Y: design.S8 * frame.arrival}, Fade: true, Opacity: design.One - frame.arrival}
			ui.Column(c).FillWidth().Transform(enter).Children(func() {
				m.taskIdentity(c, frame.front)
				ui.Slot(c).FillWidth().Height(design.Hairline).Background(m.palette.Hairline)
				pad := design.S32
				if c.Bounds().Width < design.LinearInstallBreakpoint {
					pad = design.S12
				}
				ui.Column(c).FillWidth().PadX(design.S16).PadY(pad).Gap(design.S8).Draw(func(dc *ui.DrawContext) {
					paintBlueprintGrid(dc.Canvas, dc.Rect, m.palette)
				}).Children(func() { m.linearInstallStage(c, frame.front) })
			})
		})
	})
}

func (m *Model) taskIdentity(c ui.C, t *uiapi.Task) {
	ui.Row(c).FillWidth().PadX(design.S20).Height(design.S48).Gap(design.S12).Items(ui.Center).Children(func() {
		ui.Text(c, m.taskDeviceName(t)).FontSize(design.FontH3).Bold().Shrink(1).Ellipsis()
		if t.Version != "" && c.Bounds().Width >= design.LinearInstallBreakpoint {
			ui.Text(c, shortOS(t.Version, t.System)).FontSize(design.FontCaption).Color(m.palette.Secondary).Ellipsis().Shrink(1)
		}
		ui.Spacer(c)
		label, ink := stateLabel(t.State), m.palette.Secondary
		switch {
		case taskComplete(t):
			ink = m.palette.RunningText
		case t.State == "failed":
			label, ink = "失败", m.palette.ErrorText
		case t.ActionRequired != nil:
			label, ink = "需要处理", m.palette.PausedText
		case t.State == "paused":
			ink = m.palette.PausedText
		case t.State == "waiting":
			label = "等待"
		case t.State == "running":
			label, ink = "进行中", m.palette.Accent
		}
		ui.Text(c, m.tr(label)).Color(ink).FontSize(design.FontCaption)
	})
}

func (m *Model) paintTaskCard(c *gfx.Canvas, r gfx.Rect) {
	for _, shadow := range design.Shadow(2, m.palette.Dark) {
		c.Shadow(r, design.RXL, shadow.Style, shadow.Color)
	}
	c.RoundedBorder(r, design.RXL, design.Hairline, m.palette.Hairline, m.palette.Surface)
}

func (m *Model) taskDeviceName(task *uiapi.Task) string {
	if task.DeviceID != "" {
		if d := m.deviceByID(task.DeviceID); d != nil && d.Name != "" {
			return d.Name
		}
	}
	name := strings.TrimSuffix(strings.TrimSuffix(task.Name, " · 首次准备"), " · 首次置备")
	if name == "" {
		return task.DeviceID
	}
	return name
}

func isTaskRestart(action string) bool {
	return action == "task.retry" || action == "task.resume"
}

func (m *Model) taskRestartBlocked(id string) bool {
	for _, op := range m.bgOps {
		if op.taskID == id && isTaskRestart(op.action) {
			return true
		}
	}
	// The short control RPC may have finished before a queued second click.
	for i := range m.state.Tasks {
		task := &m.state.Tasks[i]
		if task.ID == id {
			return taskComplete(task) || (task.State == "running" && task.ActionRequired == nil)
		}
	}
	return false
}

func (m *Model) taskFeedback(c ui.C, task *uiapi.Task) {
	if task.ActionRequired != nil {
		guide := task.ActionRequired
		m.panel(c, func() {
			ui.Wrap(c, m.tr(guide.Title)).FillWidth().FontSize(design.FontH2).Bold()
			for i, text := range guide.Steps {
				ui.Wrap(c, fmt.Sprintf("%d. %s", i+1, m.tr(text))).FillWidth()
			}
			pending := isTaskRestart(guide.Action) && m.taskRestartBlocked(task.ID)
			if ui.Button(c, m.tr("我已完成")).Solid().Disabled(pending).Clicked() {
				m.call(c, guide.Action, task.ID)
			}
		})
	}
	if task.Error != "" {
		m.callout(c, m.formatFeedbackDetail(task.Error))
	}
}

func (m *Model) taskActions(c ui.C, task *uiapi.Task) {
	ui.Row(c).FillWidth().Height(design.ButtonS).Center().Gap(design.S4).Children(func() {
		if taskComplete(task) {
			return
		}
		// An interrupted provision can advertise both resume and retry.
		switch {
		case task.CanResume && (task.State != "failed" || !task.CanRetry):
			if ui.Button(c, m.tr("继续")).Outline().Small().Disabled(m.taskRestartBlocked(task.ID)).Clicked() {
				m.call(c, "task.resume", task.ID)
			}
		case task.CanRetry:
			if ui.Button(c, m.tr("重试")).Outline().Small().Disabled(m.taskRestartBlocked(task.ID)).Clicked() {
				m.call(c, "task.retry", task.ID)
			}
		case task.CanPause:
			if ui.Button(c, m.tr("暂停")).Outline().Small().Clicked() {
				c.After(func() { m.pauseTaskByID(task.ID) })
			}
		}
		if task.CanCancel && ui.Button(c, m.tr("取消")).Ghost().Small().Clicked() {
			c.After(func() { m.cancelTaskByID(task.ID) })
		}
		if ui.Button(c, m.tr("日志")).Icon(lucide.Terminal).IconOnly().Ghost().Small().Tooltip(m.tr("查看日志")).Clicked() {
			c.After(func() { m.selectedTask = task.ID; m.logsOpen = true })
		}
	})
}

func (m *Model) currentTask() *uiapi.Task {
	for i := range m.state.Tasks {
		if m.state.Tasks[i].ID == m.selectedTask {
			return &m.state.Tasks[i]
		}
	}
	if len(m.state.Tasks) > 0 {
		return &m.state.Tasks[len(m.state.Tasks)-1]
	}
	return nil
}
func (m *Model) formatStepETA(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	if d < time.Minute {
		return fmt.Sprintf(m.tr("约 %d 秒"), max(1, int(d.Round(time.Second)/time.Second)))
	}
	if d < time.Hour {
		return fmt.Sprintf(m.tr("约 %d 分钟"), int(d.Round(time.Minute)/time.Minute))
	}
	hours := int(d / time.Hour)
	mins := int((d % time.Hour) / time.Minute)
	return fmt.Sprintf(m.tr("约 %d 小时 %d 分钟"), hours, mins)
}

func (m *Model) logDrawer(c ui.C) {
	ui.Drawer(c, &m.logsOpen, m.tr("日志"), ui.DrawerSpec{Size: design.SheetWidth, TopInset: design.TitlebarHeight}, func() {
		ui.Row(c).FillWidth().Gap(design.S8).Items(ui.Center).Children(func() {
			ui.TextField(c, &m.logQuery, m.tr("搜索日志"), m.tr("搜索")).Grow(1)
			errBtn := ui.Button(c, m.tr("仅错误")).Small()
			if m.logErrorsOnly {
				errBtn.Tonal()
			} else {
				errBtn.Ghost()
			}
			if errBtn.Clicked() {
				c.After(func() { m.logErrorsOnly = !m.logErrorsOnly })
			}
		})
		task := m.currentTask()
		if task == nil || len(task.Logs) == 0 {
			ui.Wrap(c, known(m.detail)).FillWidth().FontSize(design.FontMono).Mono()
			return
		}
		if m.logTaskID != task.ID {
			m.logFollow = true
			m.lastLogCount = -1
			m.logTaskID = task.ID
		}
		query := strings.ToLower(strings.TrimSpace(m.logQuery))
		filtered := make([]uiapi.Log, 0, len(task.Logs))
		for _, line := range task.Logs {
			lower := strings.ToLower(line.Text)
			if m.logErrorsOnly && !strings.Contains(lower, "error") && !strings.Contains(lower, "fail") && !strings.Contains(lower, "warn") {
				continue
			}
			if query != "" && !strings.Contains(lower, query) {
				continue
			}
			filtered = append(filtered, line)
		}
		if len(filtered) == 0 {
			ui.Wrap(c, m.tr("没有匹配的日志记录")).FillWidth().FontSize(design.FontSmall).Color(m.palette.Tertiary)
			return
		}
		if m.logFollow && m.lastLogCount != len(filtered) {
			m.logList.ScrollToEnd()
		}
		m.lastLogCount = len(filtered)
		ui.List(c, &m.logList, len(filtered), func(row ui.ListRow) {
			line := filtered[row.Index]
			row.Element.PadY(design.S4).Children(func() {
				color := m.palette.Secondary
				lower := strings.ToLower(line.Text)
				if strings.Contains(lower, "error") || strings.Contains(lower, "fail") {
					color = m.palette.ErrorText
				} else if strings.Contains(lower, "warn") {
					color = m.palette.PausedText
				}
				prefix := ""
				if !line.At.IsZero() {
					prefix = line.At.Local().Format("15:04:05") + "  "
				}
				ui.Wrap(row.C, prefix+line.Text).FillWidth().FontSize(design.FontMono).LineHeight(design.LineMono).Mono().Color(color)
			})
		}).Fill().Label(m.tr("日志"))
		_, last := m.logList.Visible()
		if last < len(filtered)-1 {
			m.logFollow = false
		}
	}, func() {
		copyLabel := m.tr("复制全部")
		if m.logCopiedAt > 0 && m.now-m.logCopiedAt < design.SavedHold {
			copyLabel = m.tr("已复制")
			c.Canvas().RequestFrameIn(design.SavedHold - (m.now - m.logCopiedAt))
		}
		if ui.Button(c, copyLabel).Icon(lucide.Copy).Ghost().Small().Clicked() {
			c.After(func() {
				if task := m.currentTask(); task != nil && len(task.Logs) > 0 {
					var b strings.Builder
					for _, l := range task.Logs {
						if !l.At.IsZero() {
							b.WriteString(l.At.Local().Format("15:04:05"))
							b.WriteString("  ")
						}
						b.WriteString(l.Text)
						b.WriteByte('\n')
					}
					if err := native.SetClipboardText(b.String()); err != nil {
						m.toasts.Show(m.tr("复制失败"), err.Error(), ui.ToastError)
					} else {
						m.logCopiedAt = m.now
					}
				}
			})
		}
		followBtn := ui.Button(c, m.tr("跟随最新")).Small()
		if m.logFollow {
			followBtn.Tonal()
		} else {
			followBtn.Ghost()
		}
		if followBtn.Clicked() {
			c.After(func() {
				m.logFollow = !m.logFollow
				if m.logFollow {
					m.logList.ScrollToEnd()
				}
			})
		}
		ui.Spacer(c)
		if ui.Button(c, m.tr("导出…")).Ghost().Clicked() {
			c.After(m.exportDiagnostics)
		}
	})
}
func (m *Model) runtimes(c ui.C) {
	m.title(c, "引擎", "运行设备所需的组件，按需下载与更新。")
	ui.Scroll(c).Fill().Gap(design.S32).Children(func() {
		ui.Row(c).FillWidth().Gap(design.S20).Children(func() {
			for _, system := range []string{"ios", "macos"} {
				m.engineCard(c, system)
			}
		})
		ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
			ui.Text(c, m.tr("环境检测")).FontSize(design.FontH2).Bold()
			ui.Spacer(c)
			if ui.Button(c, m.tr("重新检测")).Ghost().Small().Disabled(m.busy).Clicked() {
				m.call(c, "doctor", "")
			}
		})
		m.panel(c, func() {
			for _, check := range m.state.Environment.Checks {
				m.checkRow(c, check)
			}
		})
	})
}
func (m *Model) engineCard(c ui.C, system string) {
	if !releasedSystem(system) {
		return
	}
	name, description := "iOS 引擎", "用于在这台电脑上运行 iPhone。"
	if system == "macos" {
		name, description = "macOS 引擎", "在本机运行 macOS 的硬件虚拟化与显卡加速组件。"
	}
	entry := m.iosRuntime()
	ui.Column(c.Key(system)).FillWidth().Pad(design.S20).Gap(design.S12).Radius(design.RGroup).Background(m.palette.Surface).Border(design.Hairline, m.palette.Hairline).Children(func() {
		ui.Row(c).FillWidth().Gap(design.S12).Items(ui.Center).Children(func() {
			ui.Column(c).Size(design.Icon40, design.Icon40).Radius(design.RNav).Background(design.OSAccent[system].WithAlpha(design.SelectionAlpha)).Center().Children(func() {
				icon := lucide.Smartphone
				if system == "macos" {
					icon = lucide.Monitor
				}
				ui.Icon(c, icon).Size(design.SpecChipHeight, design.SpecChipHeight).Color(design.OSAccent[system])
			})
			ui.Text(c, m.tr(name)).FontSize(design.FontLead).Bold().Grow(1)
			state, color := runtimeLabel(entry.State), m.palette.Secondary
			if entry.CanUpdate {
				state = "可更新"
			} else if entry.State == "installed" || entry.State == "configured" {
				color = m.palette.RunningText
			}
			ui.Text(c, m.tr(state)).FontSize(design.FontCaption).Color(color)
		})
		ui.Wrap(c, m.tr(description)).FillWidth().FontSize(design.FontSmall).Color(m.palette.Secondary)
		ui.Row(c).FillWidth().Gap(design.S8).Items(ui.Center).Children(func() {
			info := ""
			if entry.Bytes > 0 {
				info = sizeLabel(entry.Bytes)
			}
			ui.Text(c, info).FontSize(design.FontCaption).Color(m.palette.Secondary).Grow(1).Ellipsis()
			if entry.CanDownload && (entry.State == "available" || entry.State == "partial") {
				label := m.tr("下载")
				if entry.State == "partial" {
					label = m.tr("继续下载")
				}
				if ui.Button(c, label).Solid().Small().Disabled(m.busy).Clicked() {
					m.call(c, "runtime", entry.ID)
				}
			}
			if ui.Button(c, m.tr("详细信息")).Ghost().Small().Clicked() {
				c.After(func() { m.engineSelected = name; m.engineOpen = true })
			}
		})
	})
}

// Download recipes describe archives, not installations. Never offer an
// unrelated platform's recipe just because its title happens to contain iOS.
func (m *Model) iosRuntime() uiapi.Runtime {
	osName, arch := m.state.Environment.OS, m.state.Environment.Arch
	if osName == "" {
		osName = runtime.GOOS
	}
	if arch == "" {
		arch = runtime.GOARCH
	}
	platform := osName + "-" + arch
	id := "ios-native-" + platform
	if osName == "darwin" {
		id = "ios-vphone-macos"
	}
	result := uiapi.Runtime{Platform: osName + " / " + arch, State: "unknown"}
	for _, entry := range m.state.Runtimes {
		if entry.ID != id && entry.ID != uiapi.NativeIOSEngine {
			continue
		}
		if entry.Platform != "" && entry.Platform != result.Platform && entry.Platform != platform {
			continue
		}
		if entry.Platform == "" {
			entry.Platform = result.Platform
		}
		if entry.State == "installed" {
			return entry
		}
		if entry.ID == id {
			result = entry
		}
	}
	// Older daemons only return the archive catalog. A configured display
	// backend is useful evidence, but not a verified installation or version.
	for _, d := range m.state.Devices {
		if d.System == "ios" && d.Engine == uiapi.NativeIOSEngine && d.RuntimePath != "" && d.Capabilities["console.embed"].Available {
			return uiapi.Runtime{ID: d.Engine, Platform: platform, State: "configured", Path: d.RuntimePath}
		}
	}
	return result
}

func runtimeLabel(state string) string {
	switch state {
	case "configured":
		return "已配置"
	case "unknown":
		return "按需准备"
	case "downloaded":
		return "已下载"
	case "partial":
		return "已暂停"
	case "installed":
		return "已就绪"
	case "downloading":
		return "下载中"
	case "available":
		return "需要下载"
	}
	return "需要准备"
}
func checkName(name string) string {
	lower := strings.ToLower(name)
	switch {
	case strings.Contains(lower, "whp") || strings.Contains(lower, "hyper-v"):
		return "Windows 虚拟化平台"
	case strings.Contains(lower, "wsl"):
		return "Linux 子系统（WSL 2）"
	case strings.Contains(lower, "kvm") || strings.Contains(lower, "hypervisor"):
		return "硬件虚拟化"
	case strings.Contains(lower, "vulkan"):
		return "显卡"
	case strings.Contains(lower, "内存"):
		return "内存"
	case strings.Contains(lower, "磁盘"):
		return "磁盘空间"
	}
	return name
}
func publicDetail(value string) string {
	for _, technical := range []string{"vphone-linux", "reims-vgpu", "QEMU", "TCG", "WHP", "WSL2"} {
		value = strings.ReplaceAll(value, technical, "引擎")
	}
	return value
}
func (m *Model) exportDiagnostics() {
	path, err := native.SaveFile(native.SaveFileOptions{Title: m.tr("导出诊断包"), SuggestedName: fmt.Sprintf("reimv-diagnostics-%s.zip", time.Now().Format("20060102-150405")), DefaultExtension: "zip", Filters: []native.FileFilter{{Name: "ZIP", Pattern: "*.zip"}}})
	if errors.Is(err, native.ErrCanceled) {
		return
	}
	if err != nil {
		m.failed, m.detail = true, err.Error()
		return
	}
	m.run(uiapi.Request{Action: "diagnostics", Path: path})
}
