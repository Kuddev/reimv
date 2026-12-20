package design

import (
	"image"
	"image/color"
	"math"
)

// AppIcon renders the ReimV #10 refined vector icon (256x256 canonical space):
// silver-blue squircle (#DBE6FA), deep-navy phone (#0D1E48) with cobalt wave
// split (#2852F4), curved bottom-right cutout, and detached rounded cobalt square.
func RenderAppIcon(size int, monochrome bool, white bool) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	samples := AppIconSampling
	if size <= 64 {
		samples = 4
	}
	for y := range size {
		for x := range size {
			var r, g, b, a float64
			for sy := range samples {
				for sx := range samples {
					u := (float64(x) + (float64(sx)+.5)/float64(samples)) / float64(size)
					v := (float64(y) + (float64(sy)+.5)/float64(samples)) / float64(size)
					px, py := u*256.0, v*256.0
					insideTile := math.Pow(math.Abs((u-.5)*2), AppIconPower)+math.Pow(math.Abs((v-.5)*2), AppIconPower) <= 1
					if !insideTile && !monochrome {
						continue
					}
					inPhone := inPhoneMark256(px, py)
					inPill := inRoundedRect256(px, py, 107, 50, 143, 64, 7)
					inSquare := inRoundedRect256(px, py, 147, 176, 193, 222, 8)
					if monochrome {
						mark := (inPhone && !inPill) || inSquare
						if mark {
							if white {
								r++
								g++
								b++
							}
							a++
						}
						continue
					}
					rr, gg, bb := float64(AppIconGradient[0].Red), float64(AppIconGradient[0].Green), float64(AppIconGradient[0].Blue)
					if inPhone && !inPill {
						if py >= waveY256(px) {
							rr, gg, bb = float64(AppIconAccent.Red), float64(AppIconAccent.Green), float64(AppIconAccent.Blue)
						} else {
							rr, gg, bb = float64(AppIconNavy.Red), float64(AppIconNavy.Green), float64(AppIconNavy.Blue)
						}
					} else if inSquare {
						rr, gg, bb = float64(AppIconAccent.Red), float64(AppIconAccent.Green), float64(AppIconAccent.Blue)
					}
					r += rr
					g += gg
					b += bb
					a++
				}
			}
			count := float64(samples * samples)
			if a > 0 {
				dst.SetNRGBA(x, y, color.NRGBA{
					R: uint8(math.Round(r / a * 255)),
					G: uint8(math.Round(g / a * 255)),
					B: uint8(math.Round(b / a * 255)),
					A: uint8(math.Round(a / count * 255)),
				})
			}
		}
	}
	return dst
}

func inRoundedRect256(x, y, x0, y0, x1, y1, rad float64) bool {
	if x < x0 || x > x1 || y < y0 || y > y1 {
		return false
	}
	cx0, cx1 := x0+rad, x1-rad
	cy0, cy1 := y0+rad, y1-rad
	dx := 0.0
	if x < cx0 {
		dx = cx0 - x
	} else if x > cx1 {
		dx = x - cx1
	}
	dy := 0.0
	if y < cy0 {
		dy = cy0 - y
	} else if y > cy1 {
		dy = y - cy1
	}
	return dx*dx+dy*dy <= rad*rad
}

// inPhoneMark256 matches M57 68 Q57 34 91 34 H159 Q193 34 193 68 V153 C136 153 127 184 127 222 H91 Q57 222 57 188 Z.
func inPhoneMark256(x, y float64) bool {
	if !inRoundedRect256(x, y, 57, 34, 193, 222, 34) {
		return false
	}
	if x > 127 && y > 153 {
		// Evaluate cubic cutout C(193,153 -> 136,153 -> 127,184 -> 127,222)
		// Solve x(t) via 8 binary-search iterations since x(t) decreases monotonically from 193 to 127.
		lo, hi := 0.0, 1.0
		for range 10 {
			mid := 0.5 * (lo + hi)
			if cubic1D(mid, 193, 136, 127, 127) > x {
				lo = mid
			} else {
				hi = mid
			}
		}
		cutY := cubic1D(0.5*(lo+hi), 153, 153, 184, 222)
		if y > cutY {
			return false
		}
	}
	return true
}

// waveY256 evaluates the cobalt wave M57 180 C86 111 162 157 193 75 at horizontal coordinate x.
func waveY256(x float64) float64 {
	if x <= 57 {
		return 180
	}
	if x >= 193 {
		return 75
	}
	lo, hi := 0.0, 1.0
	for range 10 {
		mid := 0.5 * (lo + hi)
		if cubic1D(mid, 57, 86, 162, 193) < x {
			lo = mid
		} else {
			hi = mid
		}
	}
	return cubic1D(0.5*(lo+hi), 180, 111, 157, 75)
}

func cubic1D(t, p0, p1, p2, p3 float64) float64 {
	u := 1.0 - t
	return u*u*u*p0 + 3*u*u*t*p1 + 3*u*t*t*p2 + t*t*t*p3
}
