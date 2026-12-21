package app

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	native "github.com/Kuddev/mujica-ui/app"
	"github.com/Kuddev/mujica-ui/gfx"
	agentv1 "github.com/Kuddev/reimv/api/sinapis/agent/v1"
	"github.com/Kuddev/reimv/internal/design"
	"github.com/Kuddev/reimv/internal/uiapi"
)

func railDriver(t *testing.T, height int) (*popoutDeviceWindow, *native.Driver, *displayFixture) {
	t.Helper()
	m, backend := displayModel()
	t.Cleanup(m.Close)
	d := &m.state.Devices[0]
	d.Capabilities["button.volume_up"] = uiapi.Capability{Reason: "Volume not supported"}
	d.Capabilities["snapshot"] = uiapi.Capability{Available: true}
	d.Capabilities["stop"] = uiapi.Capability{Available: true}
	pw := &popoutDeviceWindow{model: m, deviceID: d.ID, theme: m.theme}
	pw.init()
	m.popouts = map[string]*popoutDeviceWindow{d.ID: pw}
	driver, err := native.NewDriver(pw.config("Test phone", design.PopoutMinWidth, height), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { driver.Close() })
	return pw, driver, backend
}

func TestPopoutRailLayout(t *testing.T) {
	for _, height := range []int{design.PopoutDefaultHeight, design.PopoutMinHeight} {
		pw, d, backend := railDriver(t, height)
		backend.updates <- uiapi.DisplayUpdate{Frame: &uiapi.DisplayFrame{Frame: displayTestFrame(1)}}
		pumpDisplay(t, d, func() bool { return pw.view.frame != nil })
		labels := []string{"音量 +", "音量 −", "旋转", "截图", "安装 IPA"}
		compact := height == design.PopoutMinHeight
		if !compact {
			labels = append(labels, "定格实机帧", "快捷快照")
		}
		labels = append(labels, "控制中心", "主窗口")
		if !compact {
			labels = append(labels, "锁定或唤醒", "重启设备", "关机并关闭窗口", "窗口置顶")
		}
		labels = append(labels, "更多", "上一级", "主屏幕", "多任务")
		snapshot := d.Snapshot()
		bottom := design.PopoutTitlebarHeight
		for _, label := range labels {
			h, ok := a11yHighestHit(snapshot, label)
			if !ok || h.Bounds.Y < bottom || h.Bounds.Height < design.PopoutToolCompactSize || h.Bounds.X < design.PopoutMinWidth-design.PopoutRailWidth {
				t.Fatalf("height %d: missing or overlapping %s %+v (previous bottom %.1f)", height, label, h.Bounds, bottom)
			}
			bottom = h.Bounds.Y + h.Bounds.Height
			if label == "音量 +" && (!h.Disabled || !strings.Contains(h.Hint, "Volume not supported")) {
				t.Fatalf("unsupported tool not explained: %+v", h)
			}
			if (label == "主屏幕" || label == "控制中心" || label == "重启设备" || label == "关机并关闭窗口") && h.Disabled {
				t.Fatalf("unexpectedly disabled: %s", label)
			}
		}
		if bottom > float32(height) || bottom < float32(height)-design.S12 {
			t.Fatalf("navigation not anchored to bottom: %.1f / %d", bottom, height)
		}
		if compact {
			click(t, d, "更多")
			if err := d.Advance(time.Second); err != nil {
				t.Fatal(err)
			}
			for _, label := range []string{"定格实机帧", "快捷快照", "锁定或唤醒", "重启设备", "关机并关闭窗口", "窗口置顶"} {
				if _, ok := a11yHighestHit(d.Snapshot(), label); !ok {
					t.Fatalf("missing overflow tool: %s", label)
				}
			}
		}
		pw.model.selected = "other-device"
		click(t, d, "快捷快照")
		r := pw.model.lastRequest
		if r.ID != pw.deviceID || r.Action != "snapshot.create" || !r.SnapshotLive || r.SnapshotCold || r.Name == "" || pw.model.selected != "other-device" {
			t.Fatalf("bad quick snapshot: %+v", r)
		}
	}
}

