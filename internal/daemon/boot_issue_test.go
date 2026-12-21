package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Kuddev/reimv/internal/vm"
)

const mountPanicLine = "panic(cpu 0 caller 0xfffffff012345678): Failed to mount root device @IOKitBSDInit.cpp:933\r\n"
const mountPanicReport = mountPanicLine + "Debugger message: panic\r\n"

func TestRootMountRequiresSpecificPanic(t *testing.T) {
	for _, text := range []string{
		mountPanicLine, "Debugger message: panic", "Failed to mount root device\nDebugger message: panic",
		strings.Replace(mountPanicReport, "IOKitBSDInit", "other", 1),
		mountPanicLine + "panic(cpu 1): other panic\nDebugger message: panic",
	} {
		if hasRootMountPanic([]byte(text)) {
			t.Fatalf("unexpected issue for %q", text)
		}
	}
}

func TestRootMountColdLog(t *testing.T) {
	for _, mode := range []string{"fresh", "history", "warm", "replaced", "truncated"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "engine.log")
			write := func(s string) {
				t.Helper()
				f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				if _, err := f.WriteString(s); err != nil {
					t.Fatal(err)
				}
			}
			write(mountPanicReport + "\n[start]\n")
			log, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
			if err != nil {
				t.Fatal(err)
			}
			// Match the daemon's handle-based identity. On Windows os.Stat(path)
			// may defer file ID lookup until after a path replacement.
			start, err := log.Stat()
			log.Close()
			if err != nil {
				t.Fatal(err)
			}
			if mode == "replaced" {
				if err := os.Rename(path, path+".old"); err != nil {
					t.Fatal(err)
				}
				write(strings.Repeat("x", 1024) + mountPanicReport)
			} else if mode == "truncated" {
				if err := os.WriteFile(path, []byte(mountPanicReport), 0600); err != nil {
					t.Fatal(err)
				}
			} else if mode == "warm" {
				write(mountPanicReport)
			}
			m := NewManager(dir)
			synctest.Test(t, func(t *testing.T) {
				ch := &nativeChannels{ready: make(chan struct{}), closed: make(chan struct{})}
				p := &process{record: vm.Record{Spec: vm.Spec{ID: "phone", Engine: "sinapis-ios", System: "ios"}, State: "starting", Log: path},
					channels: ch, done: make(chan struct{}), coldLog: start, warmStart: mode == "warm"}
				m.active["phone"] = p
				var events []vm.Record
				m.OnState = func(r vm.Record) { events = append(events, r) }
				ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
				defer cancel()
				results := make(chan error, 2)
				for range 2 {
					go func() { _, err := m.WaitReady(ctx, "phone"); results <- err }()
				}
				synctest.Wait()
				if mode != "fresh" {
					if !errors.Is(<-results, context.DeadlineExceeded) || !errors.Is(<-results, context.DeadlineExceeded) || len(events) != 0 {
						t.Fatal("stale issue published", events)
					}
					return
				}
				write(strings.Repeat("x", 32<<10-10) + mountPanicLine + "Debugger mess")
				time.Sleep(750 * time.Millisecond)
				if len(events) != 0 {
					t.Fatal("incomplete report accepted")
				}
				write("age: panic\r\n")
				for range 2 {
					if err := <-results; !errors.Is(err, errRootMount) {
						t.Fatal(err)
					}
				}
				if len(events) != 1 || p.record.BootIssue != "root-mount" || p.record.GuestReady || p.record.State != "starting" || strings.Contains(p.record.Detail, "0x") || p.readiness != nil {
					t.Fatal(p.record, events)
				}
				wire, err := json.Marshal(p.record)
				if err != nil || !strings.Contains(string(wire), `"boot_issue":"root-mount"`) {
					t.Fatal(string(wire), err)
				}
				ch.probe = warmHealthProbe{health: func(context.Context) error { return nil }}
				close(ch.ready)
				r, err := m.WaitReady(ctx, "phone")
				if err != nil || !r.GuestReady || r.State != "running" || r.BootIssue != "" {
					t.Fatal(r, err)
				}
			})
		})
	}
}

func TestRootMountBoundToStartupGeneration(t *testing.T) {
	m := NewManager(t.TempDir())
	start, err := os.Stat("boot_issue_test.go")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	check := &readyCheck{cancel: cancel}
	p := &process{record: vm.Record{Spec: vm.Spec{ID: "phone", Engine: "sinapis-ios", System: "ios"}, State: "starting"}, channels: &nativeChannels{}, coldLog: start, readiness: check}
	m.active["phone"] = p
	gen, _ := p.ensureGenerationLocked()
	m.reportRootMount(ctx, p, check, gen+1)
	m.reportRootMount(ctx, p, &readyCheck{}, gen)
	p.record.State = "paused"
	m.reportRootMount(ctx, p, check, gen)
	p.record.State = "starting"
	m.active["phone"] = &process{}
	m.reportRootMount(ctx, p, check, gen)
	if ctx.Err() != nil || p.record.BootIssue != "" {
		t.Fatal("stale report accepted")
	}
	m.active["phone"] = p
	m.reportRootMount(ctx, p, check, gen)
	if p.record.BootIssue != "root-mount" {
		t.Fatal("missing startup issue")
	}
	p.pausePhoneHealth()
	if p.coldLog != nil || p.record.BootIssue != "" {
		t.Fatal("issue retained across pause")
	}
}
