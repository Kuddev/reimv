package nativecomponents

import (
	"os"
	"strings"

	"github.com/Kuddev/reimv/internal/store"
)

const romSource = "https://raw.githubusercontent.com/Lakr233/vphone-cli/1316940501398ea279f960ee7d838f93885730d4/VPhoneExecutable/VPhoneVirtualization/Resources/"

const defaultReleaseBaseURL = "https://github.com/Kuddev/reimv/releases/download/native-components"

func releaseURL(name, fallback string) string {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("SINAPIS_RELEASE_BASE_URL")), "/")
	if base == "" {
		return fallback
	}
	return base + "/" + strings.TrimLeft(name, "/")
}

func bootROMsPackage(platform string) Package {
	roms := Package{ID: "ios-boot-roms", Platform: platform}
	for _, file := range []struct {
		name string
		size int64
		hash string
	}{
		{"OpenAVB/OpenAVB.bin", 460057, "bbcabe73fd39fb92b96fbb4c661c1a15b0f9e5d9411468f7954c4f433911cb9c"},
		{"OpenAVB/LICENSE", 4206, "3163d15f6fd1fff99a7a2f77b178239d6846538ab9092a2686d726e80f64a5a8"},
		{"OpenAVB/APSL-2.0.txt", 19829, "e5881019d8766c1e88a5fe1dbca4ba40c78011d41fcb18f6e9f50df60182685b"},
		{"OpenAVB/README.md", 3006, "0b6a7b0fddaa6b0688044100f008d9aa1746e6f76a05a628cca5cc0fd39a90e2"},
		{"OpenSEP/OpenSEP.bin", 147512, "92690b9c7e900ec0054271dbbc0444ee2d8567c8d41d3a2e491ba011e2b08b12"},
		{"OpenSEP/LICENSE", 1068, "cb68cb38b0ae1dd31af99ee0e239335ec22026ca8837e29d3edb12627c1bfbc6"},
		{"OpenSEP/README.md", 2613, "396007d365c5921bece9acfa98e648bf7633cfebeda6a4386868d74ce4cd1b50"},
	} {
		roms.Sources = append(roms.Sources, Source{File: file.name, Artifact: store.Artifact{ID: "ios-rom-" + strings.ReplaceAll(file.name, "/", "-"), Name: file.name, Version: "1316940", URLs: []string{romSource + file.name}, SHA256: file.hash, Size: file.size}})
		roms.Required = append(roms.Required, file.name)
	}
	return roms
}

// WindowsPackages contains independently downloadable components with verified
// native builds. Release URLs can be overridden with SINAPIS_RELEASE_BASE_URL
// while the embedded SHA-256 digests remain the trust anchor.
// Each call returns independent values so callers cannot mutate the built-ins.
func WindowsPackages() []Package {
	engine := Package{ID: "ios-engine", Platform: "windows-amd64", Required: []string{"manifest.json", "fastqvm.exe", "qemu-img.exe", "reims_vgpu_c.dll", "vulkan-1.dll", "licenses/QEMU-COPYING"}, Sources: []Source{{
		Artifact: store.Artifact{
			ID:      "ios-engine",
			Name:    "原生 iOS 引擎",
			Version: "859ec37",
			Size:    32924658,
			SHA256:  "02e5e8718530b144c631494198d1667ab95f81baaa38578049b088cc3aefd919",
			URLs:    []string{releaseURL("reimv-engine-0.1.8-windows-amd64.zip", "https://github.com/Kuddev/reimv/releases/download/v0.1.8/reimv-engine-0.1.8-windows-amd64.zip")},
		},
	}}}
	restore := Package{ID: "ios-restore", Platform: "windows-amd64", Required: []string{"manifest.json", "sinapis-restore-core.exe", "NOTICE"}, Sources: []Source{{
		Artifact: store.Artifact{
			ID:      "ios-restore",
			Name:    "iOS 恢复工具",
			Version: "286d086",
			Size:    7105851,
			SHA256:  "03d6231e6e702f814320a82b06f86abfb6f73270ea5f4d3f86a6d2f1c3cb6d31",
			URLs:    []string{releaseURL("reimv-restore-windows-amd64.zip", defaultReleaseBaseURL+"/reimv-restore-windows-amd64.zip")},
		},
	}}}
	return []Package{engine, restore, bootROMsPackage("windows-amd64")}
}

// WindowsGraphicsRetryPackage is installed side by side, only for a failed
// setup on a known pre-copy renderer. Keep the normal engine and all saved
// host-components.json plans pinned to their original releases.
func WindowsGraphicsRetryPackage() Package {
	const name = "reimv-engine-0.1.9-rc.1-windows-amd64.zip"
	return Package{
		ID: "ios-graphics-retry", Platform: "windows-amd64",
		Required: []string{"manifest.json", "fastqvm.exe", "qemu-img.exe", "reims_vgpu_c.dll", "renderer-manifest.json", "vulkan-1.dll", "licenses/QEMU-COPYING"},
		Sources: []Source{{Artifact: store.Artifact{
			ID: "ios-graphics-retry", Name: "iOS 图形兼容引擎", Version: "fb2001c",
			Size: 32675615, SHA256: "8797be492199511d1556bc6f926762908a798c8e5d0e6d08ed2d5a1fe062f41d",
			URLs: []string{releaseURL(name, "https://github.com/Kuddev/reimv/releases/download/v0.1.9-rc.1/"+name)},
		}}},
	}
}

// LinuxPackages returns verified Linux amd64 native iOS components (engine and
// boot ROMs). The release base URL can be overridden via SINAPIS_RELEASE_BASE_URL
// while SHA-256 digests remain pinned to verified builds.
func LinuxPackages() []Package {
	engine := Package{
		ID:       "ios-engine",
		Platform: "linux-amd64",
		Required: []string{"manifest.json", "qemu-system-aarch64", "qemu-img", "lib/libreims_vgpu_c.so", "QEMU-COPYING", "NOTICE"},
		Sources: []Source{{
			Artifact: store.Artifact{
				ID:      "ios-engine-linux",
				Name:    "原生 iOS 引擎（Linux x64）",
				Version: "b766c36",
				Size:    111089394,
				SHA256:  "78d2ae78ff286cefc0d537a92d86d5d296495cc4e03d351e45bcbdbc767da9b0",
				URLs: []string{
					releaseURL("sinapis-ios-engine-linux-amd64.tar.gz", defaultReleaseBaseURL+"/sinapis-ios-engine-linux-amd64.tar.gz"),
				},
			},
		}},
	}
	return []Package{engine, bootROMsPackage("linux-amd64")}
}

// PackagesFor returns the verified native component catalog for the requested
// host OS and architecture.
func PackagesFor(goos, goarch string) []Package {
	if goarch != "amd64" {
		return nil
	}
	switch goos {
	case "windows":
		return WindowsPackages()
	case "linux":
		return LinuxPackages()
	default:
		return nil
	}
}
