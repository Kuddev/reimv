package app

import (
	"errors"
	"testing"
	"time"

	"github.com/Kuddev/reimv/internal/uiapi"
)

func TestWizardSpaceBudgets(t *testing.T) {
	for _, tc := range []struct {
		version, build, cloud string
		same                  bool
		data, device          uint64
	}{
		{"26.6.2", "23G90", "23E5207q", true, 47, 20},
		{"26.6.2", "23G90", "23E5207q", false, 30, 20},
		{"26.6.2", "23G90", "unknown", true, 60, 25},
		{"27.0.1", "24A446", "23E5207q", false, 31, 22},
		{"27.0.1", "24A446", "23E5207q", true, 53, 22},
		{"27.2", "24B119", "23E5207q", false, 60, 25},
	} {
		data, device := uiapi.IOSWizardSpace("iPhone17,3", tc.version, tc.build, tc.cloud, tc.same)
		if data != tc.data || device != tc.device {
			t.Fatalf("%+v: got %d/%d", tc, data, device)
		}
	}
}

func TestWizardSpaceBackgroundGate(t *testing.T) {
	m := configured(0)
	defer m.Close()
	backend := make(creationBackend)
	m.backend = backend
	v := uiapi.Version{ID: "ios-iphone17-3-23g90-cloud-23e5207q", URL: "https://example.invalid/phone", Model: "iPhone17,3"}
	m.form = wizard{Open: true, Step: 2, System: "ios", Version: v.ID, Versions: []uiapi.Version{v}, Model: v.Model, Directory: "  custom  "}
	m.checkWizardSpace()
	first := backend.expect(t, "provision.plan")
	if first.Directory != "custom" || first.Model != v.Model || first.Version != v.ID || !m.wizardSpaceBlocked() || m.busy {
		t.Fatal("preflight did not gate creation independently", first.Request)
	}
	finish := func(call creationCall, err error) {
		t.Helper()
		call.events <- uiapi.Event{Err: err}
		select {
		case msg := <-m.inbox:
			m.accept(msg)
		case <-time.After(2 * time.Second):
			t.Fatal("no preflight result")
		}
	}
	// creationBackend returns its event with a nil transport error; deliver
	// the failed RPC through the same final message used by runBackground.
	id := m.form.spaceOp
	m.accept(message{background: true, operation: id, event: uiapi.Event{Finished: true, Err: errors.New("disk full")}})
	if !m.wizardSpaceBlocked() || m.form.spaceError != "disk full" {
		t.Fatal("insufficient space did not block creation")
	}
	m.form.Directory = ""
	m.checkWizardSpace()
	second := backend.expect(t, "provision.plan")
	finish(first, nil)
	if !m.wizardSpaceBlocked() || second.Directory != "" {
		t.Fatal("stale result unlocked new directory")
	}
	finish(second, nil)
	if m.wizardSpaceBlocked() {
		t.Fatal("successful retry remained blocked")
	}
	m.checkWizardSpace()
	last := backend.expect(t, "provision.plan")
	m.closeWizard()
	if last.ctx.Err() == nil || len(m.bgOps) != 0 || m.wizardSpaceBlocked() {
		t.Fatal("closed wizard retained a check")
	}
	m.form.Open, m.form.System = true, "macos"
	m.checkWizardSpace()
	if len(m.bgOps) != 0 {
		t.Fatal("iOS preflight ran for another system")
	}
}
