//go:build linux

package daemon

import (
	"os"
	"path/filepath"
	"strings"
)

func hostTimeZoneID() string {
	if tz := strings.TrimSpace(os.Getenv("TZ")); tz != "" {
		tz = strings.TrimPrefix(tz, ":")
		if validIANAZone(tz) {
			return tz
		}
	}
	if data, err := os.ReadFile("/etc/timezone"); err == nil {
		if tz := strings.TrimSpace(string(data)); validIANAZone(tz) {
			return tz
		}
	}
	if target, err := filepath.EvalSymlinks("/etc/localtime"); err == nil {
		const marker = "/zoneinfo/"
		if idx := strings.Index(target, marker); idx >= 0 {
			tz := strings.TrimSpace(target[idx+len(marker):])
			if validIANAZone(tz) {
				return tz
			}
		}
	}
	return ""
}

func validIANAZone(id string) bool {
	if id == "" || len(id) > 128 || strings.HasPrefix(id, "/") || strings.Contains(id, "..") {
		return false
	}
	for _, r := range id {
		if !((r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '/' || r == '_' || r == '-' || r == '+') {
			return false
		}
	}
	return true
}
