package engine

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestNativeRootDriveCachePolicy(t *testing.T) {
	for _, host := range []string{"windows", "linux", "darwin"} {
		for _, format := range []string{"raw", "qcow2"} {
			want := "file=disk,if=none,id=root-pci,format=" + format + ",file.locking=off,cache=writeback,aio=threads"
			if format == "qcow2" {
				switch host {
				case "windows":
					want += ",discard=unmap,detect-zeroes=unmap,l2-cache-size=64M,cache-clean-interval=0"
				case "linux":
					want += ",discard=unmap,detect-zeroes=unmap,l2-cache-size=64M,cache-clean-interval=300"
				}
			}
			if got := nativeRootDrive("disk", format, host); got != want {
				t.Errorf("%s %s drive = %q, want %q", host, format, got, want)
			}
		}
	}
}

func TestNativeCommandRootDiskOverlay(t *testing.T) {
	spec := nativeFixture(t)
	disk := filepath.Join(spec.Directory, "Disk.img")
	nvram := filepath.Join(spec.Directory, "nvram.bin")
	sep := filepath.Join(spec.Directory, "SEPStorage")
	if err := os.WriteFile(sep, []byte{0}, 0600); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"raw", "qcow2"} {
		root, readOnly := disk, ""
		if format == "qcow2" {
			root = filepath.Join(spec.Directory, "Disk.qcow2")
			if err := os.WriteFile(root, []byte{0}, 0600); err != nil {
				t.Fatal(err)
			}
			readOnly = ",readonly=on"
		}
		cmd, err := NativeCommand(spec, NativeOptions{Headless: true})
		if err != nil {
			t.Fatal(err)
		}
		var drives []string
		for i, arg := range cmd.Args {
			if arg == "-drive" {
				drives = append(drives, cmd.Args[i+1])
			}
		}
		want := []string{
			"file=" + nvram + ",if=pflash,format=raw,offset=16384,file.locking=off",
			"file=" + nvram + ",if=none,id=aux-pci,format=raw,offset=16384,file.locking=off",
			"file=" + disk + ",if=pflash,format=raw,file.locking=off" + readOnly,
			nativeRootDrive(root, format, runtime.GOOS),
			"file=" + sep + ",if=none,id=sep-storage,format=raw,file.locking=off",
		}
		if !slices.Equal(drives, want) {
			t.Errorf("%s drives = %q, want %q", format, drives, want)
		}
	}
}
