package app

import (
	"testing"
	"time"

	native "github.com/Kuddev/mujica-ui/app"
	"github.com/Kuddev/mujica-ui/gfx"
	agentv1 "github.com/Kuddev/reimv/api/sinapis/agent/v1"
	"github.com/Kuddev/reimv/internal/design"
	"github.com/Kuddev/reimv/internal/uiapi"
)

func TestPopoutDriverSwipeFromBottom(t *testing.T) {
	m, backend := displayModel()
	defer m.Close()
	m.page = "detail"
	m.state.Devices[0].State = "starting"
	pw := &popoutDeviceWindow{model: m, deviceID: m.selected, theme: m.theme}
	pw.init()
	m.popouts = map[string]*popoutDeviceWindow{m.selected: pw}
	w, h := targetPopoutWindowSize(0, 0, 1)
	d, err := native.NewDriver(pw.config("Test phone", w, h), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	f := displayTestFrame(1)
	backend.updates <- uiapi.DisplayUpdate{Frame: &uiapi.DisplayFrame{Frame: f}}
	pumpDisplay(t, d, func() bool { return pw.view.frame != nil })
	if got := m.overviewStatus(m.currentDevice()); got != "画面已连接" || m.currentDevice().Capabilities[uiapi.GuestReady].Available {
		t.Fatalf("incorrect framebuffer status: %s", got)
	}
	if preview := pw.overviewFrame(); preview == nil || &preview.BGRA[0] == &f.BGRA[0] {
		t.Fatal("preview must own a copy of the frame")
	}
	r := pw.view.geometry.screen
	x, y := r.X+r.Width/2, r.Y+r.Height*0.98
	if err := d.Press(x, y, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	if !pw.view.input.touch {
		t.Fatalf("press not routed to screen %+v (id %v)", r, pw.view.screenID)
	}
	if err := d.Move(x, r.Y+r.Height*0.65); err != nil {
		t.Fatal(err)
	}
	if !pw.view.pointerInside || pw.view.cursor.Y >= y {
		t.Fatal("touch feedback did not track upward drag")
	}
	if err := d.Release(x, r.Y+r.Height*0.4, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(2 * time.Second)
	for n, phase := range []agentv1.Touch_Phase{agentv1.Touch_BEGIN, agentv1.Touch_MOVE, agentv1.Touch_END} {
		select {
		case batch := <-backend.inputs:
			if len(batch.Events) != 1 || batch.Events[0].GetTouch() == nil || batch.Events[0].GetTouch().Phase != phase {
				t.Fatalf("phase %d: %v", n, batch)
			}
			p := batch.Events[0].GetTouch()
			if n == 0 && p.Y < 0.95 || n == 2 && p.Y > 0.45 {
				t.Fatalf("bad swipe position at phase %d: %v", n, p)
			}
		case <-deadline:
			t.Fatalf("no %s transition", phase)
		}
	}
	if err := d.Leave(); err != nil {
		t.Fatal(err)
	}
	if pw.view.pointerInside || pw.view.input.touch {
		t.Fatal("stuck cursor or contact")
	}
}

func TestDetailMenuAndReturn(t *testing.T) {
	m := v2Scenario("detail", "light")
	d := driver(t, m, 1160, 760)
	if err := d.Advance(time.Second); err != nil {
		t.Fatal(err)
	}
	for _, label := range []string{"存储", "网络", "高级", "运行状况"} {
		if _, ok := a11yHighestHit(d.Snapshot(), label); ok {
			t.Fatalf("unexpected permanent tab %q", label)
		}
		click(t, d, "更多")
		if err := d.Advance(time.Second); err != nil {
			t.Fatal(err)
		}
		click(t, d, label)
		if err := d.Advance(time.Second); err != nil {
			t.Fatal(err)
		}
		if m.detailTab == "overview" {
			t.Fatalf("didn't open %s", label)
		}
		click(t, d, "返回")
		if err := d.Paint(); err != nil {
			t.Fatal(err)
		}
		if m.detailTab != "overview" {
			t.Fatal("missing return to overview")
		}
	}
}

func TestTaskDeckCompletionAndHistory(t *testing.T) {
	m := configured(1)
	m.page = "tasks"
	m.state.Tasks = append(m.state.Tasks,
		uiapi.Task{ID: "old", Name: "Old", State: "complete"},
		uiapi.Task{ID: "cancel", Name: "Cancelled", State: "cancelled", CanResume: true},
		uiapi.Task{ID: "b", Name: "Second", State: "paused", CanResume: true, CanCancel: true, Progress: .35},
		uiapi.Task{ID: "c", Name: "Third", State: "failed", CanRetry: true, Error: "Disk full"})
	d := driver(t, m, design.WindowWidth, design.WindowHeight)
	creationSettle(t, d)
	creationRequireText(t, d, "下一台：Second · 还有 2 项")
	creationRequireText(t, d, "下载系统镜像")
	m.acceptTask(uiapi.Task{ID: "task-1", Name: "First", State: "completed"})
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	creationRequireText(t, d, "100%")
	creationRequireText(t, d, "全部步骤已完成")
	if err := d.Advance(design.TaskCompletionHold + design.Slow + design.Normal); err != nil {
		t.Fatal(err)
	}
	creationRequireText(t, d, "Second")
	creationRequireText(t, d, "35%")
	creationRequireText(t, d, "继续")
	click(t, d, "下一台：Third · 还有 1 项")
	creationSettle(t, d)
	creationRequireText(t, d, "重试")
	creationRequireText(t, d, "Disk full")
	click(t, d, "日志")
	if !m.logsOpen || m.selectedTask != "c" {
		t.Fatal("log drawer did not follow visible task")
	}
	m.logsOpen = false
	m.acceptTask(uiapi.Task{ID: "c", State: "cancelled"})
	creationSettle(t, d)
	creationRequireText(t, d, "Second")
	m.acceptTask(uiapi.Task{ID: "b", State: "complete"})
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	creationRequireText(t, d, "100%")
	if err := d.Advance(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	creationRequireText(t, d, "没有进行中的任务")
	if len(m.state.Tasks) != 5 || m.selectedTask != "c" {
		t.Fatal("deck altered task history or log selection")
	}
}

func TestTaskDeckActionsTargetOnlyTheVisibleTask(t *testing.T) {
	m := configured(1)
	defer m.Close()
	backend := &concurrentTestBackend{started: make(chan uiapi.Request, 4)}
	m.backend, m.loadStarted, m.page = backend, true, "tasks"
	m.settings.ReduceMotion = true
	m.settings.Language = "en"
	m.applyTheme()
	m.state.Tasks = append(m.state.Tasks, uiapi.Task{ID: "second", Name: "Phone B", State: "paused", CanRetry: true, CanResume: true, CanCancel: true, Error: "context canceled"})
	d := driver(t, m, design.MinWidth, design.MinHeight)
	creationSettle(t, d)
	if d.Transitioning() {
		t.Fatal("reduced motion keeps painting the running card")
	}
	request := func(label, action, id string) {
		t.Helper()
		click(t, d, label)
		select {
		case got := <-backend.started:
			if got.Action != action || got.ID != id {
				t.Fatalf("unexpected action: %+v", got)
			}
		case <-time.After(time.Second):
			t.Fatalf("missing action %s", action)
		}
	}
	request("Pause", "task.pause", "task-1")
	click(t, d, "Next: Phone B · 1 more")
	creationSettle(t, d)
	creationRequireText(t, d, "Paused")
	if _, ok := a11yHighestHit(d.Snapshot(), "Retry"); ok {
		t.Fatal("paused task also offers retry")
	}
	request("Resume", "task.resume", "second")
	m.acceptTask(uiapi.Task{ID: "second", Name: "Phone B", State: "failed", CanRetry: true, CanCancel: true, Error: "Disk full"})
	creationSettle(t, d)
	request("Retry", "task.retry", "second")
	request("Cancel", "task.cancel", "second")
}

func TestTaskRestartGuardsOnlyPendingTask(t *testing.T) {
	m := configured(1)
	defer m.Close()
	m.loadStarted, m.page = true, "tasks"
	m.state.Tasks = []uiapi.Task{{ID: "a", Name: "iPhone", State: "failed", CanRetry: true, CanCancel: true}}
	m.bgOps[1] = &bgOperation{action: "task.resume", taskID: "a"}
	m.backgroundID = 1
	d := driver(t, m, design.MinWidth, design.MinHeight)
	creationSettle(t, d)
	for label, disabled := range map[string]bool{"重试": true, "取消": false} {
		if h, ok := a11yHighestHit(d.Snapshot(), label); !ok || h.Disabled != disabled {
			t.Fatalf("%s missing or disabled != %t", label, disabled)
		}
	}
	m.backend = &concurrentTestBackend{}
	m.run(uiapi.Request{Action: "task.retry", ID: "a"})
	m.run(uiapi.Request{Action: "task.resume", ID: "a"})
	if m.backgroundID != 1 {
		t.Fatal("duplicate task control dispatched")
	}
	m.run(uiapi.Request{Action: "task.retry", ID: "b"})
	if !m.taskRestartBlocked("b") {
		t.Fatal("restart of another task was blocked")
	}
	m.accept(message{background: true, operation: 1, event: uiapi.Event{Finished: true, Task: &uiapi.Task{ID: "a", State: "running"}}})
	m.run(uiapi.Request{Action: "task.retry", ID: "a"})
	if m.backgroundID != 2 {
		t.Fatal("queued retry dispatched after acceptance")
	}
	m.acceptTask(uiapi.Task{ID: "a", State: "failed", CanRetry: true})
	m.run(uiapi.Request{Action: "task.retry", ID: "a"})
	if m.backgroundID != 3 {
		t.Fatal("a new retry after failure was blocked")
	}
}

func TestTaskDeckMotionAndSnapshotOrder(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		var deck taskDeck
		tasks := []uiapi.Task{{ID: "history", State: "completed"}, {ID: "a", State: "running"}, {ID: "b", State: "waiting"}}
		frame := deck.frame(tasks, 0, 0, reduced)
		if frame.front != &tasks[1] || frame.next != &tasks[2] || frame.behind != 1 {
			t.Fatal("history entered the deck")
		}
		tasks = append([]uiapi.Task{{ID: "new", State: "running"}}, tasks...)
		frame = deck.frame(tasks, 0, 0, reduced)
		if frame.front != &tasks[2] || frame.next != &tasks[3] || frame.behind != 2 {
			t.Fatal("snapshot replaced the front card")
		}
		tasks[2].State = "completed"
		frame = deck.frame(tasks, 0, 0, reduced)
		if frame.front != &tasks[2] || frame.wake != design.TaskCompletionHold {
			t.Fatal("missing completion hold")
		}
		frame = deck.frame(tasks, 0, design.TaskCompletionHold+design.Slow/2, reduced)
		if reduced {
			if frame.front != &tasks[3] || frame.lift != 0 || frame.arrival != 0 || frame.wake != 0 {
				t.Fatal("motion remained enabled")
			}
		} else {
			if frame.front != &tasks[2] || frame.lift <= 0 || frame.lift >= 1 || frame.wake != design.FrameInterval {
				t.Fatal("missing upward fade")
			}
			frame = deck.frame(tasks, 0, design.TaskCompletionHold+design.Slow+design.Normal/2, reduced)
			if frame.front != &tasks[3] || frame.arrival <= 0 || frame.arrival >= 1 {
				t.Fatal("next card did not rise into place")
			}
		}
		tasks[3].State = "complete"
		frame = deck.frame(tasks, time.Second, 3*time.Second, reduced)
		if frame.front != &tasks[0] || frame.behind != 0 {
			t.Fatal("off-page completion replayed")
		}
	}
}

func TestPopoutStartingGuestFrameAndFullRightRail(t *testing.T) {
	m, backend := displayModel()
	defer m.Close()
	m.page = "detail"
	dev := &m.state.Devices[0]
	dev.State = "starting"
	// Mirror native sinapis-ios capabilities while booting: touch + embed only, no hardware button.* yet.
	dev.Capabilities = map[string]uiapi.Capability{
		"console.embed":  {Available: true},
		"frames.shm":     {Available: true},
		uiapi.InputTouch: {Available: true},
		"stop":           {Available: true},
		"pause":          {Available: true},
	}
	pw := &popoutDeviceWindow{model: m, deviceID: m.selected, theme: m.theme}
	pw.init()
	m.popouts = map[string]*popoutDeviceWindow{m.selected: pw}
	w, h := targetPopoutWindowSize(0, 0, 1)
	d, err := native.NewDriver(pw.config("Test phone", w, h), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	snap := d.Snapshot()
	hasLabel := func(want string) bool {
		for _, l := range snap.Labels {
			if l.Value == want {
				return true
			}
		}
		return false
	}
	if hasLabel("正在引导系统并连接画面…") || hasLabel("正在启动 "+dev.Name) {
		t.Fatal("boot window should not repeat the title or show a simulated progress veil")
	}
	if !hasLabel("正在启动") {
		t.Fatalf("missing starting status badge in popout titlebar")
	}
	for _, railLabel := range []string{"音量 +", "音量 −", "旋转", "截图", "安装 IPA", "快捷快照", "锁定或唤醒", "更多", "上一级", "主屏幕", "多任务"} {
		hit, ok := a11yHighestHit(snap, railLabel)
		if !ok {
			t.Fatalf("missing right-rail button %q", railLabel)
		}
		if hit.Bounds.Y+hit.Bounds.Height > float32(h) {
			t.Fatalf("right-rail button %q clipped past window bottom: rect=%+v h=%d", railLabel, hit.Bounds, h)
		}
	}

	// Deliver first framebuffer frame: boot veil disappears and titlebar reports display connected.
	f := displayTestFrame(1)
	backend.updates <- uiapi.DisplayUpdate{Frame: &uiapi.DisplayFrame{Frame: f}}
	pumpDisplay(t, d, func() bool { return pw.view.frame != nil })
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	snap = d.Snapshot()
	if hasLabel("正在引导系统并连接画面…") {
		t.Fatalf("boot veil stayed visible after first frame arrived")
	}
	if !hasLabel("画面已连接") {
		t.Fatalf("titlebar did not switch to display-connected status after frame arrived")
	}
	if dev.Capabilities[uiapi.GuestReady].Available {
		t.Fatalf("GuestReady capability must not be fabricated from framebuffer arrival")
	}
}
