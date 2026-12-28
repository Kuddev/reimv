package nativeios

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Kuddev/reimv/internal/daemon"
	"github.com/Kuddev/reimv/internal/iosbuild"
	"github.com/Kuddev/reimv/internal/vm"
)

func TestRendererExitDuringMigration(t *testing.T) {
	for _, tc := range []struct{ name, line, want string }{
		{"device", "reims-vgpu: fatal: platform call commandBuffer: the Vulkan device was lost", "Vulkan"},
		{"texture", "reims-vgpu: fatal: guest_display.present.texture_refused", "texture_refused"},
		{"no evidence", "IOMFB: No Default FB Surface found", "引擎已退出"},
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
			done := make(chan struct{})
			w := daemon.BootWatch{Record: vm.Record{Log: f.Name()}, LogStart: info, Done: done, Stop: func(context.Context, string) error { t.Fatal("unexpected retry"); return nil }}
			trace := traceMigration(t.TempDir(), 1, w, func(string, int64, int64) {})
			data, err := monitorMigration(t.Context(), w, trace, func(ctx context.Context) error {
				if _, e := f.WriteString(tc.line + " private-path\n"); e != nil {
					return e
				}
				close(done)
				<-ctx.Done()
				return ctx.Err()
			})
			if data != nil || err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private-path") || tc.name == "no evidence" && strings.Contains(err.Error(), "Vulkan") {
				t.Fatalf("unexpected diagnosis: %v", err)
			}
		})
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
