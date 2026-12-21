package daemon

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Kuddev/reimv/internal/engine"
	"github.com/Kuddev/reimv/internal/vm"
)

// Only a deadline while waiting for an acknowledged shutdown qualifies. Neither
// a cancelled request nor a failed attempt to request shutdown is sufficient.
func (m *Manager) noteStopTimeoutLocked(ctx context.Context, id string, p *process, qmp string) bool {
	if ctx.Err() != context.DeadlineExceeded || m.active[id] != p || p.record.State != "stopping" ||
		p.record.NativeGuestID() != vm.IOSARM64 || p.channels == nil || qmp == "" || p.qmp != qmp {
		return false
	}
	p.stopTimeoutQMP = qmp
	return true
}

func (m *Manager) CanForceStop(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.canForceStopLocked(id, m.active[id])
}

func (m *Manager) canForceStopLocked(id string, p *process) bool {
	if p == nil || m.active[id] != p || p.record.ID != id || p.record.State != "stopping" ||
		p.record.NativeGuestID() != vm.IOSARM64 || p.channels == nil || p.done == nil ||
		p.stopTimeoutQMP != p.qmp || !strings.HasPrefix(p.qmp, "tcp://127.0.0.1:") || p.channels.displayQMP == p.qmp {
		return false
	}
	select {
	case <-p.done:
		return false
	case <-p.channels.closed:
		return false
	default:
	}
	for otherID, other := range m.active {
		if otherID != id && other.record.State != "stopped" && other.record.State != "failed" &&
			(other.qmp == p.qmp || (other.channels != nil && other.channels.displayQMP == p.qmp)) {
			return false
		}
	}
	return true
}

// ForceStop uses only the original child's private monitor. A QMP reply is not
// an exit: the normal Wait handler remains responsible for ownership and state.
func (m *Manager) ForceStop(ctx context.Context, id string, force bool) (vm.Record, error) {
	if !force || !vm.ValidID(id) {
		return vm.Record{}, errors.New("强制关机需要明确确认并指定设备 ID")
	}
	m.mu.Lock()
	p := m.active[id]
	m.mu.Unlock()
	spec, err := m.library.Read(id)
	if err != nil {
		return vm.Record{}, err
	}
	m.mu.Lock()
	if !m.canForceStopLocked(id, p) || spec.NativeGuestID() != vm.IOSARM64 || spec.Directory != p.record.Directory {
		m.mu.Unlock()
		return vm.Record{}, errors.New("仅可对正常关机已超时且仍在停止的原生 iOS 实例执行强制关机")
	}
	if !p.control.TryLock() {
		m.mu.Unlock()
		return vm.Record{}, errors.New("设备正在处理另一项控制操作")
	}
	defer p.control.Unlock()
	qmp, done := p.qmp, p.done
	m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return vm.Record{}, err
	}
	bounded, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	quitErr := engine.Quit(bounded, qmp)
	select {
	case <-done:
		m.mu.Lock()
		record, current := p.record, m.active[id] == p
		m.mu.Unlock()
		if !current || (record.State != "stopped" && record.State != "failed") {
			return vm.Record{}, errors.New("设备进程已切换或退出状态未确认")
		}
		return stoppedRecord(record)
	case <-bounded.Done():
		return vm.Record{}, fmt.Errorf("强制关机后尚未确认引擎退出：%w", errors.Join(bounded.Err(), quitErr))
	}
}
