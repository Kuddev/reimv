package nativeios

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Kuddev/reimv/internal/daemon"
	"github.com/Kuddev/reimv/internal/iosbuild"
	"github.com/Kuddev/reimv/internal/uiapi"
	"github.com/Kuddev/reimv/internal/vm"
)

func TestRendererExitDuringMigration(t *testing.T) {
	for _, tc := range []struct{ name, line, want string }{
		{"device", "reims-vgpu: fatal: platform call commandBuffer: the Vulkan device was lost", "Vulkan"},
		{"texture", "reims-vgpu: fatal: guest_display.present.texture_refused", "texture_refused"},
		{"no evidence", "IOMFB: No Default FB Surface found", "引擎已退出"},
		{"quoted fatal", "guest: reims-vgpu: fatal: the Vulkan device was lost", "首次启动期间引擎已退出"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := os.CreateTemp(t.TempDir(), "log")
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if _, err := f.WriteString("reims-vgpu: fatal: the Vulkan device was lost\n"); err != nil {
				t.Fatal(err)
			}
			info, err := f.Stat()
			if err != nil {
				t.Fatal(err)
			}
			exited := make(chan struct{})
			w := daemon.BootWatch{Record: vm.Record{Log: f.Name()}, LogStart: info, Exited: exited, Done: make(chan struct{}), Stop: func(context.Context, string) error { t.Fatal("unexpected retry"); return nil }}
			trace := traceMigration(t.TempDir(), 1, w, func(string, int64, int64) {})
			bounded, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			data, err := monitorMigration(bounded, w, trace, func(ctx context.Context) error {
				if _, e := f.WriteString(tc.line + " private-path\n"); e != nil {
					return e
				}
				close(exited)
				<-ctx.Done()
				return ctx.Err()
			})
			if data != nil || err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private-path") || tc.name == "no evidence" && strings.Contains(err.Error(), "Vulkan") {
				t.Fatalf("unexpected diagnosis: %v", err)
			}
		})
	}
}

type setupExitController struct {
	watchedBoot
	done, cleaned chan struct{}
}

func (c *setupExitController) FirstBoot(ctx context.Context, id string, start bool, install daemon.GraphicsInstaller) (daemon.BootWatch, error) {
	w, err := c.watchedBoot.FirstBoot(ctx, id, start, install)
	w.Exited = c.done
	w.Done = c.cleaned // daemon cleanup has not completed yet
	return w, err
}

// The engine dies after migration, while the guest's final reply is in flight.
// A late successful RPC must not turn a dead VM into a completed setup.
func TestSetupExitDuringUnlock(t *testing.T) {
	d, _, r, _ := fixture(t)
	if err := d.RunStep(t.Context(), r, "engine", nil); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(d.Root, "preparation", r.Task.ID)
	var bundle iosbuild.Bundle
	if err := readJSON(filepath.Join(r.Request.Directory, "sinapis-bundle.json"), &bundle); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(filepath.Join(work, "install.json"), installReceipt{TaskID: r.Task.ID, ECID: bundle.ECID, GuestFilesVerified: true, BootPrepared: true}); err != nil {
		t.Fatal(err)
	}
	log, err := os.CreateTemp(t.TempDir(), "engine")
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	c := &setupExitController{done: make(chan struct{}), cleaned: make(chan struct{})}
	c.ready, c.record.Log = true, log.Name()
	d.Controller = c
	if err := d.RunStep(t.Context(), r, "boot", nil); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(work, "boot.json")
	prior := bootReceipt{TaskID: r.Task.ID, VMID: c.record.ID, ECID: bundle.ECID, GuestReady: true, MigrationDone: true, AutoLockNever: true, WallpaperApplied: true}
	if err := writeJSON(path, prior); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		var call struct {
			ID     uint64
			Method string
		}
		if err := json.NewDecoder(request.Body).Decode(&call); err != nil {
			t.Error(err)
			return
		}
		var result map[string]bool
		switch call.Method {
		case "setup.status":
			result = map[string]bool{"data_migration_done": true, "setup_done": true}
		case "screen.unlock":
			if _, err := log.WriteString("reims-vgpu: fatal: guest_display.present.texture_refused private-path\n"); err != nil {
				t.Error(err)
			}
			close(c.done)
			result = map[string]bool{"locked": false}
		default:
			t.Errorf("unexpected replay: %s", call.Method)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": call.ID, "result": result})
	}))
	defer server.Close()
	c.record.Endpoint = server.URL
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	err = d.RunStep(ctx, r, "setup", func(step uiapi.Step) {
		if strings.Contains(step.Detail, "释放设备锁") {
			close(c.cleaned)
		}
	})
	select {
	case <-c.cleaned:
	default:
		t.Fatal("published a retryable failure while the old child still owned the VM")
	}
	if err == nil || !strings.Contains(err.Error(), "texture_refused") || strings.Contains(err.Error(), "private-path") {
		t.Fatalf("expected renderer failure during unlock, got %v", err)
	}
	var got bootReceipt
	if err := readJSON(path, &got); err != nil || got != prior || c.starts != 1 || c.stops != 0 {
		t.Fatalf("receipt=%+v starts=%d stops=%d err=%v", got, c.starts, c.stops, err)
	}
}

