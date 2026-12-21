//go:build studio

package app

import (
	"fmt"
	"time"

	"github.com/Kuddev/mujica-ui/headless"
	"github.com/Kuddev/reimv/internal/design"
	"github.com/Kuddev/reimv/internal/uiapi"
)

// StudioOptions addresses a single frame of a native ReimV presentation.
// The caller owns the output path. No device or data directory is accepted.
type StudioOptions struct {
	Scene, Theme, Output           string
	Progress, Width, Height, Scale int
	At                             time.Duration
}

// RenderStudio never constructs a runtime backend, opens the user's library,
// or submits requests. Each frame starts with the same model and virtual clock
// so a single shot is independent of which frames were rendered before it.
func RenderStudio(o StudioOptions) error {
	if o.Scale < 1 || o.Scale > 2 || o.Width < design.MinWidth || o.Height < design.MinHeight || o.Width > 4096/o.Scale || o.Height > 2560/o.Scale {
		return fmt.Errorf("studio: invalid viewport %dx%d @%d", o.Width, o.Height, o.Scale)
	}
	if o.At < 0 || o.At > 24*time.Hour || o.Progress < 0 || o.Progress > 100 || (o.Theme != "light" && o.Theme != "dark") || o.Output == "" {
		return fmt.Errorf("studio: invalid time, progress, theme or output")
	}
	m := New(nil)
	defer m.Close()
	if err := m.studioScene(o); err != nil {
		return err
	}
	cfg := m.Config()
	cfg.Width, cfg.Height = o.Width, o.Height
	s, err := headless.Open(cfg, nil, headless.Options{Scale: float64(o.Scale)})
	if err != nil {
		return err
	}
	defer s.Close()
	// Pre-roll only the shell entrance. A completed card must have been visible
	// before completion, exactly as in the live task deck.
	if err = s.Driver().Advance(design.Startup + design.StartupDelay + design.Normal); err != nil {
		return err
	}
	if (o.Scene == "install" || o.Scene == "deck") && o.Progress == 100 {
		m.state.Tasks[0].State = "completed"
		if err = s.Frame(); err != nil {
			return err
		}
	}
	if err = s.Driver().Advance(o.At); err != nil {
		return err
	}
	return s.Screenshot(o.Output)
}

func (m *Model) studioScene(o StudioOptions) error {
	m.developer = false
	m.loading = false
	m.settings = uiapi.Settings{Language: "zh-CN", Appearance: o.Theme, Onboarded: true, CloseBehavior: "exit", DownloadSource: "auto", ProxyMode: "system"}
	m.state.Environment = uiapi.Environment{OS: "windows", Arch: "amd64", CPUs: 12, MemoryGiB: 32, FreeDiskGiB: 168, Checked: true}
	d := uiapi.Device{ID: "studio-phone", Name: "iPhone 16", Model: "iPhone 16", System: "ios", Engine: uiapi.NativeIOSEngine, Version: "26.6.2", State: "stopped", Display: "786 × 1704 · 60 Hz", DisplayScale: 2, DisplayHz: 60, Resources: uiapi.Resources{CPUs: 4, MemoryGiB: 6, DiskGiB: 64}, Capabilities: map[string]uiapi.Capability{"start": {Available: true}, "stop": {Available: true}}}
	switch o.Scene {
	case "install", "deck":
		m.page = "tasks"
		d.State, d.Progress = "preparing", float32(o.Progress)/design.Percent
		t := studioInstallTask(d, o.Progress)
		m.selectedTask = t.ID
		m.state.Tasks = []uiapi.Task{t}
		if o.Scene == "deck" {
			m.state.Tasks = append(m.state.Tasks, uiapi.Task{ID: "studio-next", Name: "iPhone 16 · 工作", State: "paused", Progress: .28, CanResume: true}, uiapi.Task{ID: "studio-last", Name: "iPhone 16 · 测试", State: "waiting"})
		}
	case "detail", "boot":
		m.page = "detail"
		if o.Scene == "boot" {
			d.State = "starting"
		}
	case "connect":
		m.page, d.State = "device", "running"
	case "library", "empty":
		m.loading = o.Scene == "library"
	case "about":
		m.page, m.settingsSection = "settings", "关于"
	case "scan", "checks":
		m.settings.Onboarded = false
		m.onboarding = 1
		if o.Scene == "scan" {
			m.busy = true
			m.lastRequest.Action = "doctor"
		} else {
			m.state.Environment.Checks = []uiapi.Check{
				{ID: "cpu", Name: "处理器", State: "ok", Detail: "12 核"},
				{ID: "mem", Name: "内存", State: "ok", Detail: "32 GB · 可用 18.4 GB"},
				{ID: "disk", Name: "磁盘空间", State: "ok", Detail: "可用 168 GB"},
				{ID: "gpu", Name: "图形", State: "ok", Detail: "图形驱动可用"},
			}
		}
	default:
		return fmt.Errorf("studio: unknown scene %q", o.Scene)
	}
	if m.page != "library" {
		m.selected = d.ID
		m.state.Devices = []uiapi.Device{d}
	}
	m.state.Settings = m.settings
	m.applyTheme()
	m.reindex()
	return nil
}

func studioInstallTask(d uiapi.Device, pct int) uiapi.Task {
	t := uiapi.Task{ID: "studio-install", DeviceID: d.ID, Name: d.Name + " · 首次准备", System: d.System, Version: d.Version, State: "running", Progress: d.Progress, CanPause: true, CanCancel: true}
	steps := []struct{ name, detail string }{
		{"准备引擎", "检查本机运行组件"}, {"下载 iOS 固件", "从 Apple 获取系统文件"}, {"下载系统组件", "获取配套组件"},
		{"校验系统文件", "核对文件大小和摘要"}, {"准备系统", "正在为这台 iPhone 准备系统文件"}, {"恢复系统", "写入虚拟磁盘"},
		{"安装组件", "配置客体服务"}, {"首次启动", "等待系统启动"}, {"完成设置", "保存设备配置"},
	}
	for i, s := range steps {
		step := uiapi.Step{ID: fmt.Sprintf("phase-%d", i), Name: s.name, Detail: s.detail, State: "waiting"}
		fraction := pct*len(steps) - 100*i
		switch {
		case fraction >= 100:
			step.State = "completed"
		case fraction >= 0:
			step.State = "running"
			if i == 1 || i == 2 {
				step.Total = 11_254_382_122
				if i == 2 {
					step.Total = 1_199_454_323
				}
				step.Bytes = step.Total * int64(fraction) / 100
				step.Rate = 49_200_000
				step.ETA = time.Duration((step.Total-step.Bytes)/int64(step.Rate)) * time.Second
			}
		}
		t.Steps = append(t.Steps, step)
	}
	return t
}
