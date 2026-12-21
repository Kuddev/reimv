package app

import (
	"fmt"
	"math"

	"github.com/Kuddev/mujica-ui/gfx"
	"github.com/Kuddev/mujica-ui/ui"
	"github.com/Kuddev/reimv/internal/design"
	"github.com/Kuddev/reimv/internal/uiapi"
)

// taskOverallProgress aggregates a task's overall fraction [0, 1], active step index,
// and active step name from real backend step states and byte progress.
func taskOverallProgress(task *uiapi.Task) (fraction float32, activeIdx int, activeName string) {
	if task == nil {
		return 0, 0, ""
	}
	if taskComplete(task) {
		if n := len(task.Steps); n > 0 {
			return design.One, n - 1, task.Steps[n-1].Name
		}
		return design.One, 0, ""
	}
	if len(task.Steps) == 0 {
		return max(design.Zero, min(design.One, task.Progress)), 0, ""
	}
	var sum float32
	foundActive := false
	for idx, s := range task.Steps {
		switch s.State {
		case "complete", "completed", "skipped":
			sum += design.One
		case "running", "paused":
			if !foundActive {
				activeIdx = idx
				activeName = s.Name
				foundActive = true
			}
			if s.Total > 0 {
				sum += max(design.Zero, min(design.One, float32(s.Bytes)/float32(s.Total)))
			}
		default:
			if !foundActive && s.State == "failed" {
				activeIdx = idx
				activeName = s.Name
				foundActive = true
			}
		}
	}
	if !foundActive {
		for idx, s := range task.Steps {
			activeIdx, activeName = idx, s.Name
			if s.State != "complete" && s.State != "completed" && s.State != "skipped" {
				break
			}
		}
	}
	frac := sum / float32(len(task.Steps))
	if task.Progress > frac {
		frac = task.Progress
	}
	return max(design.Zero, min(design.One, frac)), activeIdx, activeName
}

// installLayerIndex maps step progress [0, len(steps)) to the 4 exploded wireframe layers:
// L0: chassis/engine, L1: ARM64 kernel/firmware, L2: iOS system/UI, L3: display/ready.
func installLayerIndex(activeIdx, totalSteps int) int {
	if totalSteps <= 1 {
		return 1
	}
	ratio := float32(activeIdx) / float32(totalSteps)
	switch {
	case ratio < 0.15:
		return 0
	case ratio < 0.56:
		return 1
	case ratio < 0.80:
		return 2
	default:
		return 3
	}
}

func installLayerCaption(layer int) string {
	switch layer {
	case 0:
		return "L1 · 底层引擎基座"
	case 1:
		return "L2 · 内核与固件层"
	case 2:
		return "L3 · 系统与界面层"
	default:
		return "L4 · 屏幕与交互层"
	}
}

