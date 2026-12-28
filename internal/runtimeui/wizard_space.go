package runtimeui

import (
	"errors"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Kuddev/reimv/internal/catalog"
	"github.com/Kuddev/reimv/internal/host"
	"github.com/Kuddev/reimv/internal/uiapi"
)

// Read-only preview for the wizard. The native task still checks its actual
// inputs and final destination independently before starting preparation.
func checkWizardSpace(root string, request uiapi.Request) error {
	if root == "" || request.Path != "" {
		return ErrUnsupported
	}
	version, err := catalog.ResolveInstall(request.System, runtime.GOOS, runtime.GOARCH, request.Model, request.Version)
	if err != nil {
		return err
	}
	directory := request.Directory
	if directory == "" {
		directory = filepath.Join(root, "vms")
	} else if !filepath.IsAbs(directory) || strings.ContainsAny(directory, "\r\n\x00,") {
		return errors.New("设备位置必须是有效的绝对路径")
	}
	same, err := host.SameVolume(root, directory)
	if err != nil {
		return err
	}
	data, device := uiapi.IOSWizardSpace(version.Model, version.Version, version.Build, version.PCCBuild, same)
	if err := host.RequireDiskSpace(root, data); err != nil {
		return err
	}
	return host.RequireDiskSpace(directory, device)
}
