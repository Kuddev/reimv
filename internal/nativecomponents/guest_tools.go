package nativecomponents

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/Kuddev/reimv/internal/store"
)

const (
	ipswReleaseBaseURL      = "https://github.com/blacktop/ipsw/releases/download/v3.1.758"
	rcodesignReleaseBaseURL = "https://github.com/indygreg/apple-platform-rs/releases/download/apple-codesign/0.29.0"
)

// GuestTools holds the open-source host helpers used to prepare the SSH
// recovery ramdisk and guest CFW payload natively without WSL.
type GuestTools struct {
	FirmwareHelper string
	APFSHelper     string
	IPSW           string
	RCodesign      string
}

// FirmwarePackageFor returns the pinned portable firmware patcher package for
// the requested host platform, or ok=false when no prebuilt package exists.
func FirmwarePackageFor(goos, goarch string) (Package, string, bool) {
	if goarch != "amd64" {
		return Package{}, "", false
	}
	switch goos {
	case "windows":
		const name = "reimv-firmware-0.1.9-rc.5-windows-amd64.zip"
		return Package{
			ID:       "ios-firmware",
			Platform: "windows-amd64",
			Required: []string{"manifest.json", "sinapis-firmware.exe"},
			Sources: []Source{{
				Artifact: store.Artifact{
					ID:      "ios-firmware-windows",
					Name:    "iOS 固件补丁工具",
					Version: "53292179054",
					Size:    39162555,
					SHA256:  "5098cc1aa23bc15109818eb72f28b93b3c1a41f845f3edb7dc7b682688deaf18",
					URLs:    []string{releaseURL(name, "https://github.com/Kuddev/reimv/releases/download/v0.1.9-rc.5/"+name)},
				},
			}},
		}, "sinapis-firmware.exe", true
	case "linux":
		const name = "reimv-firmware-0.1.9-rc.5-linux-amd64.tar.gz"
		return Package{
			ID:       "ios-firmware",
			Platform: "linux-amd64",
			Required: []string{"manifest.json", "sinapis-firmware-components"},
			Sources: []Source{{
				Artifact: store.Artifact{
					ID:      "ios-firmware-linux",
					Name:    "iOS 固件补丁工具（Linux x64）",
					Version: "53292179054",
					Size:    88545679,
					SHA256:  "a5daeadc24d152f2a091037af363d43a4428f1efc3953797de9a5823609e734f",
					URLs:    []string{releaseURL(name, "https://github.com/Kuddev/reimv/releases/download/v0.1.9-rc.5/"+name)},
				},
			}},
		}, "sinapis-firmware-components", true
	default:
		return Package{}, "", false
	}
}

// APFSPackageFor returns the pinned LKL userspace APFS helper package.
func APFSPackageFor(goos, goarch string) (Package, string, bool) {
	if goarch != "amd64" {
		return Package{}, "", false
	}
	switch goos {
	case "windows":
		return Package{
			ID:       "ios-apfs",
			Platform: "windows-amd64",
			Required: []string{"manifest.json", "sinapis-apfs.exe", "NOTICE"},
			Sources: []Source{{
				Artifact: store.Artifact{
					ID:      "ios-apfs-windows",
					Name:    "原生 APFS 镜像工具",
					Version: "51498115840",
					Size:    10445135,
					SHA256:  "2458e4c9bbfb986514ff4aae7bf75e96003d5871b1401b568c0ecb771733f14f",
					URLs:    []string{releaseURL("reimv-apfs-windows-amd64.zip", defaultReleaseBaseURL+"/reimv-apfs-windows-amd64.zip")},
				},
			}},
		}, "sinapis-apfs.exe", true
	case "linux":
		return Package{
			ID:       "ios-apfs",
			Platform: "linux-amd64",
			Required: []string{"manifest.json", "sinapis-apfs", "NOTICE"},
			Sources: []Source{{
				Artifact: store.Artifact{
					ID:      "ios-apfs-linux",
					Name:    "原生 APFS 镜像工具（Linux x64）",
					Version: "51498115840",
					Size:    4396125,
					SHA256:  "84db3bbc1504dc3fc2ab348cf0fe4ae410839d843844e5e3f618268b1a388d57",
					URLs:    []string{releaseURL("reimv-apfs-linux-amd64.tar.gz", defaultReleaseBaseURL+"/reimv-apfs-linux-amd64.tar.gz")},
				},
			}},
		}, "sinapis-apfs", true
	default:
		return Package{}, "", false
	}
}