// Only the front card paints a phone, S-curve and transfer summary.
func (m *Model) linearInstallStage(c ui.C, task *uiapi.Task) {
	if task == nil {
		return
	}
	progress, activeIdx, activeName := taskOverallProgress(task)
	isDone := taskComplete(task)
	isPaused := task.State == "paused"
	isFailed := task.State == "failed" || (task.Error != "" && !isPaused && task.State != "waiting")
	activeLayer := installLayerIndex(activeIdx, len(task.Steps))

	pal := m.palette
	reduce := m.settings.ReduceMotion || task.State != "running" || task.ActionRequired != nil
	narrow := c.Bounds().Width < design.LinearInstallBreakpoint

	accentCol := pal.Accent
	switch {
	case isDone:
		accentCol = pal.Running
	case isPaused:
		accentCol = pal.Paused
	case isFailed:
		accentCol = pal.Error
	}

	stepTitle := m.tr(activeName)
	stepDetail := ""
	if activeIdx < len(task.Steps) {
		stepDetail = m.tr(task.Steps[activeIdx].Detail)
	}
	layerText := m.tr(installLayerCaption(activeLayer))
	if isDone {
		stepTitle = m.tr("全部步骤已完成")
		stepDetail = ""
		layerText = m.tr("4 / 4 · 全部层级已闭合")
	} else if stepTitle == "" && task.State == "running" {
		stepTitle = m.tr("进行中")
	}

	// Only the visible step contributes live telemetry; byte totals span all steps.
	transfer := ui.State[installTransfer](c, "install-transfer")
	rate, eta := transfer.observe(task, activeIdx, m.now)
	if rate > 0 || eta > 0 {
		// Request an expiry paint even when reduced motion disables animation.
		c.Canvas().RequestFrameIn(transfer.last.at + installRateWindow - m.now)
	} else if len(task.Steps) == 0 {
		eta = task.ETA
	}
	var doneBytes, totalBytes int64
	for _, st := range task.Steps {
		if st.Total > 0 {
			doneBytes += min(max(st.Bytes, 0), st.Total)
			totalBytes += st.Total
		}
	}
	metaLine := m.tr(stateLabel(task.State))
	switch {
	case isDone:
		metaLine = ""
	case isFailed:
		metaLine = m.tr("失败")
	case task.ActionRequired != nil:
		metaLine = m.tr("需要处理")
	case task.State == "waiting":
		metaLine = m.tr("等待")
	case task.State == "running":
		metaLine = m.formatStepETA(eta)
		if rate > 0 {
			if metaLine != "" {
				metaLine = " · " + metaLine
			}
			metaLine = sizeLabel(int64(rate)) + "/s" + metaLine
		}
	}
	if stepTitle == "" {
		stepTitle, metaLine = metaLine, ""
	}
	bytesLine := ""
	if totalBytes > 0 {
		bytesLine = fmt.Sprintf("%.2f / %.2f GB", float64(doneBytes)/float64(design.GigaBytes), float64(totalBytes)/float64(design.GigaBytes))
	}

	phone := func(height float32) {
		ui.Slot(c).FillWidth().Height(height).Draw(func(d *ui.DrawContext) {
			paintExplodedLinearPhone(d.Canvas, d.Rect, activeLayer, isDone, isPaused, isFailed, pal, reduce)
		})
		ui.Text(c, layerText).FontSize(design.FontMicro).Color(pal.Secondary).Mono().Ellipsis()
	}
	center := func() {
		ui.Row(c).FillWidth().Gap(design.S8).Items(ui.Center).Children(func() {
			ui.Text(c, stepTitle).FontSize(design.FontLead).Weight(gfx.WeightMedium).Ellipsis().Fluid()
			if len(task.Steps) > 0 {
				count := fmt.Sprintf("%02d / %02d", activeIdx+1, len(task.Steps))
				ui.Text(c, count).FontSize(design.FontMicro).Color(pal.Tertiary).Mono()
			}
		})
		trackHeight := design.LinearInstallTrackHeight
		if narrow {
			trackHeight = design.S48 + design.S32
		}
		ui.Slot(c).FillWidth().Height(trackHeight).Draw(func(d *ui.DrawContext) {
			paintNonLinearSCurveTrack(d.Canvas, d.Rect, progress, isDone, isPaused, isFailed, pal, reduce)
		})
		if !narrow || stepDetail != "" {
			ui.Text(c, stepDetail).FillWidth().FontSize(design.FontCaption).Color(pal.Secondary).Ellipsis()
		}
	}
	if narrow {
		ui.Column(c).FillWidth().Gap(design.S8).Items(ui.Center).Children(func() {
			phone(design.LinearInstallCompactHeight)
			center()
			m.linearInstallMetrics(c, task, progress, accentCol, metaLine, bytesLine, isDone, true)
			m.taskActions(c, task)
		})
		return
	}
	ui.Row(c).FillWidth().Gap(design.S16).Items(ui.Center).Children(func() {
		ui.Column(c).Fixed(design.LinearInstallPhoneColWidth).Items(ui.Center).Gap(design.S4).Children(func() { phone(design.LinearInstallStageHeight) })
		ui.Column(c).Fluid().Gap(design.S6).Children(center)
		ui.Column(c).Fixed(design.LinearInstallMetricsColWidth).PadLeft(design.S12).Children(func() {
			m.linearInstallMetrics(c, task, progress, accentCol, metaLine, bytesLine, isDone, false)
			ui.Slot(c).FillWidth().Height(design.Hairline).MarginY(design.S12).Background(pal.Hairline)
			m.taskActions(c, task)
		})
	})
}

