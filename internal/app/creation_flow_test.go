package app

import (
	"context"
	"strings"
	"testing"
	"time"

	native "github.com/Kuddev/mujica-ui/app"
	"github.com/Kuddev/mujica-ui/gfx"
	"github.com/Kuddev/reimv/internal/design"
	"github.com/Kuddev/reimv/internal/uiapi"
)

// Keep catalog and provision pending until the test supplies a response or the
// UI cancels the operation. No guest, network or filesystem is involved.
type creationCall struct {
	uiapi.Request
	ctx    context.Context
	events chan uiapi.Event
}

type creationBackend chan creationCall

func (b creationBackend) Load(context.Context) (uiapi.Snapshot, error) { return fixture(0), nil }
func (b creationBackend) Run(ctx context.Context, r uiapi.Request, emit func(uiapi.Event)) (uiapi.Event, error) {
	call := creationCall{r, ctx, make(chan uiapi.Event, 1)}
	select {
	case b <- call:
	case <-ctx.Done():
		return uiapi.Event{}, ctx.Err()
	}
	for {
		select {
		case event := <-call.events:
			if r.Action != "provision" {
				return event, nil
			}
			emit(event)
		case <-ctx.Done():
			return uiapi.Event{}, ctx.Err()
		}
	}
}

func (b creationBackend) expect(t *testing.T, action string) creationCall {
	t.Helper()
	select {
	case call := <-b:
		if call.Action != action || call.System != "ios" {
			t.Fatalf("want iOS %s, got %+v", action, call.Request)
		}
		return call
	case <-time.After(2 * time.Second):
		t.Fatalf("no %s request", action)
		return creationCall{}
	}
}

func creationSettle(t *testing.T, d *native.Driver) {
	t.Helper()
	if err := d.Advance(time.Second); err != nil {
		t.Fatal(err)
	}
}

func creationWait(t *testing.T, d *native.Driver, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for backend response in UI")
		}
		if err := d.Pump(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Millisecond)
	}
	creationSettle(t, d)
}

func creationRequireText(t *testing.T, d *native.Driver, want string) {
	t.Helper()
	for _, label := range d.Snapshot().Labels {
		if strings.TrimSpace(label.Value) == want {
			return
		}
	}
	t.Fatalf("missing displayed text %q", want)
}

func creationStart(t *testing.T, d *native.Driver, backend creationBackend) creationCall {
	t.Helper()
	click(t, d, "新建设备")
	creationSettle(t, d)
	if h, ok := a11yHighestHit(d.Snapshot(), "下一步"); !ok || h.Disabled {
		t.Fatal("the default iPhone selection should enable Next immediately")
	}
	click(t, d, "下一步")
	creationSettle(t, d)
	return backend.expect(t, "catalog")
}

