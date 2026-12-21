package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Kuddev/mujica-ui/gfx"
	"github.com/Kuddev/reimv/internal/design"
	"github.com/Kuddev/reimv/internal/uiapi"
)

func TestWizardDropdownKeepsGeometry(t *testing.T) {
	for _, width := range []int{design.MinWidth, 1024, 1280} {
		for _, name := range []string{"系统版本", "机型", "分辨率"} {
			t.Run(fmt.Sprintf("%d/%s", width, name), func(t *testing.T) {
				m := v2Scenario("wizard-config", "light")
				m.page, m.settingsSection = "settings", "引擎"
				m.form.Versions[0].Bytes = -1
				d := driver(t, m, width, 820)
				if err := d.Advance(time.Second); err != nil {
					t.Fatal(err)
				}
				get := func(label string) gfx.Rect {
					h, ok := a11yHighestHit(d.Snapshot(), label)
					if !ok {
						t.Fatalf("missing %s", label)
					}
					return h.Bounds
				}
				before := map[string]gfx.Rect{}
				for _, label := range []string{"设备名称", "系统版本", "机型", "分辨率", "均衡", "下一步"} {
					before[label] = get(label)
				}
				click(t, d, name)
				for _, dur := range []time.Duration{0, 50 * time.Millisecond, time.Second} {
					if err := d.Advance(dur); err != nil {
						t.Fatal(err)
					}
					for label, r := range before {
						if got := get(label); got != r {
							t.Fatalf("%s moved at %v from %+v to %+v", label, dur, r, got)
						}
					}
				}
				if name == "分辨率" {
					for _, v := range []string{"393 × 852 px", "786 × 1704 px", "1179 × 2556 px"} {
						get(v)
					}
				}
				if err := d.Key(gfx.KeyEscape, 0); err != nil {
					t.Fatal(err)
				}
				if err := d.Advance(time.Second); err != nil {
					t.Fatal(err)
				}
				for label, r := range before {
					if got := get(label); got != r {
						t.Fatalf("%s moved on dismiss from %+v to %+v", label, r, got)
					}
				}
			})
		}
	}
}

func TestEngineSettingsIgnoreForeignDownloads(t *testing.T) {
	m := v2Scenario("settings-engine", "light")
	m.state.Environment.OS, m.state.Environment.Arch = "windows", "amd64"
	m.state.Runtimes = []uiapi.Runtime{{ID: "ios-vphone-macos", Platform: "darwin / arm64", Version: "2.19.0", State: "available", CanDownload: true}}
	if r := m.iosRuntime(); r.ID != "" || r.CanDownload {
		t.Fatalf("offered wrong host package: %+v", r)
	}
	v := &m.state.Devices[0]
	v.Engine = uiapi.NativeIOSEngine
	v.RuntimePath = `E:\runtime`
	v.Capabilities["console.embed"] = uiapi.Capability{Available: true}
	d := driver(t, m, 1280, 820)
	if err := d.Advance(time.Second); err != nil {
		t.Fatal(err)
	}
	creationRequireText(t, d, "已配置")
	for _, l := range d.Snapshot().Labels {
		if strings.Contains(l.Value, "2.19.0") || l.Value == "需要下载" || l.Value == "下载" {
			t.Fatalf("unexpected engine label %q", l.Value)
		}
	}
	h, ok := a11yHighestHit(d.Snapshot(), "处理线程")
	if !ok || h.Bounds.Y > 420 {
		t.Fatalf("oversized engine card: %+v", h.Bounds)
	}
	m.state.Runtimes = append(m.state.Runtimes, uiapi.Runtime{ID: "ios-native-windows-amd64", Platform: "windows / amd64", State: "available", CanDownload: true}, uiapi.Runtime{ID: uiapi.NativeIOSEngine, Platform: "windows / amd64", State: "installed", Path: v.RuntimePath})
	if r := m.iosRuntime(); r.State != "installed" || r.Path != v.RuntimePath {
		t.Fatalf("ignored installed engine: %+v", r)
	}
	m.state.Devices = nil
	m.state.Runtimes = m.state.Runtimes[:2]
	if r := m.iosRuntime(); r.ID != "ios-native-windows-amd64" || !r.CanDownload {
		t.Fatalf("missing Windows recipe: %+v", r)
	}
}
