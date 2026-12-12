package vm

// GuestProfileID identifies a package layout, not an available accelerator.
type GuestProfileID string

const (
	IOSARM64   GuestProfileID = "ios-arm64"
	MacOSARM64 GuestProfileID = "macos-arm64"

	ARM64EFIFirmware = "QEMU_EFI.fd"
)

func (s Spec) NativeGuestID() GuestProfileID {
	// The original native engine identifier is part of the package schema.
	if s.Engine != "sinapis-ios" {
		return ""
	}
	switch s.System {
	case "", "ios": // Older native iOS packages omit System.
		return IOSARM64
	case "macos":
		return MacOSARM64
	}
	return ""
}

// DefaultMemoryGiB must agree across admission, shared RAM and QEMU -m.
func (id GuestProfileID) DefaultMemoryGiB() int {
	switch id {
	case IOSARM64:
		return 6
	case MacOSARM64:
		return 4
	}
	return 0
}

func (s Spec) NativeMemoryGiB() int {
	if s.MemoryGiB != 0 {
		return s.MemoryGiB
	}
	return s.NativeGuestID().DefaultMemoryGiB()
}

// Static boot inputs travel with the source VM, not a cold snapshot.
func (id GuestProfileID) StaticBootFiles() []string {
	switch id {
	case IOSARM64:
		return []string{"OpenAVB.bin", "OpenSEP.bin", "ecid"}
	case MacOSARM64:
		return []string{ARM64EFIFirmware}
	default:
		return nil
	}
}
