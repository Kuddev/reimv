package design

import (
	"image"
	"image/color"
	"math"
)

// AppIcon renders the ReimV #10 icon: silver-blue rounded tile, deep-navy phone
// silhouette with Dynamic Island pill, curved bottom-right cutout, and detached
// cobalt pixel square. It is reused for packaging and native window icons.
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
					insideTile := inRoundedRect(u, v, 0, 0, 1, 1, 92.0/512.0)
					if !insideTile && !monochrome {
						continue
					}
					inPhone := inPhoneSilhouette(u, v)
					inPill := inRoundedRect(u, v, 222.7/512.0, 83.9/512.0, 288.3/512.0, 102.0/512.0, 9.05/512.0)
					inSquare := inRoundedRect(u, v, 331.5/512.0, 389.0/512.0, 386.0/512.0, 443.5/512.0, 1.5/512.0)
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
					c := AppIconGradient[0].Mix(AppIconGradient[1], float32(v))
					rr, gg, bb := float64(c.Red), float64(c.Green), float64(c.Blue)
					if inPhone {
						rr, gg, bb = float64(AppIconNavy.Red), float64(AppIconNavy.Green), float64(AppIconNavy.Blue)
						if inPill {
							rr, gg, bb = float64(AppIconPill.Red), float64(AppIconPill.Green), float64(AppIconPill.Blue)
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

func inRoundedRect(u, v, x0, y0, x1, y1, rad float64) bool {
	if u < x0 || u > x1 || v < y0 || v > y1 {
		return false
	}
	cx0, cx1 := x0+rad, x1-rad
	cy0, cy1 := y0+rad, y1-rad
	dx := 0.0
	if u < cx0 {
		dx = cx0 - u
	} else if u > cx1 {
		dx = u - cx1
	}
	dy := 0.0
	if v < cy0 {
		dy = cy0 - v
	} else if v > cy1 {
		dy = v - cy1
	}
	return dx*dx+dy*dy <= rad*rad
}

func inPhoneSilhouette(u, v float64) bool {
	const (
		x0  = 127.3 / 512.0
		x1  = 381.9 / 512.0
		y0  = 62.0 / 512.0
		y1  = 447.2 / 512.0
		rad = 57.2 / 512.0
	)
	if !inRoundedRect(u, v, x0, y0, x1, y1, rad) {
		return false
	}
	// Curved bottom-right cutout centered near the bottom-right corner with
	// smooth convex fillet into the bottom edge around u ≈ 0.50.
	const (
		cutCX = 381.9 / 512.0
		cutCY = 450.5 / 512.0
		cutR  = 94.3 / 512.0
	)
	dx, dy := u-cutCX, v-cutCY
	if dx*dx+dy*dy < cutR*cutR {
		return false
	}
	// Soft outer fillet where the concave arc meets the bottom edge (y1).
	const (
		filletX = 256.5 / 512.0
		filletY = 419.0 / 512.0
		filletR = 28.2 / 512.0
	)
	if u > filletX && v > filletY {
		fx, fy := u-filletX, v-filletY
		if fx*fx+fy*fy > filletR*filletR && u < cutCX-cutR*0.65 {
			return false
		}
	}
	return true
}