func TestSetupWatchChildLifetime(t *testing.T) {
	log, err := os.CreateTemp(t.TempDir(), "engine")
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	if _, err := log.WriteString("reims-vgpu: fatal: the Vulkan device was lost\n"); err != nil {
		t.Fatal(err)
	}
	start, err := log.Stat()
	if err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	w := daemon.BootWatch{Record: vm.Record{Log: log.Name()}, LogStart: start, Exited: exited, Done: make(chan struct{})}
	w.ExitCode = func() (int, bool) { code := uint32(0xc0000005); return int(code), true }
	trace := &migrationTrace{watch: w}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	joined := false
	err = trace.watchSetup(ctx, func(ctx context.Context) error {
		close(exited)
		<-ctx.Done()
		joined = true
		return ctx.Err()
	})
	if !joined || ctx.Err() != nil || err == nil || !strings.Contains(err.Error(), "引擎已退出") || strings.Contains(err.Error(), "Vulkan") {
		t.Fatalf("unexpected exit or historical diagnostic: joined=%v err=%v", joined, err)
	}
	if runtime.GOOS == "windows" && !strings.Contains(err.Error(), "访问冲突 0xC0000005") {
		t.Fatal(err)
	}
	run := func(context.Context) error { t.Error("started setup on a dead child"); return nil }
	if err := trace.watchSetup(ctx, run); err == nil {
		t.Fatal("accepted an already exited child")
	}
	cancel()
	if err := trace.watchSetup(ctx, run); !errors.Is(err, context.Canceled) {
		t.Fatalf("user cancellation lost: %v", err)
	}
}

func TestSetupRetryPreservesVerifiedProgressOnly(t *testing.T) {
	d, _, r, inputs := fixture(t)
	if err := d.RunStep(t.Context(), r, "engine", nil); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(d.Root, "preparation", r.Task.ID)
	var bundle iosbuild.Bundle
	if err := readJSON(filepath.Join(r.Request.Directory, "sinapis-bundle.json"), &bundle); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(filepath.Join(work, "install.json"), installReceipt{TaskID: r.Task.ID, ECID: bundle.ECID, GuestFilesVerified: true, BootPrepared: true}); err != nil {
		t.Fatal(err)
	}
	c := &bootControllerFixture{ready: true}
	d.Controller = c
	if err := d.RunStep(t.Context(), r, "boot", nil); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(work, "boot.json")
	for _, same := range []bool{true, false} {
		prior := bootReceipt{TaskID: r.Task.ID, VMID: c.record.ID, ECID: bundle.ECID, GuestReady: true, MigrationDone: true, WallpaperApplied: true, AutoLockNever: true, Unlocked: true}
		if !same {
			prior.ECID++
		}
		if err := writeJSON(path, prior); err != nil {
			t.Fatal(err)
		}
		lost := errors.New("guest stopped before status response")
		err := d.firstBoot(t.Context(), r, work, inputs, func(string, int64, int64) {}, func(context.Context, vm.Record, *migrationTrace) error { return lost })
		if !errors.Is(err, lost) {
			t.Fatal(err)
		}
		var got bootReceipt
		if err := readJSON(path, &got); err != nil {
			t.Fatal(err)
		}
		if !got.GuestReady || got.Unlocked || got.MigrationDone != same || got.WallpaperApplied != same || got.AutoLockNever != same {
			t.Fatalf("same=%v unexpected receipt %+v", same, got)
		}
	}
}
