package app

import (
	"fmt"
	"github.com/Kuddev/reimv/internal/uiapi"
)

type deviceLabels struct{ CPU, Memory, Disk, DockHint string }
type badgeKey struct{ system, version string }

func (m *Model) refreshPresentation() {
	m.privateBytes, m.privateKnown = privateUsage(m.state.Devices)
	if m.disk.deviceID != "" && !m.disk.matches(m.currentDevice()) {
		m.disk = diskFeedback{}
	}
	running, total := 0, 0
	// Labels depend on both the snapshot and language. Format only rows
	// that actually enter the viewport before the next reindex.
	clear(m.deviceLabels)
	for i := range m.state.Devices {
		d := &m.state.Devices[i]
		if !releasedSystem(d.System) {
			continue
		}
		total++
		if d.State == "running" {
			running++
		}
	}
	m.librarySubtitle = fmt.Sprintf(m.tr("共 %d 台"), total)
	if running > 0 {
		m.librarySubtitle = fmt.Sprintf(m.tr("%d 台运行中 · 共 %d 台"), running, total)
	}
	m.refreshHostValues()
}

func (m *Model) refreshHostValues() {
	cpuText := m.tr("检测中…")
	if m.state.Environment.CPUs > 0 {
		cpuText = fmt.Sprintf(m.tr("%d 线程"), m.state.Environment.CPUs)
	}
	memText := m.tr("检测中…")
	if m.state.Environment.MemoryGiB > 0 {
		memText = fmt.Sprintf("%d GB", m.state.Environment.MemoryGiB)
	}
	diskText := m.tr("检测中…")
	if m.state.Environment.FreeDiskGiB > 0 {
		diskText = fmt.Sprintf(m.tr("%d GB 可用"), m.state.Environment.FreeDiskGiB)
	}
	accelText := m.tr("自动")
	m.hostValues = [4]string{cpuText, memText, diskText, accelText}
}
func (m *Model) labels(d *uiapi.Device) deviceLabels {
	if v, ok := m.deviceLabels[d.ID]; ok {
		return v
	}
	v := deviceLabels{m.resourceValue(d.Resources.CPUs, m.tr("核")), m.resourceValue(d.Resources.MemoryGiB, "GB"), m.resourceValue(d.Resources.DiskGiB, "GB"), d.Name + " · " + m.tr(stateLabel(d.State))}
	m.deviceLabels[d.ID] = v
	return v
}
func (m *Model) badgeLabel(system, version string) string {
	k := badgeKey{system, version}
	if v, ok := m.badgeLabels[k]; ok {
		return v
	}
	v := shortOS(version, system)
	m.badgeLabels[k] = v
	return v
}
