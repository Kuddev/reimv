package app

import (
	"errors"
	"testing"
	"time"

	native "github.com/Kuddev/mujica-ui/app"
	"github.com/Kuddev/reimv/internal/uiapi"
)

func checkSettingsFeedback(t *testing.T, d *native.Driver, want string) {
	t.Helper()
	d.Paint()
	found := false
	for _, text := range d.Snapshot().Texts {
		if (text.Value == "已自动保存" || text.Value == "Auto-saved") && want != text.Value {
			t.Fatalf("stale success while expecting %s", want)
		}
		found = found || text.Value == want
	}
	if !found {
		t.Fatalf("missing settings feedback: %s", want)
	}
}

func TestSettingsSaveFeedbackAcrossSections(t *testing.T) {
	m := configured(1)
	m.page, m.settingsSection = "settings", "网络"
	m.settings.ProxyMode = "manual"
	m.state.Settings = m.settings
	m.backend = &settingsRecorder{requests: make(chan uiapi.Request, 2)}
	m.loadStarted = true
	d := driver(t, m, 1280, 800)
	d.Advance(time.Second)
	m.settingsSaved, m.savedAt = true, m.now
	checkSettingsFeedback(t, d, "已自动保存")
	click(t, d, "主机")
	if err := d.Type("localhost"); err != nil {
		t.Fatal(err)
	}
	checkSettingsFeedback(t, d, "未保存")
	old := m.state
	m.operation, m.busy = 1, true
	m.lastRequest = uiapi.Request{Action: "settings", Settings: &old.Settings}
	click(t, d, "通用")
	checkSettingsFeedback(t, d, "等待保存")
	if m.settingsSection != "通用" || m.pendingSettings == nil || m.pendingSettings.ProxyHost != "localhost" {
		t.Fatal("switch did not queue the edited host")
	}
	m.accept(message{operation: 1, event: uiapi.Event{Finished: true, Snapshot: &old}})
	if m.settingsSaved || m.settings.ProxyHost != "localhost" || !m.busy || m.lastRequest.Settings.ProxyHost != "localhost" {
		t.Fatal("the previous save replaced or acknowledged the next draft")
	}
}

func TestSettingsOlderSaveCannotReplaceFocusedDraft(t *testing.T) {
	m := configured(1)
	defer m.Close()
	old := m.state
	old.Settings.ProxyHost = "previous"
	m.operation, m.busy = 1, true
	m.lastRequest = uiapi.Request{Action: "settings", Settings: &old.Settings}
	// The user cleared the field back to the original value while saving.
	m.settingsFields["主机"] = &settingsField{dirty: true, focused: true}
	m.accept(message{operation: 1, event: uiapi.Event{Finished: true, Snapshot: &old}})
	if m.settingsSaved || m.settings.ProxyHost != "" || m.state.Settings.ProxyHost != "previous" {
		t.Fatal("older save did not preserve the cleared field independently of the snapshot")
	}
}

func TestSettingsSaveFeedbackFailureAndRetry(t *testing.T) {
	m := configured(1)
	m.page, m.settings.Language = "settings", "en"
	m.operation, m.busy = 1, true
	request := m.settings
	m.lastRequest = uiapi.Request{Action: "settings", Settings: &request}
	d := driver(t, m, 1280, 800)
	d.Advance(time.Second)
	checkSettingsFeedback(t, d, "Saving settings")
	m.accept(message{operation: 1, event: uiapi.Event{Finished: true, Err: errors.New("write failed")}})
	checkSettingsFeedback(t, d, "Save failed")
	m.operation, m.busy = 2, true
	checkSettingsFeedback(t, d, "Saving settings")
	m.accept(message{operation: 2, event: uiapi.Event{Finished: true}})
	checkSettingsFeedback(t, d, "Auto-saved")
}
