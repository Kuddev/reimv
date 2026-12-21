package app

import (
	"errors"
	"fmt"
	"image"
	"slices"
	"testing"
	"time"

	"github.com/Kuddev/mujica-ui/gfx"
	"github.com/Kuddev/mujica-ui/headless"
	"github.com/Kuddev/reimv/internal/design"
)

func TestWizardDropdownPaint(t *testing.T) {
	const scale = 1.5
	for _, size := range [][2]int{{1280, 820}, {design.MinWidth, design.MinHeight}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			m := v2Scenario("wizard-config", "light")
			m.page, m.settingsSection = "settings", "引擎"
			m.form.Versions[0].Bytes = -1
			config := m.Config()
			config.Width, config.Height = size[0], size[1]
			s, err := headless.Open(config, nil, headless.Options{Scale: scale})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			d := s.Driver()
			advance := func(dt time.Duration) {
				t.Helper()
				if err := d.Advance(dt); err != nil {
					t.Fatal(err)
				}
			}
			frame := func() *image.RGBA {
				t.Helper()
				img, err := s.Image()
				if errors.Is(err, headless.ErrNoRenderer) {
					t.Skip(err)
				}
				if err != nil {
					t.Fatal(err)
				}
				return img
			}
			advance(time.Second)
			// Presence transforms paint, not hit bounds. Sample the footer button
			// outside every popup while its entrance and exit are still running.
			h, ok := a11yHighestHit(d.Snapshot(), "下一步")
			if !ok {
				t.Fatal("missing 下一步")
			}
			r := h.Bounds
			area := image.Rect(int(r.X*scale), int(r.Y*scale), int((r.X+r.Width)*scale), int((r.Y+r.Height)*scale))
			for _, name := range []string{"分辨率", "机型", "系统版本"} {
				click(t, d, "设备名称")
				advance(time.Second)
				before := frame()
				click(t, d, name)
				for _, open := range []bool{true, false} {
					if !open {
						if err := d.Key(gfx.KeyEscape, 0); err != nil {
							t.Fatal(err)
						}
					}
					advance(50 * time.Millisecond)
					after := frame()
					if slices.ContainsFunc(d.Snapshot().Hits, func(h gfx.Hit) bool { return h.Role == gfx.RoleOption }) != open {
						t.Fatalf("%s: expected open=%t", name, open)
					}
					changed := 0
					for y := area.Min.Y; y < area.Max.Y; y++ {
						for x := area.Min.X; x < area.Max.X; x++ {
							if before.RGBAAt(x, y) != after.RGBAAt(x, y) {
								changed++
							}
						}
					}
					if changed != 0 {
						t.Errorf("%s open=%t changed %d footer pixels in %v", name, open, changed, area)
					}
					advance(time.Second)
				}
			}
		})
	}
}
