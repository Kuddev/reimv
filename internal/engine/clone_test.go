package engine

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Kuddev/sinapis/internal/vm"
)

func TestNativeCommandCannotWriteSharedCloneBase(t *testing.T) {
	spec := nativeFixture(t)
	path := func(name string) string { return filepath.Join(spec.Directory, name) }
	start := func() error {
		_, err := NativeCommand(spec, NativeOptions{Headless: true})
		return err
	}
	shared := filepath.Join(t.TempDir(), "shared")
	if err := os.Link(path("Disk.img"), shared); err != nil {
		t.Fatal(err)
	}
	if err := start(); err == nil {
		t.Fatal("source raw base writable without its overlay")
	}
	if err := os.WriteFile(path("Disk.qcow2"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := start(); err != nil {
		t.Fatal("private overlay rejected", err)
	}
	if err := os.Link(path("Disk.qcow2"), path(vm.CloneBase)); err != nil {
		t.Fatal(err)
	}
	if err := start(); err == nil {
		t.Fatal("hard-linked writable overlay accepted")
	}
	if err := os.Remove(shared); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path("Disk.qcow2")); err != nil {
		t.Fatal(err)
	}
	if err := start(); err == nil {
		t.Fatal("clone silently reverted to raw disk")
	}
}
