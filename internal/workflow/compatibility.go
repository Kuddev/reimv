package workflow

import (
	"context"
	"fmt"
	"strings"

	"github.com/Kuddev/sinapis/internal/guest"
	"github.com/Kuddev/sinapis/internal/ipa"
)

// Check the running guest once, even when only an embedded library has
// a deployment target. Do not compare watchOS requirements with iOS.
func checkCompatibility(ctx context.Context, client Guest, app *ipa.Info) (string, error) {
	for _, b := range app.Binaries {
		if b.Watch {
			continue
		}
		needDevice := b.MinimumOS != "" || len(b.Required) > 0
		for _, s := range b.Slices {
			needDevice = needDevice || s.MinimumOS != "" || s.Arch == "arm64e"
		}
		if !needDevice {
			continue
		}
		data, err := client.RPC(ctx, "device.info", map[string]any{})
		if err != nil {
			return "", fmt.Errorf("检查客体 iOS 版本与设备能力：%w", err)
		}
		version, caps, err := guest.DecodeAppDevice(data)
		if err != nil {
			return "", err
		}
		unknown, err := app.CheckDeviceContext(ctx, ipa.Device{Version: version, Capabilities: caps})
		if err != nil {
			return "", err
		}
		if len(unknown) > 0 {
			return "客体未报告应用要求的设备能力：" + strings.Join(unknown, "、"), nil
		}
		break
	}
	return "", nil
}
