package design

import "github.com/Kuddev/mujica-ui/gfx"

// Custom 24x24 vector icons supplementing the bundled Lucide subset.
// The sidebar uses mirrored, open chevrons rather than a boxed panel glyph.
func SidebarFoldIcon(open bool) gfx.Icon {
	icon := gfx.Icon{ViewBox: 24, Stroke: 1.65, Cap: gfx.CapRound, Join: gfx.JoinRound}
	for _, x := range []float32{5, 12} {
		edge := x + 5
		if open {
			x, edge = 24-x, 24-edge
		}
		icon.Commands = append(icon.Commands, gfx.MoveTo(edge, 6.5), gfx.LineTo(x, 12), gfx.LineTo(edge, 17.5))
	}
	return icon
}

var (
	SidebarCollapseIcon = SidebarFoldIcon(false)
	SidebarExpandIcon   = SidebarFoldIcon(true)

	// Same 12×20 outline and home indicator as the install queue preview.
	DockPhoneIcon = gfx.Icon{
		ViewBox: 24, Stroke: 1.65, Cap: gfx.CapRound, Join: gfx.JoinRound,
		Commands: []gfx.PathCommand{
			gfx.MoveTo(8.5, 2), gfx.LineTo(15.5, 2), gfx.QuadTo(18, 2, 18, 4.5),
			gfx.LineTo(18, 19.5), gfx.QuadTo(18, 22, 15.5, 22), gfx.LineTo(8.5, 22),
			gfx.QuadTo(6, 22, 6, 19.5), gfx.LineTo(6, 4.5), gfx.QuadTo(6, 2, 8.5, 2), gfx.ClosePath(),
			gfx.MoveTo(11, 19), gfx.LineTo(13, 19),
		},
	}

	MinusIcon = gfx.Icon{
		ViewBox: 24.0,
		Stroke:  2.0,
		Cap:     gfx.CapRound,
		Join:    gfx.JoinRound,
		Commands: []gfx.PathCommand{
			gfx.MoveTo(5.0, 12.0),
			gfx.LineTo(19.0, 12.0),
		},
	}

	VolumeUpIcon = gfx.Icon{
		ViewBox: 24.0,
		Stroke:  2.0,
		Cap:     gfx.CapRound,
		Join:    gfx.JoinRound,
		Commands: []gfx.PathCommand{
			gfx.MoveTo(11.0, 5.0),
			gfx.LineTo(6.0, 9.0),
			gfx.LineTo(2.0, 9.0),
			gfx.LineTo(2.0, 15.0),
			gfx.LineTo(6.0, 15.0),
			gfx.LineTo(11.0, 19.0),
			gfx.ClosePath(),
			gfx.MoveTo(15.5, 8.5),
			gfx.CubicTo(17.5, 10.5, 17.5, 13.5, 15.5, 15.5),
			gfx.MoveTo(19.0, 5.0),
			gfx.CubicTo(22.5, 8.5, 22.5, 15.5, 19.0, 19.0),
		},
	}

	VolumeDownIcon = gfx.Icon{
		ViewBox: 24.0,
		Stroke:  2.0,
		Cap:     gfx.CapRound,
		Join:    gfx.JoinRound,
		Commands: []gfx.PathCommand{
			gfx.MoveTo(11.0, 5.0),
			gfx.LineTo(6.0, 9.0),
			gfx.LineTo(2.0, 9.0),
			gfx.LineTo(2.0, 15.0),
			gfx.LineTo(6.0, 15.0),
			gfx.LineTo(11.0, 19.0),
			gfx.ClosePath(),
			gfx.MoveTo(15.5, 9.0),
			gfx.CubicTo(17.2, 10.7, 17.2, 13.3, 15.5, 15.0),
		},
	}

	CameraIcon = gfx.Icon{
		ViewBox: 24.0,
		Stroke:  2.0,
		Cap:     gfx.CapRound,
		Join:    gfx.JoinRound,
		Commands: []gfx.PathCommand{
			gfx.MoveTo(4.0, 7.0),
			gfx.LineTo(7.5, 7.0),
			gfx.LineTo(9.2, 4.5),
			gfx.LineTo(14.8, 4.5),
			gfx.LineTo(16.5, 7.0),
			gfx.LineTo(20.0, 7.0),
			gfx.LineTo(21.0, 8.0),
			gfx.LineTo(21.0, 18.0),
			gfx.LineTo(20.0, 19.0),
			gfx.LineTo(4.0, 19.0),
			gfx.LineTo(3.0, 18.0),
			gfx.LineTo(3.0, 8.0),
			gfx.ClosePath(),
			gfx.MoveTo(12.0, 9.5),
			gfx.CubicTo(13.9, 9.5, 15.5, 11.1, 15.5, 13.0),
			gfx.CubicTo(15.5, 14.9, 13.9, 16.5, 12.0, 16.5),
			gfx.CubicTo(10.1, 16.5, 8.5, 14.9, 8.5, 13.0),
			gfx.CubicTo(8.5, 11.1, 10.1, 9.5, 12.0, 9.5),
			gfx.ClosePath(),
		},
	}

	MultitaskIcon = gfx.Icon{
		ViewBox: 24.0,
		Stroke:  2.0,
		Cap:     gfx.CapRound,
		Join:    gfx.JoinRound,
		Commands: []gfx.PathCommand{
			gfx.MoveTo(8.0, 5.0),
			gfx.LineTo(19.0, 5.0),
			gfx.LineTo(19.0, 16.0),
			gfx.LineTo(8.0, 16.0),
			gfx.ClosePath(),
			gfx.MoveTo(5.0, 9.0),
			gfx.LineTo(5.0, 19.0),
			gfx.LineTo(15.0, 19.0),
		},
	}

	// Bottom-right three system navigation keys: Back (<), Home (○), Recents (□).
	BackNavIcon = gfx.Icon{
		ViewBox: 24.0,
		Stroke:  2.0,
		Cap:     gfx.CapRound,
		Join:    gfx.JoinRound,
		Commands: []gfx.PathCommand{
			gfx.MoveTo(15.0, 18.0),
			gfx.LineTo(9.0, 12.0),
			gfx.LineTo(15.0, 6.0),
		},
	}

	HomeNavIcon = gfx.Icon{
		ViewBox: 24.0,
		Stroke:  2.0,
		Cap:     gfx.CapRound,
		Join:    gfx.JoinRound,
		Commands: []gfx.PathCommand{
			gfx.MoveTo(12.0, 5.5),
			gfx.CubicTo(15.6, 5.5, 18.5, 8.4, 18.5, 12.0),
			gfx.CubicTo(18.5, 15.6, 15.6, 18.5, 12.0, 18.5),
			gfx.CubicTo(8.4, 18.5, 5.5, 15.6, 5.5, 12.0),
			gfx.CubicTo(5.5, 8.4, 8.4, 5.5, 12.0, 5.5),
			gfx.ClosePath(),
		},
	}

	RecentsNavIcon = gfx.Icon{
		ViewBox: 24.0,
		Stroke:  2.0,
		Cap:     gfx.CapRound,
		Join:    gfx.JoinRound,
		Commands: []gfx.PathCommand{
			gfx.MoveTo(8.5, 6.0),
			gfx.LineTo(15.5, 6.0),
			gfx.QuadTo(18.0, 6.0, 18.0, 8.5),
			gfx.LineTo(18.0, 15.5),
			gfx.QuadTo(18.0, 18.0, 15.5, 18.0),
			gfx.LineTo(8.5, 18.0),
			gfx.QuadTo(6.0, 18.0, 6.0, 15.5),
			gfx.LineTo(6.0, 8.5),
			gfx.QuadTo(6.0, 6.0, 8.5, 6.0),
			gfx.ClosePath(),
		},
	}

	PinIcon = gfx.Icon{
		ViewBox: 24.0,
		Stroke:  2.0,
		Cap:     gfx.CapRound,
		Join:    gfx.JoinRound,
		Commands: []gfx.PathCommand{
			gfx.MoveTo(12.0, 17.0),
			gfx.LineTo(12.0, 22.0),
			gfx.MoveTo(9.0, 3.0),
			gfx.LineTo(15.0, 3.0),
			gfx.LineTo(14.0, 10.0),
			gfx.LineTo(17.0, 13.0),
			gfx.LineTo(7.0, 13.0),
			gfx.LineTo(10.0, 10.0),
			gfx.ClosePath(),
		},
	}
)
