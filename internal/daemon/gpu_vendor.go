package daemon

import (
	"slices"
	"sync"
)

const (
	IntelVendorID  uint32 = 0x8086
	NVIDIAVendorID uint32 = 0x10de
	AMDVendorID    uint32 = 0x1002
)

// Overridable in tests so graphics policy behavior stays deterministic across hosts.
var defaultIntelCopyGPU = sync.OnceValue(detectDefaultIntelCopyGPU)

// Enable copy mode by default only when every detected hardware adapter is
// Intel (0x8086). Hybrid laptops with a discrete NVIDIA/AMD GPU normally select
// the discrete Vulkan device and should not pay the copy-mode overhead.
func shouldDefaultCopyModeForVendors(vendors []uint32) bool {
	if len(vendors) == 0 {
		return false
	}
	hasIntel := false
	for _, id := range vendors {
		if id == 0 {
			continue
		}
		if id == IntelVendorID {
			hasIntel = true
			continue
		}
		if id == NVIDIAVendorID || id == AMDVendorID || id != IntelVendorID {
			return false
		}
	}
	return hasIntel
}

func dedupeVendors(vendors []uint32) []uint32 {
	out := make([]uint32, 0, len(vendors))
	for _, v := range vendors {
		if v != 0 && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}
