package daemon

import (
	"testing"
	"time"

	"github.com/Kuddev/reimv/internal/vm"
)

func TestBootCleanupTargetsOnlyTheFailedChild(t *testing.T) {
	m, p, _ := forceStopPhone(t)
	p.record.State = "starting"
	p.record.BootIssue = "root-mount"
	id := p.record.ID
	// A replacement that happens to carry the same label is not the failed child.
	replacement := &process{record: p.record, channels: p.channels}
	m.active[id] = replacement
	m.cleanFailedBoot(p)
	if replacement.record.State != "starting" {
		t.Fatal("stopped replacement")
	}
	m.active[id] = p
	p.record.GuestReady = true
	m.cleanFailedBoot(p)
	p.record.GuestReady = false
	if p.record.State != "starting" {
		t.Fatal("stopped healthy guest")
	}
	requested := make(chan vm.Record, 1)
	m.OnState = func(r vm.Record) { requested <- r }
	finished := make(chan struct{})
	go func() { m.cleanFailedBoot(p); close(finished) }()
	select {
	case rec := <-requested:
		if rec.State != "stopping" || rec.BootIssue != "root-mount" || m.CanForceStop(id) {
			t.Fatal("missing or unsafe cleanup", rec)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("did not request shutdown")
	}
	m.mu.Lock()
	p.record.State = "stopped"
	close(p.done)
	m.mu.Unlock()
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown not observed")
	}
}
