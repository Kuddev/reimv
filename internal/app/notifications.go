package app

import (
	"time"

	"github.com/Kuddev/mujica-ui/ui"
	"github.com/Kuddev/reimv/internal/uiapi"
)

func (m *Model) operationVisible() bool {
	switch m.lastRequest.Action {
	case "start", "start.warm", "start.cold", "stop", "pause", "resume", "restart":
		return (m.page == "detail" || m.page == "device") && m.selected == m.lastRequest.ID
	case "install":
		return m.selected == m.lastRequest.ID && (m.page == "device" || (m.page == "detail" && m.detailTab == "apps"))
	case "launch":
		return m.page == "device" && m.installation.bundleID == m.lastRequest.ID
	case "doctor":
		return m.doctorOpen || m.page == "doctor" || m.page == "runtimes" || !m.settings.Onboarded
	case "runtime", "provision":
		return m.page == "tasks"
	}
	return false
}

func (m *Model) notifyCompletion() bool {
	switch m.lastRequest.Action {
	case "refresh", "settings", "catalog", "apps.list", "logs", "path.open", "notices", "inspect", "ipa.inspect":
		return false
	}
	return !m.operationVisible() || m.now-m.operationStarted > time.Second
}

func (m *Model) showTaskError(taskID, title, detail string) {
	m.clearTaskError(taskID)
	id := m.toasts.Show(title, detail, ui.ToastError)
	if taskID != "" {
		m.taskErrors[taskID] = id
	}
}

func (m *Model) clearTaskError(taskID string) {
	id, ok := m.taskErrors[taskID]
	if !ok {
		return
	}
	delete(m.taskErrors, taskID)
	// The toaster shares an ID for identical titles and descriptions, even
	// when two different devices happen to have the same name and failure.
	for _, other := range m.taskErrors {
		if other == id {
			return
		}
	}
	m.toasts.Close(id)
}

func (m *Model) clearRecoveredTaskErrors(tasks []uiapi.Task) {
	for i := range tasks {
		if len(m.taskErrors) == 0 {
			return
		}
		if tasks[i].State == "running" || taskComplete(&tasks[i]) {
			m.clearTaskError(tasks[i].ID)
		}
	}
}

func (m *Model) notifyTask(task uiapi.Task) {
	if task.State != "completed" && task.State != "complete" && task.State != "failed" {
		return
	}
	for _, previous := range m.state.Tasks {
		if previous.ID != task.ID {
			continue
		}
		if previous.State == task.State {
			return
		}
		title := task.Name + " · " + m.tr(stateLabel(task.State))
		if task.State == "failed" {
			m.showTaskError(task.ID, title, task.Error)
		} else {
			m.toasts.Show(title, task.Error, ui.ToastSuccess)
		}
		return
	}
}

func (m *Model) notifyStoppedDevices(snapshot *uiapi.Snapshot) {
	for _, device := range snapshot.Devices {
		if device.State != "crashed" && device.State != "failed" {
			continue
		}
		for _, previous := range m.state.Devices {
			if previous.ID == device.ID && (previous.State == "running" || previous.State == "starting" || previous.State == "paused") {
				m.toasts.Show(device.Name+" · "+m.tr("设备意外停止"), device.Detail, ui.ToastError)
				break
			}
		}
	}
}