func TestPopoutRailFreezeAndResume(t *testing.T) {
	pw, d, backend := railDriver(t, design.PopoutDefaultHeight)
	var released atomic.Int32
	f := displayTestFrame(1)
	backend.updates <- uiapi.DisplayUpdate{Frame: &uiapi.DisplayFrame{Frame: f, Release: func() { released.Add(1) }}}
	pumpDisplay(t, d, func() bool { return pw.view.frame != nil })
	oldStream := pw.view.stream
	pw.view.focused = true
	click(t, d, "定格实机帧")
	select {
	case <-oldStream.done:
	case <-time.After(2 * time.Second):
		t.Fatal("freeze did not stop the live stream")
	}
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	still := pw.view.frame
	if !pw.frozen || still == nil || still.Release != nil || still.Descriptor != nil || still.Frame == f || &still.Frame.BGRA[0] == &f.BGRA[0] || released.Load() != 1 {
		t.Fatalf("still does not own its pixels or lease count = %d", released.Load())
	}
	if pw.view.stream != nil || pw.view.focused || pw.canInput(uiapi.InputTouch) || pw.canInput(uiapi.InputKeyboard) {
		t.Fatal("frozen viewport still accepts input")
	}
	click(t, d, "主屏幕")
	click(t, d, "控制中心")
	pw.handleShortcut(gfx.KeyEvent{Modifiers: gfx.ModifierAlt, Key: gfx.KeyLeft})
	pw.sendText("blocked")
	if pw.view.input.sequence != 0 || len(backend.inputs) != 0 {
		t.Fatal("frozen frame sent input")
	}
	click(t, d, "切回实时画面")
	if pw.frozen || pw.canInput(uiapi.InputTouch) {
		t.Fatal("old frame should not become interactive before a new frame arrives")
	}
	backend.updates <- uiapi.DisplayUpdate{Frame: &uiapi.DisplayFrame{Frame: displayTestFrame(2)}}
	pumpDisplay(t, d, func() bool { return pw.view.sequence == 2 })
	if !pw.canInput(uiapi.InputTouch) || released.Load() != 1 {
		t.Fatal("did not resume live input or lease was released twice")
	}
}

func TestPopoutRailControlCenterAndScreenshotGuard(t *testing.T) {
	pw, d, backend := railDriver(t, design.PopoutDefaultHeight)
	backend.updates <- uiapi.DisplayUpdate{Frame: &uiapi.DisplayFrame{Frame: displayTestFrame(1)}}
	pumpDisplay(t, d, func() bool { return pw.view.frame != nil })
	var events []*agentv1.InputEvent
	pw.view.input.send = func(batch []*agentv1.InputEvent) { events = append(events, batch...) }
	click(t, d, "控制中心")
	if len(events) < 3 || events[0].GetTouch().GetPhase() != agentv1.Touch_BEGIN || events[0].GetTouch().GetY() > .02 || events[0].GetTouch().GetX() < .8 {
		t.Fatalf("gesture does not start at top right: %v", events)
	}
	end := events[len(events)-1].GetTouch()
	if end.GetPhase() != agentv1.Touch_END || end.GetY() < .4 || events[1].GetTouch().GetPhase() != agentv1.Touch_MOVE {
		t.Fatalf("missing downward stroke: %v", events)
	}
	delete(pw.device().Capabilities, uiapi.InputTouch)
	events = nil
	pw.pullControlCenter()
	if len(events) != 0 {
		t.Fatal("control center bypassed touch capability")
	}
	pw.model.selected = "other-device"
	pw.handleShortcut(gfx.KeyEvent{Modifiers: gfx.ModifierControl, Text: "s"})
	if pw.model.selected != "other-device" || pw.model.lastRequest.Action != "" {
		t.Fatal("unready guest screenshot changed manager selection or ran a request")
	}
}

func TestPopoutRailTargetsItsOwnDevice(t *testing.T) {
	for _, label := range []string{"截图", "安装 IPA"} {
		t.Run(label, func(t *testing.T) {
			pw, d, _ := railDriver(t, design.PopoutDefaultHeight)
			m := pw.model
			device := pw.device()
			device.Endpoint = "test-endpoint"
			device.Capabilities[uiapi.GuestReady] = uiapi.Capability{Available: true}
			device.Capabilities["app.install"] = uiapi.Capability{Available: true}
			m.selected, m.ipaPath, m.bundleID = "other-device", "other.ipa", "other-bundle"
			m.ipaPaths[m.selected] = m.ipaPath
			action, path := "device.screenshot", "frame.png"
			if label == "截图" {
				if err := d.QueueSaveFile(path, nil); err != nil {
					t.Fatal(err)
				}
			} else {
				action, path = "install", "phone.ipa"
				if err := d.QueueOpenFiles([]string{path}, nil); err != nil {
					t.Fatal(err)
				}
			}
			if err := d.Paint(); err != nil {
				t.Fatal(err)
			}
			click(t, d, label)
			r := m.lastRequest
			if r.ID != pw.deviceID || r.Endpoint != device.Endpoint || r.Path != path || r.Action != action {
				t.Fatalf("wrong popout target: %+v", r)
			}
			if m.selected != "other-device" || m.ipaPath != "other.ipa" || m.ipaPaths[m.selected] != "other.ipa" || m.bundleID != "other-bundle" {
				t.Fatal("popout modified the manager's selection or form")
			}
			if action == "install" && m.ipaPaths[pw.deviceID] != path {
				t.Fatal("IPA picker cached the path for the wrong device")
			}
		})
	}
}
