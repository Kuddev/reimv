package app

import (
	"context"
	"errors"
	"testing"

	"github.com/Kuddev/mujica-ui/gfx"
	"github.com/Kuddev/reimv/internal/uiapi"
)

// Only in-memory snapshots and scripted replies; no service, guest or file picker.
type firstRunQA struct {
	initial uiapi.Snapshot
	calls   chan creationCall
}

func (b firstRunQA) Load(context.Context) (uiapi.Snapshot, error) { return b.initial, nil }
func (b firstRunQA) Run(ctx context.Context, r uiapi.Request, _ func(uiapi.Event)) (uiapi.Event, error) {
	call := creationCall{r, ctx, make(chan uiapi.Event, 1)}
	select {
	case b.calls <- call:
	case <-ctx.Done():
		return uiapi.Event{}, ctx.Err()
	}
	select {
	case e := <-call.events:
		return e, e.Err
	case <-ctx.Done():
		return uiapi.Event{}, ctx.Err()
	}
}

func TestFirstRunQA(t *testing.T) {
	for _, low := range []bool{false, true} {
		name := "normal"
		if low {
			name = "disk-blocked"
		}
		t.Run(name, func(t *testing.T) {
			s := uiapi.Snapshot{
				Settings: uiapi.Settings{
					DataDir: t.TempDir(), Language: "zh-CN", Appearance: "light",
					CloseBehavior: "exit", ProxyMode: "system", DownloadSource: "auto", DownloadConcurrency: 4,
				},
				Systems: []uiapi.System{{ID: "ios", Name: "iPhone", Engine: uiapi.NativeIOSEngine, Available: true}},
			}
			b := firstRunQA{s, make(chan creationCall, 4)}
			m := New(b)
			d := driver(t, m, 1280, 800)
			wait := func() { t.Helper(); creationWait(t, d, func() bool { return !m.loading && !m.busy }) }
			press := func(label string) { t.Helper(); click(t, d, label); creationSettle(t, d) }
			text := func(label string) { t.Helper(); creationRequireText(t, d, label) }
			disabled := func(label string, want bool) {
				t.Helper()
				h, ok := a11yHighestHit(d.Snapshot(), label)
				if !ok || h.Disabled != want {
					t.Fatalf("%s missing or disabled != %t", label, want)
				}
			}
			reply := func(action string, e uiapi.Event) {
				t.Helper()
				creationWait(t, d, func() bool { return len(b.calls) > 0 })
				call := <-b.calls
				if call.Action != action {
					t.Fatalf("unexpected %s instead of %s", call.Action, action)
				}
				if action == "settings" && (call.Settings == nil || !call.Settings.Onboarded || call.Settings.DataDir != s.Settings.DataDir) {
					t.Fatal("incorrect onboarding settings")
				}
				if action == "catalog" && call.System != "ios" {
					t.Fatal("wrong system")
				}
				call.events <- e
				wait()
			}
			scroll := func(y float32) {
				t.Helper()
				if err := d.Scroll(gfx.ScrollEvent{X: 640, Y: 400, DeltaY: y, Precise: true}); err != nil {
					t.Fatal(err)
				}
				creationSettle(t, d)
			}
			wait()
			text("轻巧引擎，承载真实系统")
			disabled("跳过", false)
			press("开始")
			text("正在检查这台电脑…")
			if h, ok := a11yHighestHit(d.Snapshot(), "继续"); ok && !h.Disabled {
				t.Log("检查未结束即可继续")
			}
			check := uiapi.Check{ID: "disk", Name: "磁盘空间", State: "ok", Detail: "空间充足", Blocking: true, Engines: []string{uiapi.NativeIOSEngine}}
			s.Environment = uiapi.Environment{Checked: true, FreeDiskGiB: 240, CPUs: 12, MemoryGiB: 32}
			if low {
				check.State = "error"
				check.Detail = "剩余 68 GB，需要 100 GB"
				s.Environment.FreeDiskGiB = 68
			}
			s.Environment.Checks = []uiapi.Check{check}
			reply("doctor", uiapi.Event{Snapshot: &s})
			text("磁盘空间")
			press("继续")
			text("选择数据位置")
			text("建议选择剩余空间大于 100 GB 的磁盘")
			disabled("更改…", false)
			press("完成")
			saved := s
			saved.Settings.Onboarded = true
			reply("settings", uiapi.Event{Snapshot: &saved})
			text("尚未创建 iOS 设备")
			disabled("导入设备", false)
			press("新建设备")
			if m.form.System != "ios" || m.form.Step != 0 || m.form.Name != "iPhone" {
				t.Fatal("expected default iPhone")
			}
			press("下一步")
			disabled("下一步", true)
			reply("catalog", uiapi.Event{Err: errors.New("模拟版本读取失败")})
			disabled("下一步", true)
			disabled("上一步", false)
			disabled("重新读取", false)
			for _, l := range d.Snapshot().Labels {
				if l.Value == "正在读取系统版本" {
					t.Log("版本失败后仍显示：", l.Value)
				}
			}
			press("重新读取")
			reply("catalog", uiapi.Event{Versions: []uiapi.Version{{ID: "mock", Name: "iOS 26.1", Model: "iPhone17,3", Bytes: 15 << 30}}})
			press("下一步")
			text("iOS 26.1")
			disabled("创建设备", true)
			if low {
				text(check.Detail)
				disabled("查看环境检测", false)
			}
			scroll(2000)
			text("需要下载")
			text("首次准备")
			press("我已了解")
			if !m.form.Accepted {
				t.Fatal("acknowledgement missing")
			}
			disabled("创建设备", low)
			press("上一步")
			scroll(-2000)
			press("设备名称")
			if err := d.SelectText(0, len(m.form.Name)); err != nil {
				t.Fatal(err)
			}
			if err := d.Type("QA Phone"); err != nil {
				t.Fatal(err)
			}
			press("下一步")
			scroll(-2000)
			text("QA Phone")
			if m.form.Accepted {
				disabled("创建设备", low)
				t.Log("修改后原确认仍有效")
			}
			press("取消")
			text("尚未创建 iOS 设备")
			if m.form.Open || len(m.state.Tasks)+len(m.state.Devices)+len(m.bgOps)+len(b.calls) != 0 {
				t.Fatal("unexpected activity after cancel")
			}
		})
	}
}