func (m *Model) linearInstallMetrics(
	c ui.C, task *uiapi.Task,
	progress float32, accentCol gfx.Color, metaLine, bytesLine string, isDone, horizontal bool,
) {
	pal := m.palette
	pctText := fmt.Sprintf("%.0f%%", progress*design.Percent)
	pctColor := pal.Text
	if isDone || task.State == "paused" || task.State == "failed" {
		pctColor = accentCol
	}

	if horizontal {
		ui.Row(c).FillWidth().Gap(design.S12).Items(ui.Center).Children(func() {
			ui.Text(c, pctText).FontSize(design.DetailTitleSize).Weight(gfx.WeightRegular).Color(pctColor).Mono()
			if metaLine != "" {
				ui.Text(c, metaLine).FontSize(design.FontCaption).Color(pal.Secondary).Ellipsis().Grow(1)
			} else {
				ui.Spacer(c)
			}
			if bytesLine != "" {
				ui.Text(c, bytesLine).FontSize(design.FontCaption).Color(pal.Secondary).Mono()
			}
		})
		return
	}

	ui.Column(c).FillWidth().Gap(design.S6).Children(func() {
		ui.Text(c, pctText).FontSize(design.LinearInstallPctSize).LineHeight(design.LinearInstallPctLine).Weight(gfx.WeightRegular).Color(pctColor).Mono()
		if metaLine != "" {
			ui.Text(c, metaLine).FontSize(design.FontCaption).Color(pal.Secondary).Ellipsis()
		}
		if bytesLine != "" {
			ui.Text(c, bytesLine).FontSize(design.FontMicro).Color(pal.Tertiary).Mono()
		}
	})
}

// paintBlueprintGrid paints an ultra-quiet architectural rhythmic coordinate grid.
func paintBlueprintGrid(c *gfx.Canvas, r gfx.Rect, p design.Palette) {
	step := design.LinearInstallGridStep
	if r.Width <= step || r.Height <= step {
		return
	}
	gridCol := p.Text.WithAlpha(design.LinearInstallGridAlpha)
	lineW := design.Hairline
	for x := r.X + step; x < r.X+r.Width; x += step {
		vRect := gfx.Rect{X: x, Y: r.Y, Width: lineW, Height: r.Height}
		c.Fill(vRect, gridCol)
	}
	for y := r.Y + step; y < r.Y+r.Height; y += step {
		hRect := gfx.Rect{X: r.X, Y: y, Width: r.Width, Height: lineW}
		c.Fill(hRect, gridCol)
	}
}

func easeInOutCubicF(x float32) float32 {
	if x < 0 {
		x = 0
	} else if x > 1 {
		x = 1
	}
	if x < 0.5 {
		return 4 * x * x * x
	}
	inv := -2*x + 2
	return 1 - (inv*inv*inv)/2
}

// projectIsoPoint blends between an architectural 2.5D isometric view (flatBlend=0)
// and a crisp front-facing 2D phone (flatBlend=1).
func projectIsoPoint(u, v, cx, cy, zOffset, flatBlend float32) (float32, float32) {
	isoX := u*0.88 - v*0.44
	isoY := u*0.30 + v*0.48 - zOffset
	inv := 1 - flatBlend
	x := cx + isoX*inv + u*flatBlend
	y := cy + isoY*inv + (v-zOffset*0.15)*flatBlend
	return x, y
}

func drawProjectedRoundedRect(c *gfx.Canvas, bounds gfx.Rect, ou, ov, w, h, rad, cx, cy, zOffset, flatBlend float32, stroke gfx.Color, width float32, dashed bool) {
	hw, hh := w*0.5, h*0.5
	rr := min(rad, min(hw, hh))
	b := c.PathBuilder()
	first := true
	addArc := func(acx, acy float32, sa, ea float64) {
		const segs = 7
		for i := 0; i <= segs; i++ {
			a := sa + (ea-sa)*float64(i)/float64(segs)
			u := ou + acx + float32(math.Cos(a))*rr
			v := ov + acy + float32(math.Sin(a))*rr
			px, py := projectIsoPoint(u, v, cx, cy, zOffset, flatBlend)
			if first {
				b.MoveTo(px, py)
				first = false
			} else {
				b.LineTo(px, py)
			}
		}
	}
	addArc(hw-rr, -hh+rr, -math.Pi/2, 0)
	addArc(hw-rr, hh-rr, 0, math.Pi/2)
	addArc(-hw+rr, hh-rr, math.Pi/2, math.Pi)
	addArc(-hw+rr, -hh+rr, math.Pi, math.Pi*1.5)
	b.Close()
	c.DrawPath(b.Path(bounds.Width, bounds.Height), bounds, gfx.PathStyle{
		Stroke:      stroke,
		StrokeWidth: width,
		Dashed:      dashed,
		Cap:         gfx.CapRound,
		Join:        gfx.JoinRound,
	})
}

