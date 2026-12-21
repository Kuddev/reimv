package app

import "github.com/Kuddev/reimv/internal/uiapi"

// The pinned catalog is enough to configure a phone. Size checks are hints,
// never prerequisites, and cannot replace a draft or affect its chosen pairing.
func (m *Model) loadVersionSizes() {
	missing := false
	for i := range m.form.Versions {
		v := &m.form.Versions[i]
		if v.Bytes >= 0 {
			continue
		}
		if n := m.versionSizes[v.ID+"\x00"+v.URL]; n > 0 {
			v.Bytes = n
		} else {
			missing = true
		}
	}
	if missing {
		m.refreshVersionSizes()
	}
}

func (m *Model) refreshVersionSizes() {
	if m.backend == nil || !m.form.Open || m.form.metadataOp != 0 {
		return
	}
	m.form.metadataMessage = ""
	m.runBackground(uiapi.Request{Action: "catalog", ID: "refresh", System: m.form.System})
	m.form.metadataOp = m.backgroundID
}

func (m *Model) stopVersionSizes() {
	id := m.form.metadataOp
	if id == 0 {
		return
	}
	if op := m.bgOps[id]; op != nil {
		op.cancel()
		delete(m.bgOps, id)
	}
	m.form.metadataOp = 0
}

func (m *Model) finishVersionSizes(id uint64, e uiapi.Event) {
	if !m.form.Open || id != m.form.metadataOp {
		return
	}
	m.form.metadataOp = 0
	updated := 0
	if e.Err == nil {
		for i := range m.form.Versions {
			v := &m.form.Versions[i]
			for _, fresh := range e.Versions {
				if v.ID != fresh.ID || v.URL != fresh.URL || v.Model != fresh.Model || fresh.Bytes <= 0 {
					continue
				}
				if m.versionSizes == nil {
					m.versionSizes = make(map[string]int64)
				}
				m.versionSizes[v.ID+"\x00"+v.URL] = fresh.Bytes
				v.Bytes = fresh.Bytes
				updated++
				break
			}
		}
	}
	if updated == len(m.form.Versions) && updated > 0 {
		m.form.metadataMessage = m.tr("下载大小已更新")
	} else {
		m.form.metadataMessage = m.tr("大小暂不可用，可继续配置")
	}
}
