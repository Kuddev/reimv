package app

import (
	"errors"
	"testing"
	"time"

	"github.com/Kuddev/mujica-ui/ui"
	"github.com/Kuddev/reimv/internal/uiapi"
)

func TestNotificationsSkipVisibleQuickResultsAndRoutineActions(t *testing.T) {
	for _, tc := range []struct {
		action, page string
		elapsed      time.Duration
		want         bool
	}{{"refresh", "library", 2 * time.Second, false}, {"settings", "settings", 2 * time.Second, false}, {"catalog", "library", 2 * time.Second, false}, {"start", "detail", 100 * time.Millisecond, false}, {"start", "detail", 2 * time.Second, true}, {"start", "library", 100 * time.Millisecond, true}, {"doctor", "doctor", 100 * time.Millisecond, false}, {"install", "device", 100 * time.Millisecond, false}, {"diagnostics", "settings", 100 * time.Millisecond, true}} {
		m := configured(1)
		m.page = tc.page
		m.selected = "device-0"
		m.lastRequest = uiapi.Request{Action: tc.action, ID: m.selected}
		m.now = tc.elapsed
		if got := m.notifyCompletion(); got != tc.want {
			t.Errorf("%+v: %v", tc, got)
		}
		m.Close()
	}
}

func TestNotificationLifetimeContinuesAfterWindowLosesFocus(t *testing.T) {
	m := configured(1)
	d := driver(t, m, 1280, 800)
	d.Advance(time.Second)
	m.toasts.Show("Saved", "", ui.ToastSuccess)
	d.Paint()
	d.LoseFocus()
	d.Advance(5 * time.Second)
	if m.toasts.Len() != 0 {
		t.Fatal("window focus paused success toast")
	}
	m.toasts.Show("Failure", "Retry", ui.ToastError)
	d.Paint()
	d.Advance(10 * time.Second)
	if m.toasts.Len() != 1 {
		t.Fatal("error toast expired before dismissal")
	}
}

func TestRecoveredTaskDismissesOnlyItsFailure(t *testing.T) {
	m := configured(1)
	defer m.Close()
	m.toasts.Show("Unrelated", "", ui.ToastError)
	m.state.Tasks = []uiapi.Task{{ID: "a", State: "running"}, {ID: "b", State: "running"}}
	observe := func(task uiapi.Task) {
		m.accept(message{observation: true, event: uiapi.Event{Task: &task}})
	}
	for _, id := range []string{"a", "b"} {
		observe(uiapi.Task{ID: id, Name: "iPhone", State: "failed", Error: "timeout", ActionRequired: &uiapi.Guide{Action: "task.retry"}})
	}
	if m.toasts.Len() != 2 {
		t.Fatal("expected one shared error toast in addition to the unrelated error")
	}
	observe(uiapi.Task{ID: "a", State: "running"})
	if m.toasts.Len() != 2 || m.state.Tasks[0].ActionRequired != nil || m.state.Tasks[1].ActionRequired == nil {
		t.Fatal("recovery cleared another task's failure or left stale guidance")
	}
	s := fixture(1)
	s.Tasks = []uiapi.Task{{ID: "a", State: "running"}, {ID: "b", State: "completed"}}
	m.accept(message{observation: true, event: uiapi.Event{Snapshot: &s}})
	if m.toasts.Len() != 2 || len(m.taskErrors) != 0 {
		t.Fatal("expected only the unrelated error and completion toast")
	}
	observe(uiapi.Task{ID: "a", State: "failed", Error: "another failure"})
	observe(uiapi.Task{ID: "a", State: "running"})
	if m.toasts.Len() != 2 {
		t.Fatal("a later failure was not cleared on running")
	}
}

func TestTaskRestartErrorsClearOnMatchingSnapshot(t *testing.T) {
	m := configured(1)
	defer m.Close()
	for i, id := range []string{"a", "b"} {
		op := uint64(i + 1)
		m.bgOps[op] = &bgOperation{taskID: id, action: "task.retry"}
		m.accept(message{background: true, operation: op, event: uiapi.Event{Finished: true, Err: errors.New("retry failed: " + id)}})
	}
	if m.toasts.Len() != 2 {
		t.Fatal("missing background task failures")
	}
	s := fixture(1)
	s.Tasks = []uiapi.Task{{ID: "a", State: "running"}, {ID: "b", State: "failed"}}
	m.bgOps[3] = &bgOperation{taskID: "a", action: "task.resume"}
	m.accept(message{background: true, operation: 3, event: uiapi.Event{Snapshot: &s}})
	if m.toasts.Len() != 1 || m.taskErrors["b"] == 0 {
		t.Fatal("background snapshot did not retire only task a's failure")
	}
	s.Tasks = []uiapi.Task{{ID: "b", State: "complete"}}
	m.accept(message{event: uiapi.Event{Snapshot: &s}})
	if m.toasts.Len() != 0 {
		t.Fatal("refresh left a completed task's failure on screen")
	}
}

func TestBackgroundDeviceFailureNotifiesOnce(t *testing.T) {
	m := configured(1)
	defer m.Close()
	m.state.Devices[0].State = "running"
	s := fixture(1)
	s.Devices[0].State = "failed"
	s.Devices[0].Detail = "Engine exited"
	m.accept(message{observation: true, event: uiapi.Event{Snapshot: &s}})
	m.accept(message{observation: true, event: uiapi.Event{Snapshot: &s}})
	if m.toasts.Len() != 1 {
		t.Fatal("background failure missing or duplicated")
	}
}