func drawProjectedLine(c *gfx.Canvas, bounds gfx.Rect, u1, v1, u2, v2, cx, cy, zOffset, flatBlend float32, stroke gfx.Color, width float32, dashed bool) {
	x1, y1 := projectIsoPoint(u1, v1, cx, cy, zOffset, flatBlend)
	x2, y2 := projectIsoPoint(u2, v2, cx, cy, zOffset, flatBlend)
	b := c.PathBuilder()
	b.MoveTo(x1, y1)
	b.LineTo(x2, y2)
	c.DrawPath(b.Path(bounds.Width, bounds.Height), bounds, gfx.PathStyle{
		Stroke:      stroke,
		StrokeWidth: width,
		Dashed:      dashed,
		Cap:         gfx.CapRound,
	})
}

func drawProjectedCircle(c *gfx.Canvas, bounds gfx.Rect, cu, cv, rad, cx, cy, zOffset, flatBlend float32, stroke gfx.Color, width float32) {
	const segs = 20
	b := c.PathBuilder()
	for i := 0; i <= segs; i++ {
		a := float64(i) / float64(segs) * math.Pi * 2
		u := cu + float32(math.Cos(a))*rad
		v := cv + float32(math.Sin(a))*rad
		px, py := projectIsoPoint(u, v, cx, cy, zOffset, flatBlend)
		if i == 0 {
			b.MoveTo(px, py)
		} else {
			b.LineTo(px, py)
		}
	}
	b.Close()
	c.DrawPath(b.Path(bounds.Width, bounds.Height), bounds, gfx.PathStyle{
		Stroke:      stroke,
		StrokeWidth: width,
		Cap:         gfx.CapRound,
		Join:        gfx.JoinRound,
	})
}