func TestCreationFlow(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		count, width, height int
	}{
		{"empty-min", 0, design.MinWidth, design.MinHeight},
		{"library-min", 1, design.MinWidth, design.MinHeight},
		{"empty", 0, 1280, 800},
		{"library", 1, 1280, 800},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := configured(tc.count)
			if tc.count == 0 {
				m.state.Tasks = nil
				m.reindex()
			}
			prior := len(m.state.Tasks)
			backend := make(creationBackend)
			m.backend = backend
			d := driver(t, m, tc.width, tc.height)
			creationSettle(t, d)
			scroll := func(delta float32) {
				t.Helper()
				if err := d.Scroll(gfx.ScrollEvent{X: float32(tc.width / 2), Y: float32(tc.height / 2), DeltaY: delta, Precise: true}); err != nil {
					t.Fatal(err)
				}
			}
			catalog := creationStart(t, d, backend)
			if h, ok := a11yHighestHit(d.Snapshot(), "下一步"); !ok || !h.Disabled {
				t.Fatal("pending catalog must block confirmation")
			}
			version := uiapi.Version{ID: "second", Name: "iOS 26.1", Model: "iPhone17,3", Bytes: 15000000000}
			catalog.events <- uiapi.Event{Versions: []uiapi.Version{{ID: "first", Name: "iOS 26.0", Model: version.Model}, version}}
			creationWait(t, d, func() bool { return !m.busy })
			click(t, d, "系统版本")
			creationSettle(t, d)
			click(t, d, version.Name+" · "+sizeLabel(version.Bytes))
			click(t, d, "设备名称")
			if err := d.SelectText(0, len(m.form.Name)); err != nil {
				t.Fatal(err)
			}
			if err := d.Type("  Test Phone  "); err != nil {
				t.Fatal(err)
			}
			click(t, d, "节省")
			scroll(2000)
			click(t, d, "磁盘容量 (GiB)")
			if err := d.SelectText(0, len(m.form.DiskText)); err != nil {
				t.Fatal(err)
			}
			if err := d.Type("96"); err != nil {
				t.Fatal(err)
			}
			click(t, d, "下一步")
			creationSettle(t, d)
			scroll(-2000)
			creationRequireText(t, d, "Test Phone")
			creationRequireText(t, d, version.Name)
			if h, ok := a11yHighestHit(d.Snapshot(), "创建设备"); !ok || !h.Disabled {
				t.Fatal("must acknowledge before submitting")
			}
			scroll(2000)
			click(t, d, "我已了解")
			click(t, d, "创建设备")
			provision := backend.expect(t, "provision")
			want := uiapi.Resources{CPUs: design.EconomyCPU, MemoryGiB: design.EconomyMemory, DiskGiB: 96, DisplayScale: 1}
			if provision.Version != version.ID || provision.Model != version.Model || provision.Name != "Test Phone" || provision.Resources != want {
				t.Fatalf("wrong provision request: %+v", provision.Request)
			}
			task := uiapi.Task{ID: "new-task", Name: provision.Name, State: "running", Progress: .25}
			provision.events <- uiapi.Event{Task: &task}
			creationWait(t, d, func() bool { return len(m.state.Tasks) == prior+1 })
			if m.form.Open || m.page != "tasks" || m.busy || m.activeTasks() != prior+1 {
				t.Fatalf("expected non-blocking tasks page; open=%t page=%s busy=%t tasks=%+v", m.form.Open, m.page, m.busy, m.state.Tasks)
			}
			if prior > 0 {
				creationRequireText(t, d, "下载系统镜像")
				click(t, d, "下一台：Test Phone · 还有 1 项")
				creationSettle(t, d)
			}
			creationRequireText(t, d, task.Name)
			creationRequireText(t, d, "25%")
			click(t, d, "设备")
			creationSettle(t, d)
			if m.page != "library" || provision.ctx.Err() != nil {
				t.Fatal("leaving tasks page interrupted background provision")
			}
			update := task
			update.Progress = .75
			provision.events <- uiapi.Event{Task: &update}
			creationWait(t, d, func() bool { return len(m.state.Tasks) == prior+1 && m.state.Tasks[prior].Progress == .75 })
			if m.page != "library" {
				t.Fatal("background update switched the active page")
			}
			click(t, d, "任务")
			creationSettle(t, d)
			creationRequireText(t, d, "75%")
			if m.page != "tasks" || len(m.state.Tasks) != prior+1 || m.state.Tasks[prior].ID != task.ID {
				t.Fatal("task was lost or duplicated after navigation")
			}
		})
	}
}

