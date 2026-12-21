package app

import (
	"testing"
	"time"

	"github.com/Kuddev/reimv/internal/design"
	"github.com/Kuddev/reimv/internal/uiapi"
)

func TestVersionSizeRefreshDoesNotBlockCreation(t *testing.T) {
	m := configured(0)
	defer m.Close()
	backend := make(creationBackend)
	m.backend = backend
	d := driver(t, m, 1280, 820)
	creationSettle(t, d)
	initial := creationStart(t, d, backend)
	v := uiapi.Version{ID: "v1", Name: "iOS 26.6.2", Model: "iPhone17,3", Bytes: -1, URL: "https://example.invalid/test.ipsw"}
	initial.events <- uiapi.Event{Versions: []uiapi.Version{v}}
	creationWait(t, d, func() bool { return !m.busy && m.form.metadataOp != 0 })
	background := backend.expect(t, "catalog")
	if background.ID != "refresh" {
		t.Fatalf("no background refresh: %s", background.ID)
	}
	m.form.Name = "Edited"
	click(t, d, "下一步")
	creationSettle(t, d)
	if m.form.Step != 2 || m.busy {
		t.Fatal("size lookup blocked setup")
	}
	v.Bytes = 1234567890
	background.events <- uiapi.Event{Versions: []uiapi.Version{v}}
	creationWait(t, d, func() bool { return m.form.metadataOp == 0 })
	if m.form.Name != "Edited" || m.form.Versions[0].Bytes != v.Bytes || m.form.Step != 2 {
		t.Fatal("metadata replaced draft or failed to update size")
	}
	click(t, d, "取消")
	creationSettle(t, d)
	initial = creationStart(t, d, backend)
	v.Bytes = -1
	initial.events <- uiapi.Event{Versions: []uiapi.Version{v}}
	creationWait(t, d, func() bool { return !m.busy })
	if m.form.metadataOp != 0 || m.form.Versions[0].Bytes != 1234567890 {
		t.Fatal("reopen missed cached size")
	}
	click(t, d, "刷新下载信息")
	pending := backend.expect(t, "catalog")
	click(t, d, "取消")
	creationSettle(t, d)
	if pending.ctx.Err() == nil || m.form.metadataOp != 0 {
		t.Fatal("wizard close leaked background check")
	}
}

func TestQuickDisplayDraftApplyAndCancel(t *testing.T) {
	for _, width := range []int{design.MinWidth, 1280} {
		m := configured(1)
		defer m.Close()
		m.page, m.selected = "detail", "device-0"
		v := &m.state.Devices[0]
		v.Engine = uiapi.NativeIOSEngine
		v.DisplayScale = 2
		v.DisplayHz = 60
		rec := requestRecorder{requests: make(chan uiapi.Request, 2)}
		m.backend, m.loadStarted = rec, true
		d := driver(t, m, width, design.MinHeight)
		creationSettle(t, d)
		a11yCheckHitBounds(t, d.Snapshot())
		click(t, d, "分辨率")
		creationSettle(t, d)
		click(t, d, "1179 × 2556")
		creationSettle(t, d)
		if m.hwScale != 3 || len(rec.requests) != 0 {
			t.Fatal("changing selection should only edit a draft")
		}
		click(t, d, "撤销更改")
		creationSettle(t, d)
		if m.hwScale != 2 || len(rec.requests) != 0 {
			t.Fatal("reset did not restore current display")
		}
		click(t, d, "刷新率")
		creationSettle(t, d)
		click(t, d, "120 Hz")
		creationSettle(t, d)
		click(t, d, "保存显示设置")
		select {
		case r := <-rec.requests:
			if r.Action != "vm.configure" || r.ID != v.ID || r.DisplayHz != 120 || r.DisplayScale != 0 {
				t.Fatal(r)
			}
		case <-time.After(time.Second):
			t.Fatal("no apply request")
		}
	}
}