// paintExplodedLinearPhone draws the 5.8s looping pure-stroke 4-layer wireframe iPhone:
// front-facing restored -> 2.5D staggered split highlighting the active layer -> auto-merge & restore.
func paintExplodedLinearPhone(c *gfx.Canvas, r gfx.Rect, activeLayer int, done, paused, failed bool, p design.Palette, reduced bool) {
	if r.Width <= design.S48 || r.Height <= design.S48 {
		return
	}
	scale := min(r.Width/(design.LinearInstallPhoneW*design.Two), r.Height/(design.LinearInstallPhoneH+design.S32))
	if scale > design.One {
		scale = design.One
	}
	pw := design.LinearInstallPhoneW * scale
	ph := design.LinearInstallPhoneH * scale
	pr := design.LinearInstallPhoneR * scale
	cx := r.Width * design.Half
	cy := r.Height * design.Half

	accent := p.Accent
	switch {
	case done:
		accent = p.Running
	case paused:
		accent = p.Paused
	case failed:
		accent = p.Error
	}

	now := c.Now()
	animating := !reduced && !c.ReduceMotion() && !done && !paused && !failed
	var tiltAmount, splitAmount float32
	if done {
		tiltAmount, splitAmount = 0, 0
	} else if paused || failed || !animating {
		tiltAmount, splitAmount = 1, 0.92
	} else {
		c.RequestFrameIn(design.FrameInterval)
		period := float64(design.LinearInstallCyclePeriod)
		u := float32(math.Mod(float64(now+design.LinearInstallCycleOffset), period) / period)
		switch {
		case u < 0.14:
			tiltAmount, splitAmount = 0, 0
		case u < 0.36:
			k := (u - 0.14) / 0.22
			tiltAmount = easeInOutCubicF(min(1, k*1.25))
			splitAmount = easeInOutCubicF(max(0, (k-0.16)/0.84))
		case u < 0.62:
			tiltAmount = 1
			splitAmount = 1 + float32(math.Sin(float64((u-0.36)/0.26)*math.Pi))*0.08
		case u < 0.84:
			k := (u - 0.62) / 0.22
			splitAmount = 1 - easeInOutCubicF(min(1, k*1.22))
			tiltAmount = 1 - easeInOutCubicF(max(0, (k-0.22)/0.78))
		default:
			tiltAmount, splitAmount = 0, 0
		}
	}

	flatBlend := design.One - tiltAmount
	ghost := p.Text.WithAlpha(design.LinearInstallGhostAlpha)
	guide := p.Text.WithAlpha(design.LinearInstallGuideAlpha)
	assembled := p.Text.WithAlpha(design.LinearInstallAssembledAlpha)
	strong := p.Text.WithAlpha(design.LinearInstallStrongAlpha)

	// Clean merged front-facing phone (during cycle rest or 100% complete).
	if splitAmount < 0.02 && flatBlend > 0.98 {
		frameCol := strong
		detailCol := assembled
		if done {
			frameCol = accent
			detailCol = accent
		}
		drawProjectedRoundedRect(c, r, 0, 0, pw, ph, pr, cx, cy, 0, 1, frameCol, design.LinearInstallStrokeBase, false)
		drawProjectedRoundedRect(c, r, 0, -ph*0.40, pw*0.28, ph*0.038, ph*0.019, cx, cy, 0, 1, detailCol, design.LinearInstallStrokeThin, false)
		drawProjectedLine(c, r, -pw*0.18, ph*0.42, pw*0.18, ph*0.42, cx, cy, 0, 1, detailCol, design.LinearInstallStrokeMid, false)

		if done {
			// Single-stroke completion check mark centered in the restored phone.
			b := c.PathBuilder()
			b.MoveTo(cx-pw*0.11, cy+ph*0.005)
			b.LineTo(cx-pw*0.025, cy+ph*0.05)
			b.LineTo(cx+pw*0.13, cy-ph*0.04)
			c.DrawPath(b.Path(r.Width, r.Height), r, gfx.PathStyle{
				Stroke:      accent,
				StrokeWidth: design.LinearInstallStrokeHero,
				Cap:         gfx.CapRound,
				Join:        gfx.JoinRound,
			})
		} else {
			// Minimal concentric ReimV geometric mark while resting between split cycles.
			drawProjectedRoundedRect(c, r, 0, 0, pw*0.22, pw*0.22, pw*0.055, cx, cy, 0, 1, accent, design.LinearInstallStrokeMid, false)
		}
		return
	}

	// Compute 4 layer Z offsets (bottom L0 -> top L3).
	maxGap := design.LinearInstallLayerGap * scale
	tSec := float64(now) / float64(design.LinearInstallCyclePeriod) * math.Pi * 2
	zSlots := [4]float32{-1.5, -0.5, 0.5, 1.5}
	var zOffsets [4]float32
	for i := 0; i < 4; i++ {
		z := zSlots[i] * maxGap * splitAmount
		if animating && splitAmount > 0.5 && i == activeLayer {
			z += float32(math.Sin(tSec*2.5)) * 2.2 * scale * splitAmount
		}
		zOffsets[i] = z
	}

	// Vertical blueprint axis guide lines while split.
	if splitAmount > 0.08 {
		guideCol := guide
		guideCol.Alpha *= min(design.One, splitAmount)
		drawProjectedLine(c, r, -pw*0.36, -ph*0.38, -pw*0.36, -ph*0.38, cx, cy, zOffsets[0], flatBlend, guideCol, design.LinearInstallStrokeThin, true)
		x0, y0 := projectIsoPoint(-pw*0.36, -ph*0.38, cx, cy, zOffsets[0], flatBlend)
		x3, y3 := projectIsoPoint(-pw*0.36, -ph*0.38, cx, cy, zOffsets[3], flatBlend)
		bGuide := c.PathBuilder()
		bGuide.MoveTo(x0, y0)
		bGuide.LineTo(x3, y3)
		rx0, ry0 := projectIsoPoint(pw*0.36, ph*0.38, cx, cy, zOffsets[0], flatBlend)
		rx3, ry3 := projectIsoPoint(pw*0.36, ph*0.38, cx, cy, zOffsets[3], flatBlend)
		bGuide.MoveTo(rx0, ry0)
		bGuide.LineTo(rx3, ry3)
		c.DrawPath(bGuide.Path(r.Width, r.Height), r, gfx.PathStyle{
			Stroke:      guideCol,
			StrokeWidth: design.LinearInstallStrokeThin,
			Dashed:      true,
			Cap:         gfx.CapRound,
		})
	}

	detailFade := easeInOutCubicF((splitAmount - 0.14) / 0.34)
	outerFade := easeInOutCubicF(splitAmount / 0.25)

	for i := 0; i < 4; i++ {
		isBuilt := i < activeLayer
		isActive := i == activeLayer
		isFuture := i > activeLayer
		z := zOffsets[i]

		strokeCol := ghost
		strokeW := design.LinearInstallStrokeThin
		if isActive {
			strokeCol = accent
			strokeW = design.LinearInstallStrokeBase
		} else if isBuilt {
			strokeCol = assembled
			strokeW = design.LinearInstallStrokeMid
		}
		if i < 3 {
			strokeCol.Alpha *= outerFade
		}

		useDashed := isFuture
		if i == 3 && splitAmount <= 0.32 {
			useDashed = false
			strokeCol = strong
			strokeW = design.LinearInstallStrokeBase
		}

		drawProjectedRoundedRect(c, r, 0, 0, pw, ph, pr, cx, cy, z, flatBlend, strokeCol, strokeW, useDashed)

		// Inner architectural blueprint details per layer.
		innerCol := ghost
		innerW := design.LinearInstallStrokeThin
		if isActive {
			innerCol = accent
			innerW = design.LinearInstallStrokeMid
		} else if isBuilt {
			innerCol = assembled
		}
		if i < 3 {
			innerCol.Alpha *= detailFade
		}
		if innerCol.Alpha < 0.015 {
			continue
		}

		switch i {
		case 0:
			// L0: Chassis + Camera Ring Blueprint
			drawProjectedRoundedRect(c, r, -pw*0.20, -ph*0.28, pw*0.34, ph*0.19, pw*0.09, cx, cy, z, flatBlend, innerCol, innerW, false)
			drawProjectedCircle(c, r, -pw*0.20, -ph*0.32, pw*0.062, cx, cy, z, flatBlend, innerCol, innerW)
			drawProjectedCircle(c, r, -pw*0.20, -ph*0.24, pw*0.062, cx, cy, z, flatBlend, innerCol, innerW)
		case 1:
			// L1: ARM64 Kernel Chip + 12 Pin Ticks
			cw := pw * 0.31
			drawProjectedRoundedRect(c, r, 0, 0, cw, cw, pw*0.055, cx, cy, z, flatBlend, innerCol, innerW, false)
			drawProjectedRoundedRect(c, r, 0, 0, cw*0.44, cw*0.44, pw*0.025, cx, cy, z, flatBlend, innerCol, innerW, false)
			pinLen := pw * 0.075
			for _, off := range [3]float32{-cw * 0.25, 0, cw * 0.25} {
				drawProjectedLine(c, r, off, -cw*0.5, off, -cw*0.5-pinLen, cx, cy, z, flatBlend, innerCol, innerW, false)
				drawProjectedLine(c, r, off, cw*0.5, off, cw*0.5+pinLen, cx, cy, z, flatBlend, innerCol, innerW, false)
				drawProjectedLine(c, r, -cw*0.5, off, -cw*0.5-pinLen, off, cx, cy, z, flatBlend, innerCol, innerW, false)
				drawProjectedLine(c, r, cw*0.5, off, cw*0.5+pinLen, off, cx, cy, z, flatBlend, innerCol, innerW, false)
			}
		case 2:
			// L2: iOS System UI Skeleton Grid
			drawProjectedRoundedRect(c, r, 0, -ph*0.19, pw*0.68, ph*0.19, pw*0.065, cx, cy, z, flatBlend, innerCol, innerW, false)
			drawProjectedRoundedRect(c, r, -pw*0.18, ph*0.08, pw*0.30, pw*0.30, pw*0.055, cx, cy, z, flatBlend, innerCol, innerW, false)
			drawProjectedRoundedRect(c, r, pw*0.18, ph*0.08, pw*0.30, pw*0.30, pw*0.055, cx, cy, z, flatBlend, innerCol, innerW, false)
			drawProjectedLine(c, r, -pw*0.32, ph*0.28, pw*0.32, ph*0.28, cx, cy, z, flatBlend, innerCol, innerW, false)
		case 3:
			// L3: Display Glass — Dynamic Island + Home Bar
			drawProjectedRoundedRect(c, r, 0, -ph*0.40, pw*0.28, ph*0.038, ph*0.019, cx, cy, z, flatBlend, innerCol, innerW, false)
			drawProjectedLine(c, r, -pw*0.18, ph*0.42, pw*0.18, ph*0.42, cx, cy, z, flatBlend, innerCol, innerW, false)
		}
	}
}

