package catalog

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// The portable helper and guest preparation assets shipped here support the
// verified native iPhone17,3 / cloudOS 23E5207q pairings.
func nativePair(model, version, build, cloudBuild string) bool {
	if model != referenceModel || cloudBuild != "23E5207q" {
		return false
	}
	return (version == "26.6.2" && build == "23G90") || (version == "27.0.1" && build == "24A446")
}

// MinDisplayScale returns the minimum supported display scale factor for an
// iOS version. Upstream compatibility testing verified iOS 27 requires >= 2x.
func MinDisplayScale(version string) int {
	if strings.HasPrefix(strings.TrimSpace(version), "27.") || strings.Contains(version, "-24a") || strings.Contains(version, "-24b") {
		return 2
	}
	return 1
}

func (v Version) installable() bool {
	return v.Runtime == "vphone-cli" || nativePair(v.Model, v.Version, v.Build, v.PCCBuild)
}

// Installable is the wizard catalog. Keep Bundled/Resolve available for
// inspecting historical selections, even when a helper cannot build them.
func Installable(system, hostOS, hostArch string) ([]Version, error) {
	versions, err := Bundled(system, hostOS, hostArch)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(versions, func(v Version) bool { return !v.installable() }), nil
}

func ResolveInstall(system, hostOS, hostArch, model, selected string) (Version, error) {
	v, err := Resolve(system, hostOS, hostArch, model, selected)
	if err == nil && !v.installable() {
		return Version{}, fmt.Errorf("当前原生固件工具不支持 iOS %s（%s）与 cloudOS %s 的组合。请新建 iPhone 16 任务并选择 iOS 26.6.2（23G90）或 iOS 27.0.1（24A446）；已有下载不会被删除", v.Version, v.Build, v.PCCBuild)
	}
	return v, err
}

// RestoreImage is a stock Apple IPSW, not an installation recipe. Signing
// status, CDN availability and the ability to boot are not implied.
type RestoreImage struct {
	Model         string `json:"model"`
	Version       string `json:"version"`
	Build         string `json:"build"`
	URL           string `json:"url"`
	NativeInstall bool   `json:"native_install"`
}

var stableIOS = regexp.MustCompile(`^iOS ((?:26|27)\.\d+(?:\.\d+)?)$`)
var stockBuild = regexp.MustCompile(`^[0-9]{2}[A-Z][0-9]+[a-z]?$`)
var pinnedImages = sync.OnceValues(func() ([]RestoreImage, error) { return parseRestoreImages(bundledFirmware) })

func RestoreImages() ([]RestoreImage, error) {
	images, err := pinnedImages()
	return slices.Clone(images), err
}

func parseRestoreImages(source []byte) ([]RestoreImage, error) {
	block := pairingBlock.FindSubmatch(source)
	if len(block) != 2 {
		return nil, ErrSourceFormat
	}
	var images []RestoreImage
	seen := make(map[string]bool)
	for _, line := range strings.Split(string(block[1]), "\n") {
		entry := pairingLine.FindStringSubmatch(strings.TrimSpace(line))
		if entry == nil {
			continue
		}
		name := stableIOS.FindStringSubmatch(entry[1])
		if name == nil { // Exclude beta and RC builds, even if the OS version matches.
			continue
		}
		if err := validateAppleURL(entry[2]); err != nil {
			return nil, err
		}
		u, _ := url.Parse(entry[2])
		file := strings.Split(path.Base(u.Path), "_")
		if len(file) != 4 || file[0] != referenceModel || file[1] != name[1] || !stockBuild.MatchString(file[2]) || seen[file[1]] {
			return nil, fmt.Errorf("%w：恢复镜像与版本不符或重复：%s", ErrSourceFormat, entry[1])
		}
		seen[file[1]] = true
		images = append(images, RestoreImage{Model: referenceModel, Version: file[1], Build: file[2], URL: entry[2],
			NativeInstall: entry[4] == "cloud264" && nativePair(referenceModel, file[1], file[2], "23E5207q")})
	}
	if len(images) == 0 {
		return nil, ErrSourceFormat
	}
	// The pinned Swift release list is in chronological order.
	slices.Reverse(images)
	return images, nil
}
