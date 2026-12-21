package design

import "github.com/Kuddev/mujica-ui/gfx"

// The frame, snapshot and control center tools have distinct 24x24 outlines.
var (
	FrameIcon = gfx.Icon{
		ViewBox: 24, Stroke: 2, Cap: gfx.CapRound, Join: gfx.JoinRound,
		Commands: []gfx.PathCommand{
			gfx.MoveTo(5, 5), gfx.LineTo(19, 5), gfx.QuadTo(21, 5, 21, 7), gfx.LineTo(21, 17),
			gfx.QuadTo(21, 19, 19, 19), gfx.LineTo(5, 19), gfx.QuadTo(3, 19, 3, 17), gfx.LineTo(3, 7), gfx.QuadTo(3, 5, 5, 5),
			gfx.MoveTo(21, 15), gfx.LineTo(16, 10), gfx.LineTo(7, 19),
			gfx.MoveTo(7, 10), gfx.CubicTo(7, 8, 10, 8, 10, 10), gfx.CubicTo(10, 12, 7, 12, 7, 10),
		},
	}
	QuickSnapshotIcon = gfx.Icon{
		ViewBox: 24, Stroke: 2, Cap: gfx.CapRound, Join: gfx.JoinRound,
		Commands: []gfx.PathCommand{
			gfx.MoveTo(5, 4), gfx.LineTo(19, 4), gfx.QuadTo(21, 4, 21, 6), gfx.LineTo(21, 8), gfx.QuadTo(21, 10, 19, 10),
			gfx.LineTo(5, 10), gfx.QuadTo(3, 10, 3, 8), gfx.LineTo(3, 6), gfx.QuadTo(3, 4, 5, 4),
			gfx.MoveTo(5, 14), gfx.LineTo(19, 14), gfx.QuadTo(21, 14, 21, 16), gfx.LineTo(21, 18), gfx.QuadTo(21, 20, 19, 20),
			gfx.LineTo(5, 20), gfx.QuadTo(3, 20, 3, 18), gfx.LineTo(3, 16), gfx.QuadTo(3, 14, 5, 14),
		},
	}
	ControlCenterIcon = gfx.Icon{
		ViewBox: 24, Stroke: 2, Cap: gfx.CapRound, Join: gfx.JoinRound,
		Commands: []gfx.PathCommand{
			gfx.MoveTo(4, 8), gfx.LineTo(6.5, 8), gfx.MoveTo(11.5, 8), gfx.LineTo(20, 8),
			gfx.MoveTo(6.5, 8), gfx.CubicTo(6.5, 4.7, 11.5, 4.7, 11.5, 8), gfx.CubicTo(11.5, 11.3, 6.5, 11.3, 6.5, 8),
			gfx.MoveTo(4, 16), gfx.LineTo(12.5, 16), gfx.MoveTo(17.5, 16), gfx.LineTo(20, 16),
			gfx.MoveTo(12.5, 16), gfx.CubicTo(12.5, 12.7, 17.5, 12.7, 17.5, 16), gfx.CubicTo(17.5, 19.3, 12.5, 19.3, 12.5, 16),
		},
	}
)