func sampleSCurve(u, x0, x1, baseY float32) (x, y, angle float32) {
	x = x0 + (x1-x0)*u
	rise := design.LinearInstallCurveRise
	wave := design.LinearInstallCurveWave
	smooth := u * u * (3 - 2*u)
	dsmooth := 6 * u * (1 - u)
	sin2 := float32(math.Sin(float64(u) * math.Pi * 2))
	cos2 := float32(math.Cos(float64(u) * math.Pi * 2))
	sin1 := float32(math.Sin(float64(u) * math.Pi))
	cos1 := float32(math.Cos(float64(u) * math.Pi))
	y = baseY + rise*(0.5-smooth) + sin2*wave*sin1
	dydu := -rise*dsmooth + (float32(math.Pi*2)*cos2*sin1+sin2*float32(math.Pi)*cos1)*wave
	angle = float32(math.Atan2(float64(dydu), float64(x1-x0)))
	return x, y, angle
}

func drawRotatedRoundedSquare(c *gfx.Canvas, bounds gfx.Rect, cx, cy, size, rad, angle float32, fill, stroke gfx.Color, strokeW float32) {
	half := size * 0.5
	rr := min(rad, half)
	cosA := float32(math.Cos(float64(angle)))
	sinA := float32(math.Sin(float64(angle)))
	rot := func(lx, ly float32) (float32, float32) {
		return cx + lx*cosA - ly*sinA, cy + lx*sinA + ly*cosA
	}
	b := c.PathBuilder()
	first := true
	addArc := func(acx, acy float32, sa, ea float64) {
		const segs = 5
		for i := 0; i <= segs; i++ {
			a := sa + (ea-sa)*float64(i)/float64(segs)
			px, py := rot(acx+float32(math.Cos(a))*rr, acy+float32(math.Sin(a))*rr)
			if first {
				b.MoveTo(px, py)
				first = false
			} else {
				b.LineTo(px, py)
			}
		}
	}
	addArc(half-rr, -half+rr, -math.Pi/2, 0)
	addArc(half-rr, half-rr, 0, math.Pi/2)
	addArc(-half+rr, half-rr, math.Pi/2, math.Pi)
	addArc(-half+rr, -half+rr, math.Pi, math.Pi*1.5)
	b.Close()
	c.DrawPath(b.Path(bounds.Width, bounds.Height), bounds, gfx.PathStyle{
		Fill:        fill,
		Stroke:      stroke,
		StrokeWidth: strokeW,
		Cap:         gfx.CapRound,
		Join:        gfx.JoinRound,
	})
}

