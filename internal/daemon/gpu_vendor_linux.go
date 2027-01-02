//go:build linux

package daemon

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func detectHardwareGPUVendors() []uint32 {
	matches, err := filepath.Glob("/sys/class/drm/card[0-9]*/device/vendor")
	if err != nil {
		return nil
	}
	var vendors []uint32
	for _, path := range matches {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		text := strings.TrimSpace(string(data))
		v, err := strconv.ParseUint(text, 0, 32)
		if err != nil || v == 0 {
			continue
		}
		vendors = append(vendors, uint32(v))
	}
	return dedupeVendors(vendors)
}

func detectDefaultIntelCopyGPU() bool {
	return shouldDefaultCopyModeForVendors(detectHardwareGPUVendors())
}
