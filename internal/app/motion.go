package app

import "github.com/Kuddev/mujica-ui/gfx"

func (m *Model) visualTransform(t gfx.VisualTransform) gfx.VisualTransform {
	if m.settings.ReduceMotion {
		return gfx.VisualTransform{}
	}
	return t
}
