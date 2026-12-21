package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Kuddev/reimv/internal/vm"
)

func forceStopPhone(t *testing.T) (*Manager, *process, net.Listener) {
	t.Helper()
	m := NewManager(t.TempDir())
	spec, err := m.library.Create(vm.Spec{Name: "phone", Engine: "sinapis-ios", Directory: t.TempDir(), Runtime: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	p := &process{record: vm.Record{Spec: spec, State: "running"}, done: make(chan struct{}),
		channels: &nativeChannels{probe: warmHealthProbe{}, closed: make(chan struct{})}, qmp: "tcp://" + l.Addr().String()}
	m.active[spec.ID] = p
	return m, p, l
}

func TestForceStopRejectsUnconfirmedOrMismatchedProcess(t *testing.T) {
	m, p, _ := forceStopPhone(t)
	id, qmp := p.record.ID, p.qmp
	ctx, cancel := context.WithCancel(t.Context())
	m.OnState = func(vm.Record) { cancel() }
	if _, err := m.Stop(ctx, id); !errors.Is(err, context.Canceled) || p.record.State != "stopping" {
		t.Fatal(err, p.record)
	}
	m.OnState = nil
	reject := func(reason string) {
		t.Helper()
		if m.CanForceStop(id) {
			t.Fatal("advertised force-stop", reason)
		}
		if _, err := m.ForceStop(t.Context(), id, true); err == nil {
			t.Fatal("accepted force-stop", reason)
		}
	}
	reject("cancelled, not timed out")
	retry, stop := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer stop()
	if _, err := m.Stop(retry, id); !errors.Is(err, context.DeadlineExceeded) || !m.CanForceStop(id) {
		t.Fatal(err, p.record)
	}
	if _, err := m.ForceStop(t.Context(), id, false); err == nil {
		t.Fatal("missing confirmation")
	}
	p.control.Lock()
	if _, err := m.ForceStop(t.Context(), id, true); err == nil {
		t.Fatal("concurrent control")
	}
	p.control.Unlock()
	p.record.State = "running"
	reject("no longer stopping")
	p.record.State = "stopping"
	p.record.System = "macos"
	reject("not iOS")
	p.record.System = "ios"
	p.qmp = ""
	reject("no monitor")
	p.qmp = qmp + "0"
	reject("monitor replaced")
	p.qmp = qmp
	p.channels.displayQMP = qmp
	reject("display monitor")
	p.channels.displayQMP = ""
	m.active["other"] = &process{qmp: qmp, record: vm.Record{State: "running"}}
	reject("shared monitor")
	delete(m.active, "other")
	m.active[id] = &process{record: p.record, done: make(chan struct{}), channels: p.channels, qmp: qmp}
	reject("replacement with identical detail and monitor")
	m.active[id] = p
	close(p.channels.closed)
	reject("exiting child")
}

func TestForceStopQMPRequiresObservedExit(t *testing.T) {
	for _, mode := range []string{"exited", "replyOnly", "replaced"} {
		t.Run(mode, func(t *testing.T) {
			m, p, listener := forceStopPhone(t)
			id := p.record.ID
			if err := os.WriteFile(filepath.Join(p.record.Directory, ".sinapis-run.json"), []byte("{}"), 0600); err != nil {
				t.Fatal(err)
			}
			grace, stop := context.WithTimeout(t.Context(), 100*time.Millisecond)
			defer stop()
			if _, err := m.Stop(grace, id); !errors.Is(err, context.DeadlineExceeded) || !m.CanForceStop(id) {
				t.Fatal(err, p.record)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			peer := make(chan error, 1)
			go func() {
				conn, err := listener.Accept()
				if err != nil {
					peer <- err
					return
				}
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(3 * time.Second))
				in, out := json.NewDecoder(conn), json.NewEncoder(conn)
				out.Encode(map[string]any{"QMP": map[string]any{}})
				for _, command := range []string{"qmp_capabilities", "quit"} {
					var request struct {
						Execute string
						ID      uint64
					}
					if in.Decode(&request) != nil || request.Execute != command {
						peer <- errors.New("unexpected QMP command: " + request.Execute)
						return
					}
					if err := out.Encode(map[string]any{"return": map[string]any{}, "id": request.ID}); err != nil {
						peer <- err
						return
					}
				}
				if mode == "replyOnly" {
					// Wait for the QMP client to close after reading the reply.
					_, _ = conn.Read(make([]byte, 1))
					cancel()
				} else {
					m.mu.Lock()
					if mode == "replaced" {
						m.active[id] = &process{}
					}
					p.record.State = "stopped"
					close(p.done)
					m.mu.Unlock()
				}
				peer <- nil
			}()
			record, err := m.ForceStop(ctx, id, true)
			listener.Close()
			if peerErr := <-peer; peerErr != nil {
				t.Fatal(peerErr)
			}
			if mode == "exited" {
				if err != nil || record.State != "stopped" || m.CanForceStop(id) {
					t.Fatal(record, err)
				}
			} else if err == nil || record.State == "stopped" {
				t.Fatal("unconfirmed exit reported success", record)
			}
			if mode == "replyOnly" && (!errors.Is(err, context.Canceled) || p.record.State != "stopping" || !m.CanForceStop(id)) {
				t.Fatal("lost pending shutdown", p.record, err)
			}
			if !hasRunMarker(p.record.Directory) {
				t.Fatal("force-stop touched the run marker")
			}
		})
	}
}
