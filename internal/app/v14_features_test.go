package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	native "github.com/Kuddev/mujica-ui/app"
	"github.com/Kuddev/mujica-ui/gfx"
	"github.com/Kuddev/mujica-ui/headless"
	agentv1 "github.com/Kuddev/reimv/api/sinapis/agent/v1"
	"github.com/Kuddev/reimv/internal/design"
	"github.com/Kuddev/reimv/internal/uiapi"
)

func TestSwipeBackSynthesizesEdgeBackTouchGesture(t *testing.T) {
	i, events := inputRecorder(t)
	i.swipeBack()
	got := *events
	if len(got) < 3 {
		t.Fatalf("expected multi-step swipe gesture, got %d events", len(got))
	}
	first := got[0].GetTouch()
	last := got[len(got)-1].GetTouch()
	if first == nil || last == nil {
		t.Fatalf("missing touch payload: first=%v last=%v", first, last)
	}
	if first.Phase != agentv1.Touch_BEGIN || last.Phase != agentv1.Touch_END {
		t.Fatalf("unexpected touch phases: first=%v last=%v", first.Phase, last.Phase)
	}
	if last.X <= first.X+0.4 {
		t.Fatalf("edge-back swipe did not move right: startX=%.3f endX=%.3f", first.X, last.X)
	}
}

func TestDeviceRailBottomThreeNavigationKeysOrder(t *testing.T) {
	n := len(deviceButtons)
	if n < 3 {
		t.Fatalf("expected at least 3 buttons, got %d", n)
	}
	tail := []string{deviceButtons[n-3].name, deviceButtons[n-2].name, deviceButtons[n-1].name}
	want := []string{"back", "home", "multitask"}
	for idx := range want {
		if tail[idx] != want[idx] {
			t.Fatalf("bottom-right nav key[%d] = %q, want %q (all=%v)", idx, tail[idx], want[idx], tail)
		}
	}
}

func TestLinearInstallStageShowsOneDeviceAndPhase(t *testing.T) {
	for _, lang := range []string{"zh-CN", "en"} {
		t.Run(lang, func(t *testing.T) {
			m := configured(1)
			m.page = "tasks"
			m.settings.Language = lang
			task := &m.state.Tasks[0]
			task.DeviceID = m.state.Devices[0].ID
			task.Progress = .42
			d := driver(t, m, design.MinWidth, design.MinHeight)
			creationSettle(t, d)
			a11yCheckHitBounds(t, d.Snapshot())
			creationRequireText(t, d, m.state.Devices[0].Name)
			creationRequireText(t, d, m.tr(task.Steps[1].Name))
			creationRequireText(t, d, "02 / 05")
			creationRequireText(t, d, "42%")
			for _, label := range []string{"暂停", "取消", "日志"} {
				if hit, ok := a11yHighestHit(d.Snapshot(), m.tr(label)); !ok || hit.Disabled || hit.Bounds.Height <= 0 {
					t.Fatalf("missing action %q: %+v", label, hit)
				}
			}
			for _, label := range []string{"展开总进度", "展开任务 · " + task.Name, "任务列表"} {
				if _, ok := a11yHighestHit(d.Snapshot(), label); ok {
					t.Fatalf("unexpected disclosure/list control: %q", label)
				}
			}
			var percentages, rates int
			for _, l := range d.Snapshot().Labels {
				if l.Value == task.Name || l.Value == m.tr(task.Steps[2].Name) {
					t.Fatalf("unexpected task row or inactive step %q", l.Value)
				}
				if strings.Contains(l.Value, "%") {
					percentages++
				}
				if strings.Contains(l.Value, "/s") {
					rates++
				}
			}
			if percentages != 1 || rates != 1 {
				t.Fatalf("percentages=%d, speeds=%d", percentages, rates)
			}
		})
	}
}

func TestPopoutShortcutsAndBackGesture(t *testing.T) {
	m, _ := displayModel()
	pw := &popoutDeviceWindow{
		model:    m,
		deviceID: "device-0",
		theme:    m.theme,
	}
	pw.init()
	var events []*agentv1.InputEvent
	pw.view.input.send = func(batch []*agentv1.InputEvent) {
		events = append(events, batch...)
	}
	// Provide minimal live stream & frame so canInput(InputTouch) is true.
	pw.view.stream = &displayStream{}
	pw.view.frame = &uiapi.DisplayFrame{Frame: &uiapi.Frame{Width: 1179, Height: 2556}}

	res := pw.handleShortcut(gfx.KeyEvent{Key: gfx.KeyLeft, Modifiers: gfx.ModifierAlt})
	if !res.Handled {
		t.Fatal("Alt+Left shortcut was not handled in popout window")
	}
	if len(events) < 3 {
		t.Fatalf("Alt+Left did not synthesize swipe-back gesture: got %d events", len(events))
	}
	if events[0].GetTouch().GetPhase() != agentv1.Touch_BEGIN || events[len(events)-1].GetTouch().GetPhase() != agentv1.Touch_END {
		t.Fatalf("unexpected swipe-back touch phases in popout window")
	}
}

