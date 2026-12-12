package vm

// GuestProfileID identifies a package layout, not an available accelerator.
type GuestProfileID string

const (
	IOSARM64   GuestProfileID = "ios-arm64"
	MacOSARM64 GuestProfileID = "macos-arm64"
)

func (s Spec) NativeGuestID() GuestProfileID {
	switch s.System {
	case "", "ios": // Older native iOS packages omit System.
		if s.Engine == "sinapis-ios" {
			return IOSARM64
		}
	case "macos":
		return MacOSARM64
	}
	return ""
}

// Static boot inputs travel with the source VM, not a cold snapshot.
func (id GuestProfileID) StaticBootFiles() []string {
	switch id {
	case IOSARM64:
		return []string{"OpenAVB.bin", "OpenSEP.bin", "ecid"}
	default:
		return nil
	}
}
