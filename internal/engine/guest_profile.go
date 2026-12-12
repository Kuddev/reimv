package engine

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/Kuddev/sinapis/internal/vm"
)

// GuestProfile binds a board and its boot protocol to a reusable ARM64 CPU
// profile. Only implemented boards are selectable from a VM package.
type GuestProfile struct {
	Board            string
	CPU              ARM64AccelProfile
	DefaultMemoryGiB int
	requiredFiles    []string
	boot             func(spec vm.Spec, cpus, hz int, headless bool) (guestBoot, error)
}

// Keep the board's firmware devices in their original QEMU drive order.
type guestBoot struct {
	smp            string
	firmwareArgs   []string
	machineOptions string // QEMU machine properties, including the leading comma.
	beforeRoot     []string
	afterRoot      []string
	usbGlobal      string
	displayEnv     []string
}

func NativeGuestProfile(spec vm.Spec) (GuestProfile, error) {
	switch spec.System {
	case "", "ios": // Older iOS packages omit System.
		if spec.Engine == "sinapis-ios" {
			return iosGuestProfile(), nil
		}
	case "macos":
		return GuestProfile{}, errors.New("尚未实现 macos-arm64 客体引导")
	}
	return GuestProfile{}, fmt.Errorf("引擎 %q 不支持原生客体系统 %q", spec.Engine, spec.System)
}

func validateNative(spec vm.Spec) (vm.DiskBase, error) {
	profile, err := NativeGuestProfile(spec)
	if err != nil {
		return vm.DiskBase{}, err
	}
	return profile.validateFiles(spec)
}

func (p GuestProfile) validateFiles(spec vm.Spec) (vm.DiskBase, error) {
	if err := regular(NativeExecutable(spec.Runtime)); err != nil {
		return vm.DiskBase{}, err
	}
	for _, name := range p.requiredFiles {
		if err := regular(filepath.Join(spec.Directory, name)); err != nil {
			return vm.DiskBase{}, err
		}
	}
	return vm.FindDiskBase(spec.Directory)
}