func TestOpenDeviceUsesPopoutWindowWhenOpenerBound(t *testing.T) {
	m, _ := displayModel()
	m.page = "detail"
	openedTitle := ""
	openedW, openedH := 0, 0
	m.SetWindowOpener(func(cfg native.Config, _ *gfx.Canvas) (*native.Window, error) {
		openedTitle = cfg.Title
		openedW, openedH = cfg.Width, cfg.Height
		return nil, nil
	})
	m.openDevice("device-0")
	if openedTitle != "iPhone 17 Pro" {
		t.Fatalf("popout window did not open: title=%q", openedTitle)
	}
	if openedW >= openedH || openedH != design.PopoutDefaultHeight {
		t.Fatalf("popout window should open in true portrait ratio, got %dx%d", openedW, openedH)
	}
	if m.page != "detail" {
		t.Fatalf("main window navigated away on popout open: page=%q", m.page)
	}
}

func TestV14CleanDetailAndQuickMicroSteppers(t *testing.T) {
	m := configured(1)
	m.page = "detail"
	m.selected = "device-0"
	m.state.Devices[0].Engine = uiapi.NativeIOSEngine
	m.state.Devices[0].State = "stopped"
	m.state.Devices[0].Resources = uiapi.Resources{CPUs: 4, MemoryGiB: 3, DiskGiB: 32}

	d := driver(t, m, 1280, 820)
	if err := d.Advance(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	click(t, d, "增加核数")
	click(t, d, "增加内存")
	if m.hwCPUs != 6 || m.hwMemGiB != 4 {
		t.Fatalf("micro steppers did not update draft: cpus=%d mem=%d", m.hwCPUs, m.hwMemGiB)
	}
}

func TestExportLinearAndPopoutScreenshots(t *testing.T) {
	outDir := os.Getenv("REIMV_EXPORT_LINEAR_SHOTS")
	if outDir == "" {
		t.Skip("set REIMV_EXPORT_LINEAR_SHOTS to export real Mujica review screenshots")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	captureCfg := func(name string, cfg native.Config, w, h int, advance time.Duration) {
		cfg.Width, cfg.Height = w, h
		sess, err := headless.Open(cfg, nil, headless.Options{Scale: 2})
		if err != nil {
			t.Fatalf("headless.Open(%s): %v", name, err)
		}
		defer sess.Close()
		if err := sess.Driver().Advance(advance); err != nil {
			t.Fatalf("Advance(%s): %v", name, err)
		}
		if err := sess.Screenshot(filepath.Join(outDir, name)); err != nil {
			t.Fatalf("Screenshot(%s): %v", name, err)
		}
	}

	makeInstallModel := func(appearance string) *Model {
		m := configured(2)
		m.settings.Appearance = appearance
		m.applyTheme()
		m.page = "tasks"
		m.state.Tasks[0] = uiapi.Task{
			ID: "task-linear", DeviceID: m.state.Devices[0].ID, Name: "iPhone 16 Pro · 首次准备",
			System: "ios", Version: "26.2", State: "running", Progress: 0.52,
			ETA: 12 * time.Minute, CanPause: true, CanCancel: true,
			Steps: []uiapi.Step{
				{ID: "s1", Name: "准备引擎", State: "completed"},
				{ID: "s2", Name: "下载 iOS 固件", State: "completed", Bytes: 5 << 30, Total: 5 << 30},
				{ID: "s3", Name: "下载系统组件", State: "completed", Bytes: 2 << 30, Total: 2 << 30},
				{ID: "s4", Name: "校验系统文件", State: "completed"},
				{ID: "s5", Name: "生成虚拟固件", State: "running", Detail: "构建设备引导镜像与 NVRAM 参数", Bytes: 620 << 20, Total: 1 << 30},
				{ID: "s6", Name: "恢复系统", State: "waiting"},
				{ID: "s7", Name: "安装组件", State: "waiting"},
				{ID: "s8", Name: "首次启动", State: "waiting"},
				{ID: "s9", Name: "完成设置", State: "waiting"},
			},
		}
		m.selectedTask = "task-linear"
		m.state.Devices[0].Name = "iPhone 16 Pro"
		m.state.Tasks[0].Steps[4].Rate = 49_200_000
		return m
	}

	// 1. Native Go linear install stage (dark, 4-layer exploded view)
	captureCfg("01-go-install-linear-dark.png", makeInstallModel("dark").Config(), 1160, 760, 400*time.Millisecond)

	// 2. Native Go linear install stage (light)
	captureCfg("02-go-install-linear-light.png", makeInstallModel("light").Config(), 1160, 760, 400*time.Millisecond)

	// 3. Native Go independent full-bleed portrait popout window with right toolbar + bottom 3 nav keys
	pm, _ := displayModel()
	pm.settings.Appearance = "dark"
	pm.applyTheme()
	pm.state.Devices[0].Name = "iPhone 16 Pro"
	pm.state.Devices[0].State = "running"
	pw := &popoutDeviceWindow{model: pm, deviceID: "device-0", theme: pm.theme, pinned: true}
	pw.init()
	pw.window = &native.Window{}
	pwW, pwH := targetPopoutWindowSize(0, 0, 1)
	captureCfg("03-go-popout-portrait-dark.png", pw.config("iPhone 16 Pro", pwW, pwH), pwW, pwH, 200*time.Millisecond)

	// 4. Native Go v14 clean detail page (light theme, stopped state with hardware micro-steppers)
	dm := configured(2)
	dm.settings.Appearance = "light"
	dm.applyTheme()
	dm.page = "detail"
	dm.selected = dm.state.Devices[0].ID
	dm.detailTab = "overview"
	dm.state.Devices[0].Name = "iPhone 16 Pro"
	dm.state.Devices[0].Version = "26.2"
	dm.state.Devices[0].Engine = uiapi.NativeIOSEngine
	dm.state.Devices[0].State = "stopped"
	dm.state.Devices[0].Display = "1179 × 2556 · 60 Hz"
	dm.state.Devices[0].DisplayScale, dm.state.Devices[0].DisplayHz = 3, 60
	dm.state.Devices[0].Resources = uiapi.Resources{CPUs: 4, MemoryGiB: 6, DiskGiB: 64}
	captureCfg("04-go-detail-v14-light.png", dm.Config(), 1160, 760, 400*time.Millisecond)
	for i, dt := range []time.Duration{time.Second, 25 * time.Second, 80 * time.Second} {
		boot := v2Scenario("detail", "light")
		boot.state.Devices[0].State = "starting"
		captureCfg([]string{"11-start.png", "12-water.png", "13-almost.png"}[i], boot.Config(), 1160, 760, dt)
	}
	captureCfg("05-empty.png", configured(0).Config(), 1160, 760, time.Second)
	deck := makeInstallModel("light")
	deck.state.Tasks = append(deck.state.Tasks,
		uiapi.Task{ID: "paused", Name: "iPhone 15", State: "paused", Progress: 0.28, CanResume: true, CanCancel: true},
		uiapi.Task{ID: "waiting", Name: "iPhone 14", State: "waiting"})
	captureCfg("06-task-deck.png", deck.Config(), 1160, 760, time.Second)
	captureCfg("07-compact-stage.png", makeInstallModel("light").Config(), design.MinWidth, design.MinHeight, time.Second)
	captureCfg("08-compact-device.png", v2Scenario("detail", "dark").Config(), design.MinWidth, design.MinHeight, time.Second)
	settings := configured(1)
	settings.page, settings.settingsSection = "settings", "引擎"
	settings.state.Devices[0].Engine = uiapi.NativeIOSEngine
	settings.state.Devices[0].RuntimePath = `E:\Sinapis\data\engines\components\ios-engine\example`
	settings.state.Devices[0].Capabilities["console.embed"] = uiapi.Capability{Available: true}
	settings.state.Runtimes = []uiapi.Runtime{{ID: "ios-vphone-macos", Platform: "darwin / arm64", Version: "2.19.0", State: "available", CanDownload: true}}
	captureCfg("09-engine.png", settings.Config(), 1280, 820, time.Second)
	settings.openWizard("")
	captureCfg("10-default-iphone.png", settings.Config(), 1280, 820, time.Second)
	captureCfg("15-about.png", v2Scenario("settings-about", "dark").Config(), 1280, 820, time.Second)
	checks := v2Scenario("onboarding-check", "dark")
	checks.state.Environment = nativeDoctorFixture()
	captureCfg("16-check.png", checks.Config(), 1280, 820, time.Second)
	for _, item := range []string{"CPU", "内存", "GPU", "计算资源", "存储", "图形", "网络", "渲染器", "组件"} {
		checks.state.Environment.Checks = append(checks.state.Environment.Checks, uiapi.Check{ID: item, Name: item, State: "ok", Detail: "可用"})
	}
	captureCfg("17-check-scroll.png", checks.Config(), 1280, 820, time.Second)
	install := makeInstallModel("light")
	install.state.Devices[0].State = "preparing"
	install.reindex()
	captureCfg("18-preparing.png", install.Config(), 1280, 820, time.Second)
}
