package nativecomponents

import (
	"context"
	"testing"
)

func TestGuestToolPackagesValid(t *testing.T) {
	for _, goos := range []string{"windows", "linux"} {
		for _, lookup := range []struct {
			name string
			fn   func(string, string) (Package, string, bool)
		}{
			{"firmware", FirmwarePackageFor},
			{"apfs", APFSPackageFor},
			{"ipsw", IPSWPackageFor},
			{"rcodesign", RCodesignPackageFor},
		} {
			pkg, rel, ok := lookup.fn(goos, "amd64")
			if !ok {
				t.Fatalf("%s/%s package missing", goos, lookup.name)
			}
			if rel == "" {
				t.Fatalf("%s/%s executable path empty", goos, lookup.name)
			}
			if _, err := pkg.key(); err != nil {
				t.Fatalf("%s/%s invalid package key: %v", goos, lookup.name, err)
			}
		}
	}
}

func TestEnsureGuestToolsReusesLocalPaths(t *testing.T) {
	local := GuestTools{
		FirmwareHelper: "/abs/sinapis-firmware",
		APFSHelper:     "/abs/sinapis-apfs",
		IPSW:           "/abs/ipsw",
		RCodesign:      "/abs/rcodesign",
	}
	got, err := (Installer{}).EnsureGuestTools(context.Background(), "linux", "amd64", local, nil)
	if err != nil {
		t.Fatalf("EnsureGuestTools with all local paths failed: %v", err)
	}
	if got != local {
		t.Fatalf("got %+v, want %+v", got, local)
	}
}