func TestCreationFlowCancelAndReopen(t *testing.T) {
	m := configured(0)
	backend := make(creationBackend)
	m.backend = backend
	d := driver(t, m, design.MinWidth, design.MinHeight)
	creationSettle(t, d)
	first := creationStart(t, d, backend)
	click(t, d, "取消")
	creationSettle(t, d)
	if m.form.Open || m.busy || first.ctx.Err() != context.Canceled {
		t.Fatal("cancel left the wizard or its catalog request active")
	}
	second := creationStart(t, d, backend)
	second.events <- uiapi.Event{Versions: []uiapi.Version{{ID: "fresh", Name: "iOS 26.1", Model: "iPhone17,3"}}}
	creationWait(t, d, func() bool { return !m.busy })
	if m.form.Version != "fresh" {
		t.Fatal("reopened wizard did not receive its own catalog")
	}
	click(t, d, "下一步")
	creationSettle(t, d)
	if err := d.Scroll(gfx.ScrollEvent{X: design.MinWidth / 2, Y: design.MinHeight / 2, DeltaY: 2000, Precise: true}); err != nil {
		t.Fatal(err)
	}
	click(t, d, "我已了解")
	if !m.form.Accepted {
		t.Fatal("could not acknowledge on the minimum-size window")
	}
	click(t, d, "取消")
	creationSettle(t, d)
	click(t, d, "新建设备")
	creationSettle(t, d)
	if !m.form.Open || m.form.Step != 0 || m.form.Accepted || m.form.Version != "" || m.form.System != "ios" || len(m.bgOps) != 0 {
		t.Fatal("confirmation leaked into a new wizard or started a task")
	}
	click(t, d, "iPhone")
	if m.form.System != "ios" {
		t.Fatal("system tile unreachable after reopening")
	}
}

func TestCreationFlowImportEntries(t *testing.T) {
	for _, tc := range []struct {
		name   string
		count  int
		wizard bool
	}{
		{"empty", 0, false}, {"library", 1, false}, {"wizard", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := configured(tc.count)
			d := driver(t, m, design.MinWidth, design.MinHeight)
			creationSettle(t, d)
			if tc.wizard {
				click(t, d, "新建设备")
				creationSettle(t, d)
				click(t, d, "已有虚拟机？导入设备")
			} else {
				click(t, d, "导入设备")
			}
			creationSettle(t, d)
			if !m.registrationOpen || m.form.Open {
				t.Fatal("import must open the registration dialog alone")
			}
			for _, label := range []string{"设备名称", "设备目录", "引擎目录", "连接地址"} {
				if h, ok := a11yHighestHit(d.Snapshot(), label); !ok || h.Disabled {
					t.Fatalf("missing import field %q", label)
				}
			}
			click(t, d, "取消")
			creationSettle(t, d)
			if m.registrationOpen || m.form.Open || m.page != "library" {
				t.Fatal("cancel did not return to library")
			}
		})
	}
}

func TestWizardConfirmCheckboxVisibleWithoutScroll(t *testing.T) {
	for _, tc := range []struct {
		name          string
		width, height int
	}{
		{"min-window", design.MinWidth, design.MinHeight},
		{"issue-12-compact", 780, 568},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := configured(0)
			backend := make(creationBackend)
			m.backend = backend
			d := driver(t, m, tc.width, tc.height)
			creationSettle(t, d)
			catalog := creationStart(t, d, backend)
			catalog.events <- uiapi.Event{Versions: []uiapi.Version{{ID: "ios26", Name: "iOS 26.6.2", Model: "iPhone17,3", Bytes: 15000000000}}}
			creationWait(t, d, func() bool { return !m.busy })
			click(t, d, "下一步")
			creationSettle(t, d)

			// Without any scroll, "我已了解" must stay inside the visible modal bounds.
			ack, ok := a11yHighestHit(d.Snapshot(), "我已了解")
			if !ok {
				t.Fatal("acknowledgment checkbox missing on confirm step without scroll")
			}
			if ack.Bounds.Y < 0 || ack.Bounds.Y+ack.Bounds.Height > float32(tc.height) {
				t.Fatalf("acknowledgment checkbox out of viewport without scroll: %+v in %dx%d", ack.Bounds, tc.width, tc.height)
			}
			createBtn, ok := a11yHighestHit(d.Snapshot(), "创建设备")
			if !ok || !createBtn.Disabled {
				t.Fatal("create button should start disabled before acknowledgment")
			}
			click(t, d, "我已了解")
			creationSettle(t, d)
			if !m.form.Accepted {
				t.Fatal("clicking visible acknowledgment checkbox did not accept")
			}
			createBtn, ok = a11yHighestHit(d.Snapshot(), "创建设备")
			if !ok || createBtn.Disabled {
				t.Fatal("create button stayed disabled after acknowledgment")
			}
		})
	}
}
