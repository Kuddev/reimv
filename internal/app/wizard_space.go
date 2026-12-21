package app

import (
	"strings"

	"github.com/Kuddev/reimv/internal/uiapi"
)

func (m *Model) stopWizardSpace() {
	if op := m.bgOps[m.form.spaceOp]; op != nil {
		op.cancel()
		delete(m.bgOps, m.form.spaceOp)
	}
	m.form.spaceOp, m.form.spaceError = 0, ""
}

func (m *Model) checkWizardSpace() {
	m.stopWizardSpace()
	if m.backend == nil || !m.form.Open || m.form.Step != 2 || m.form.System != "ios" {
		return
	}
	directory := strings.TrimSpace(m.form.Directory)
	// Check every custom destination. With the default directory, only
	// automatic downloads use the bundled firmware budget.
	for _, v := range m.form.Versions {
		if v.ID == m.form.Version && (v.URL != "" || directory != "") {
			m.runBackground(uiapi.Request{Action: "provision.plan", System: m.form.System, Model: m.form.Model,
				Version: m.form.Version, Directory: directory})
			m.form.spaceOp = m.backgroundID
			return
		}
	}
}

func (m *Model) finishWizardSpace(id uint64, e uiapi.Event) {
	if !m.form.Open || m.form.Step != 2 || id != m.form.spaceOp {
		return
	}
	m.form.spaceOp = 0
	if e.Err != nil {
		m.form.spaceError = e.Err.Error()
	}
}

func (m *Model) wizardSpaceBlocked() bool {
	return m.form.spaceOp != 0 || m.form.spaceError != ""
}
