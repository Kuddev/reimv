package daemon

import (
	"bytes"
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Kuddev/reimv/internal/vm"
)

func TestPhoneResumeClockBudgetStartsAfterBinding(t *testing.T) {
	m := NewManager(t.TempDir())
	m.postReadyClockHook = func(context.Context, *process, uint64) {}
	synctest.Test(t, func(t *testing.T) {
		ch := &nativeChannels{ready: make(chan struct{}), closed: make(chan struct{})}
		ch.client = iosProbeClient(ch.dialGuest)
		defer ch.client.Close()
		health := make(chan struct{})
		ch.probe = warmHealthProbe{health: func(ctx context.Context) error {
			select {
			case <-health:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}}
		p := &process{record: vm.Record{Spec: vm.Spec{ID: "phone", Engine: "sinapis-ios", System: "ios"}, State: "starting"},
			channels: ch, done: make(chan struct{}), warmStart: true, resumePending: true}
		defer close(p.done)
		m.active[p.record.ID] = p
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		finished := make(chan error, 1)
		go func() { _, err := m.WaitReady(ctx, p.record.ID); finished <- err }()

		// A late binding must not consume the only 750ms read-only probe.
		time.Sleep(2 * time.Second)
		calls := 0
		mux := bootPeerWithReply(t, true, func(body []byte) string {
			calls++
			if !bytes.Contains(body, []byte(`"time.clock"`)) || !bytes.Contains(body, []byte(`"params":{}`)) {
				t.Error("unexpected write before health")
			}
			return `{"id":1,"result":{"time":123,"automatic":false}}`
		})
		ch.mu.Lock()
		ch.mux = mux
		close(ch.ready)
		ch.mu.Unlock()
		time.Sleep(time.Second)
		synctest.Wait()
		m.mu.Lock()
		gates := m.evaluateGatesLocked(p)
		m.mu.Unlock()
		if calls != 1 || !gates.ClockResponded || gates.GuestReady || gates.GuestService.Allowed || gates.State != "starting" {
			t.Fatalf("clock requests=%d, gates=%+v", calls, gates)
		}
		close(health)
		if err := <-finished; err != nil || !p.record.GuestReady || p.record.State != "running" {
			t.Fatal("full health did not complete readiness", err, p.record)
		}
	})
}