func drawHollowCircle(c *gfx.Canvas, bounds gfx.Rect, cx, cy, rad float32, stroke gfx.Color, strokeW float32) {
	const segs = 24
	b := c.PathBuilder()
	for i := 0; i <= segs; i++ {
		a := float64(i) / float64(segs) * math.Pi * 2
		px := cx + float32(math.Cos(a))*rad
		py := cy + float32(math.Sin(a))*rad
		if i == 0 {
			b.MoveTo(px, py)
		} else {
			b.LineTo(px, py)
		}
	}
	b.Close()
	c.DrawPath(b.Path(bounds.Width, bounds.Height), bounds, gfx.PathStyle{
		Stroke:      stroke,
		StrokeWidth: strokeW,
	})
}

// paintNonLinearSCurveTrack paints the smooth S-curve progress path, start/end precision nodes,
// expanding hollow landing ripple, and the tangent-aligned tumbling pure-stroke brand cube (C).
func paintNonLinearSCurveTrack(c *gfx.Canvas, r gfx.Rect, progress float32, done, paused, failed bool, p design.Palette, reduced bool) {
	if r.Width <= design.LinearInstallCurvePadX*design.Two+design.S16 || r.Height <= design.S24 {
		return
	}
	x0 := design.LinearInstallCurvePadX
	x1 := r.Width - design.LinearInstallCurvePadX
	baseY := r.Height * 0.58

	accent := p.Accent
	switch {
	case done:
		accent = p.Running
	case paused:
		accent = p.Paused
	case failed:
		accent = p.Error
	}
	ghost := p.Text.WithAlpha(design.LinearInstallGhostAlpha)

	// 1. Uncompleted S-curve hairline
	const totalSegs = 64
	bTrack := c.PathBuilder()
	for i := 0; i <= totalSegs; i++ {
		u := float32(i) / float32(totalSegs)
		px, py, _ := sampleSCurve(u, x0, x1, baseY)
		if i == 0 {
			bTrack.MoveTo(px, py)
		} else {
			bTrack.LineTo(px, py)
		}
	}
	c.DrawPath(bTrack.Path(r.Width, r.Height), r, gfx.PathStyle{
		Stroke:      ghost,
		StrokeWidth: design.LinearInstallStrokeMid,
		Cap:         gfx.CapRound,
		Join:        gfx.JoinRound,
	})

	// Start & end micro anchor nodes
	sx, sy, _ := sampleSCurve(0, x0, x1, baseY)
	ex, ey, _ := sampleSCurve(1, x0, x1, baseY)
	nodeR := design.LinearInstallNodeRadius
	startDot := gfx.Rect{X: r.X + sx - nodeR, Y: r.Y + sy - nodeR, Width: nodeR * design.Two, Height: nodeR * design.Two}
	c.Rounded(startDot, nodeR, accent)
	endStroke := ghost
	if done {
		endStroke = accent
	}
	drawHollowCircle(c, r, ex, ey, nodeR, endStroke, design.LinearInstallStrokeMid)

	// 2. Completed active S-curve stroke
	if progress > 0.002 {
		activeSegs := max(6, int(float32(totalSegs)*progress))
		bFill := c.PathBuilder()
		for i := 0; i <= activeSegs; i++ {
			u := (float32(i) / float32(activeSegs)) * progress
			px, py, _ := sampleSCurve(u, x0, x1, baseY)
			if i == 0 {
				bFill.MoveTo(px, py)
			} else {
				bFill.LineTo(px, py)
			}
		}
		c.DrawPath(bFill.Path(r.Width, r.Height), r, gfx.PathStyle{
			Stroke:      accent,
			StrokeWidth: design.LinearInstallStrokeTrack,
			Cap:         gfx.CapRound,
			Join:        gfx.JoinRound,
		})
	}

	// 3. Compute tangent-aligned tumbling cube (C) pose and landing hollow ripple
	uWalker := max(float32(0.03), min(float32(0.97), progress))
	wx, wy, slopeAngle := sampleSCurve(uWalker, x0, x1, baseY)

	now := c.Now()
	animating := !reduced && !c.ReduceMotion() && !failed
	cubeSz := design.LinearInstallCubeSize
	half := cubeSz * design.Half

	var rollAngle, lift, ripplePhase float32
	if animating {
		if paused {
			t := float64(now%design.LinearInstallCyclePeriod) / float64(design.LinearInstallCyclePeriod) * math.Pi * 2
			rollAngle = float32(math.Sin(t*2)) * 0.04
			c.RequestFrameIn(design.FrameInterval)
		} else if done {
			t := float64(now%design.LinearInstallCubePeriod) / float64(design.LinearInstallCubePeriod) * math.Pi * 2
			lift = float32(math.Abs(math.Sin(t))) * 3.0
			c.RequestFrameIn(design.FrameInterval)
		} else {
			frac := float32(now%design.LinearInstallCubePeriod) / float32(design.LinearInstallCubePeriod)
			ripplePhase = frac
			var eased float32
			if frac < 0.5 {
				eased = 2 * frac * frac
			} else {
				inv := -2*frac + 2
				eased = 1 - (inv*inv)/2
			}
			rollAngle = eased * float32(math.Pi/2)
			lift = half * (float32(math.Sqrt2)*float32(math.Sin(float64(rollAngle)+math.Pi/4)) - 1)
			c.RequestFrameIn(design.FrameInterval)
		}
	}

	// Expanding hollow landing ripple at the contact point on the curve
	if animating && !paused && !done && ripplePhase < 0.92 {
		rpCol := accent
		rpCol.Alpha = (1 - ripplePhase) * design.LinearInstallRippleAlpha
		drawHollowCircle(c, r, wx, wy, nodeR+ripplePhase*design.LinearInstallRippleMaxR, rpCol, design.LinearInstallStrokeThin)
	}

	// Offset cube outward along the curve normal so it rolls right ON TOP of the curve
	nx := float32(math.Sin(float64(slopeAngle)))
	ny := -float32(math.Cos(float64(slopeAngle)))
	dist := half + design.S2 + lift
	cubeCX := wx + nx*dist
	cubeCY := wy + ny*dist
	totalAngle := slopeAngle + rollAngle

	outerCol := p.Text
	if done {
		outerCol = accent
	}
	drawRotatedRoundedSquare(c, r, cubeCX, cubeCY, cubeSz, design.LinearInstallCubeRadius, totalAngle, p.Canvas, outerCol, design.LinearInstallStrokeHero)
	drawRotatedRoundedSquare(c, r, cubeCX, cubeCY, design.LinearInstallCubeInner, design.LinearInstallCubeInnerR, totalAngle, gfx.Color{}, accent, design.LinearInstallStrokeMid)
}
