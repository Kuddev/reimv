package daemon

import (
	"bytes"
	"context"
	"errors"
	"os"
	"regexp"
	"time"

	"github.com/Kuddev/reimv/internal/vm"
)

var errRootMount = errors.New("无法读取启动盘。请确认设备已关机后再试。")

// A confirmed panic is not a slow boot, a lost display or an ordinary probe
// timeout. Only normal shutdown is permitted here. Forced quit still needs a
// separate explicit user decision after the daemon has observed a timeout.
func (m *Manager) canCleanFailedBootLocked(id string, p *process) bool {
	return p != nil && m.active[id] == p && p.record.ID == id && p.record.State == "starting" &&
		p.record.BootIssue == "root-mount" && !p.record.GuestReady && p.record.NativeGuestID() == vm.IOSARM64 &&
		!p.warmStart && p.bootLog == nil && p.channels != nil && !p.recovering && m.canProbe(p)
}

func (m *Manager) cleanFailedBoot(p *process) {
	m.mu.Lock()
	id := p.record.ID
	ok := m.canCleanFailedBootLocked(id, p)
	m.mu.Unlock()
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, _ = m.stopMatching(ctx, id, p)
}

var rootMountPanic = regexp.MustCompile(`panic\(cpu [0-9]+(?: caller 0x[0-9a-fA-F]+)?\): Failed to mount root device @IOKitBSDInit\.cpp:[0-9]+[ \t]*\r?\n`)

// Keep both signatures in the same small panic report, even across writes.
func hasRootMountPanic(data []byte) bool {
	for {
		i := bytes.Index(data, []byte("Debugger message: panic"))
		if i < 0 {
			return false
		}
		before := data[max(0, i-4096):i]
		if start := bytes.LastIndex(before, []byte("panic(cpu ")); start >= 0 && rootMountPanic.Match(before[start:]) {
			return true
		}
		data = data[i+len("Debugger message: panic"):]
	}
}

// The file identity and offset were captured on the engine's append handle
// before spawn. Log observation is optional and never holds the manager lock.
func (m *Manager) watchColdLog(ctx context.Context, p *process, check *readyCheck, gen uint64, path string, start os.FileInfo) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(start, info) {
		return
	}
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	offset := start.Size()
	const overlap = 4096 + len("Debugger message: panic")
	var buf [32<<10 + overlap]byte
	tail := 0
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		st, err := f.Stat()
		if err != nil || !os.SameFile(start, st) || st.Size() < offset {
			return
		}
		for offset < st.Size() && ctx.Err() == nil {
			n, err := f.ReadAt(buf[tail:tail+int(min(32<<10, st.Size()-offset))], offset)
			if err != nil {
				return
			}
			offset += int64(n)
			data := buf[:tail+n]
			if hasRootMountPanic(data) {
				m.reportRootMount(ctx, p, check, gen)
				return
			}
			tail = copy(buf[:overlap], data[max(0, len(data)-overlap):])
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (m *Manager) reportRootMount(ctx context.Context, p *process, check *readyCheck, gen uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if ctx.Err() != nil || !m.canProbe(p) || p.generation != gen || p.readiness != check || p.coldLog == nil ||
		p.record.State != "starting" || p.record.GuestReady || p.warmStart || p.record.NativeGuestID() != vm.IOSARM64 {
		return
	}
	// Stop only this health wait. An explicit subsequent health request can
	// still confirm genuine readiness; lifecycle and disk ownership stay intact.
	p.coldLog = nil
	p.record.BootIssue = "root-mount"
	p.record.Detail = errRootMount.Error()
	check.bootErr = errRootMount
	check.cancel()
	if m.OnState != nil {
		m.OnState(p.record)
	}
}