// IPSWPackageFor returns the pinned upstream blacktop/ipsw v3.1.758 package
// used to decrypt Apple Encrypted Archives (.dmg.aea) locally without WSL.
func IPSWPackageFor(goos, goarch string) (Package, string, bool) {
	if goarch != "amd64" {
		return Package{}, "", false
	}
	switch goos {
	case "windows":
		return Package{
			ID:       "ios-ipsw",
			Platform: "windows-amd64",
			Required: []string{"ipsw.exe"},
			Sources: []Source{{
				Artifact: store.Artifact{
					ID:      "ios-ipsw-windows",
					Name:    "ipsw 固件解包工具",
					Version: "3.1.758",
					Size:    31493177,
					SHA256:  "a7a3bb7990e0fbafe1e6b51b7781235fcae6fe5dd52fa5df997cc960b77852e9",
					URLs:    []string{ipswReleaseBaseURL + "/ipsw_3.1.758_windows_x86_64.zip"},
				},
			}},
		}, "ipsw.exe", true
	case "linux":
		return Package{
			ID:       "ios-ipsw",
			Platform: "linux-amd64",
			Required: []string{"ipsw"},
			Sources: []Source{{
				Artifact: store.Artifact{
					ID:      "ios-ipsw-linux",
					Name:    "ipsw 固件解包工具（Linux x64）",
					Version: "3.1.758",
					Size:    46506187,
					SHA256:  "e093ace2423bfb1f3274915014c7042d2ed194b48e97dfbe60460bb10563386f",
					URLs:    []string{ipswReleaseBaseURL + "/ipsw_3.1.758_linux_x86_64.tar.gz"},
				},
			}},
		}, "ipsw", true
	default:
		return Package{}, "", false
	}
}

// RCodesignPackageFor returns the pinned upstream rcodesign 0.29.0 package
// used to ad-hoc sign the paravirtualized graphics driver bundle locally.
func RCodesignPackageFor(goos, goarch string) (Package, string, bool) {
	if goarch != "amd64" {
		return Package{}, "", false
	}
	switch goos {
	case "windows":
		const rel = "apple-codesign-0.29.0-x86_64-pc-windows-msvc/rcodesign.exe"
		return Package{
			ID:       "ios-rcodesign",
			Platform: "windows-amd64",
			Required: []string{rel},
			Sources: []Source{{
				Artifact: store.Artifact{
					ID:      "ios-rcodesign-windows",
					Name:    "rcodesign 本地签名工具",
					Version: "0.29.0",
					Size:    8552693,
					SHA256:  "54bb500e2da7a8de02fcae0f331d1cac6e6d7173b4281042ff9c528ba3159aaa",
					URLs:    []string{rcodesignReleaseBaseURL + "/apple-codesign-0.29.0-x86_64-pc-windows-msvc.zip"},
				},
			}},
		}, rel, true
	case "linux":
		const rel = "apple-codesign-0.29.0-x86_64-unknown-linux-musl/rcodesign"
		return Package{
			ID:       "ios-rcodesign",
			Platform: "linux-amd64",
			Required: []string{rel},
			Sources: []Source{{
				Artifact: store.Artifact{
					ID:      "ios-rcodesign-linux",
					Name:    "rcodesign 本地签名工具（Linux x64）",
					Version: "0.29.0",
					Size:    10704555,
					SHA256:  "dbe85cedd8ee4217b64e9a0e4c2aef92ab8bcaaa41f20bde99781ff02e600002",
					URLs:    []string{rcodesignReleaseBaseURL + "/apple-codesign-0.29.0-x86_64-unknown-linux-musl.tar.gz"},
				},
			}},
		}, rel, true
	default:
		return Package{}, "", false
	}
}

// EnsureGuestTools installs any missing host helper needed for automatic Step 7
// guest installation, reusing verified local paths when already supplied.
func (i Installer) EnsureGuestTools(ctx context.Context, goos, goarch string, local GuestTools, emit func(store.Progress)) (GuestTools, error) {
	result := local
	ensureOne := func(existing string, lookup func(string, string) (Package, string, bool), label string) (string, error) {
		if existing != "" {
			return existing, nil
		}
		pkg, rel, ok := lookup(goos, goarch)
		if !ok {
			return "", errors.New("当前平台尚无内置的" + label + "组件包")
		}
		installed, err := i.Ensure(ctx, pkg, emit)
		if err != nil {
			return "", err
		}
		return filepath.Join(installed.Directory, filepath.FromSlash(rel)), nil
	}
	var err error
	if result.FirmwareHelper, err = ensureOne(result.FirmwareHelper, FirmwarePackageFor, "固件补丁工具"); err != nil {
		return GuestTools{}, err
	}
	if result.APFSHelper, err = ensureOne(result.APFSHelper, APFSPackageFor, "APFS 镜像工具"); err != nil {
		return GuestTools{}, err
	}
	if result.IPSW, err = ensureOne(result.IPSW, IPSWPackageFor, "ipsw 解包工具"); err != nil {
		return GuestTools{}, err
	}
	if result.RCodesign, err = ensureOne(result.RCodesign, RCodesignPackageFor, "rcodesign 签名工具"); err != nil {
		return GuestTools{}, err
	}
	return result, nil
}
