package uiapi

import (
	"strings"

	"github.com/Kuddev/reimv/internal/catalog"
)

// WizardFirmware keeps raw IPSWs out of provision requests and metadata probes.
// Only links from the launcher's pinned catalog may be opened in the browser;
// a daemon (including an older one) cannot supply a download-only URL.
func (e Environment) WizardFirmware(versions []Version) (recipes []Version, images []catalog.RestoreImage) {
	osName, arch := e.HostPlatform()
	for _, v := range versions {
		if strings.HasPrefix(v.ID, "ios-iphone17-3-") {
			if _, err := catalog.ResolveInstall("ios", osName, arch, v.Model, v.ID); err != nil {
				continue
			}
		}
		recipes = append(recipes, v)
	}
	// The install picker still works even if the extra offline list is unavailable.
	all, _ := catalog.RestoreImages()
	for _, image := range all {
		if !image.NativeInstall {
			images = append(images, image)
		}
	}
	return recipes, images
}

type RestoreImage = catalog.RestoreImage
