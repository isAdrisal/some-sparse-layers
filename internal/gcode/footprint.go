package gcode

import (
	"math"
	"strings"
)

type towerFootprint struct {
	cx, cy     float64
	cosA, sinA float64
	minU, maxU float64
	minV, maxV float64
	brimSegs   []moveSeg
	brimScale  float64
}

func (fp towerFootprint) toLocal(x, y float64) (float64, float64) {
	dx := x - fp.cx
	dy := y - fp.cy
	return fp.cx + dx*fp.cosA + dy*fp.sinA, fp.cy - dx*fp.sinA + dy*fp.cosA
}

func (fp towerFootprint) toWorld(u, v float64) (float64, float64) {
	du := u - fp.cx
	dv := v - fp.cy
	return fp.cx + du*fp.cosA - dv*fp.sinA, fp.cy + du*fp.sinA + dv*fp.cosA
}

type preObjectState struct {
	z          float64
	retractLen float64
	retractF   float64
}

func inferFootprint(lines []line, firstLayerBlocks []wipeBlock, cfg config, params towerParams, filIdx int) (towerFootprint, bool) {
	brimIdx := -1
	for i, b := range firstLayerBlocks {
		if isBrimBlock(lines, b) {
			brimIdx = i
			break
		}
	}

	corePts := collectCorePoints(lines, firstLayerBlocks, brimIdx)
	if len(corePts) == 0 && brimIdx >= 0 {
		corePts = collectCorePoints(lines, firstLayerBlocks, -1)
	}
	if len(corePts) == 0 {
		return towerFootprint{}, false
	}

	var brimSegs []moveSeg
	brimScale := 1.0
	if brimIdx >= 0 {
		b := firstLayerBlocks[brimIdx]
		origLayerH := cfg.floatVal("layer_height", filIdx, params.baseZ)
		if origLayerH <= 0 {
			origLayerH = params.baseZ
		}
		origLineW := params.baseLineWidth
		lh, lw, hasLH, hasLW := precedingCommentsDims(lines, b.start)
		if hasLH && lh > 0 {
			origLayerH = lh
		}
		if hasLW && lw > 0 {
			origLineW = lw
		}
		initX, initY, hasX, hasY := modalXYBefore(lines, 0, b.start)
		brimSegs = extractSegments(lines, b.start+1, b.end, initX, initY, hasX, hasY)
		if len(brimSegs) > 0 {
			origArea := crossSection(origLineW, origLayerH)
			newArea := crossSection(params.baseLineWidth, params.baseZ)
			if origArea > 0 {
				brimScale = (newArea / origArea) * params.flowRatio
			} else {
				brimScale = params.flowRatio
			}
		}
	}

	var cx, cy float64
	for _, p := range corePts {
		cx += p[0]
		cy += p[1]
	}
	cx /= float64(len(corePts))
	cy /= float64(len(corePts))

	ang := params.rotationDeg * math.Pi / 180.0
	fp := towerFootprint{
		cx:        cx,
		cy:        cy,
		cosA:      math.Cos(ang),
		sinA:      math.Sin(ang),
		minU:      math.Inf(1),
		maxU:      math.Inf(-1),
		minV:      math.Inf(1),
		maxV:      math.Inf(-1),
		brimSegs:  brimSegs,
		brimScale: brimScale,
	}

	for _, p := range corePts {
		u, v := fp.toLocal(p[0], p[1])
		if u < fp.minU {
			fp.minU = u
		}
		if u > fp.maxU {
			fp.maxU = u
		}
		if v < fp.minV {
			fp.minV = v
		}
		if v > fp.maxV {
			fp.maxV = v
		}
	}
	return fp, true
}

func isBrimBlock(lines []line, b wipeBlock) bool {
	hasPositive := false
	hasXY := false
	for i := b.start; i <= b.end; i++ {
		t := strings.TrimSpace(lines[i].text)
		if len(t) > 0 && t[0] == ';' {
			up := strings.ToUpper(t)
			if strings.Contains(up, "CP EMPTY GRID START") ||
				strings.Contains(up, "CP TOOLCHANGE") ||
				strings.Contains(up, "CP_TOOLCHANGE") {
				return false
			}
			continue
		}
		if isToolchangeString(lines[i].text) {
			return false
		}
		if m, ok := parseMove(lines[i].text); ok {
			if m.hasX || m.hasY {
				hasXY = true
			}
			if m.hasE && m.e > 0 {
				hasPositive = true
			}
		}
	}
	return hasPositive && hasXY
}

// modalXYBefore scans backwards from to-1 down to from, stopping as soon as
// both X and Y have been observed.
func modalXYBefore(lines []line, from, to int) (x, y float64, hasX, hasY bool) {
	if to > len(lines) {
		to = len(lines)
	}
	for i := to - 1; i >= from; i-- {
		m, ok := parseMove(lines[i].text)
		if !ok {
			continue
		}
		if !hasX && m.hasX {
			x = m.x
			hasX = true
		}
		if !hasY && m.hasY {
			y = m.y
			hasY = true
		}
		if hasX && hasY {
			return
		}
	}
	return
}

func collectCorePoints(lines []line, layerBlocks []wipeBlock, excludeIdx int) [][2]float64 {
	var pts [][2]float64
	for bi, b := range layerBlocks {
		if bi == excludeIdx {
			continue
		}
		x, y, hasX, hasY := modalXYBefore(lines, 0, b.start)
		inFilChange := false
		skipNextPrev := false
		for i := b.start + 1; i < b.end; i++ {
			t := strings.TrimSpace(lines[i].text)
			if len(t) > 0 && t[0] == ';' {
				up := strings.ToUpper(t)
				if strings.Contains(up, "FILAMENTCHANGEGCODESTART") {
					inFilChange = true
				} else if strings.Contains(up, "FILAMENTCHANGEGCODEEND") {
					inFilChange = false
					skipNextPrev = true
				} else if strings.Contains(up, "CP_TOOLCHANGE_WIPE") {
					// The first move after CP_TOOLCHANGE_WIPE is a lead-in from
					// outside the tower; don't let its start point bloat the core.
					skipNextPrev = true
				}
				continue
			}
			if inFilChange {
				continue
			}
			m, ok := parseMove(lines[i].text)
			if !ok {
				continue
			}
			prevX, prevY := x, y
			hadPrev := hasX && hasY
			if m.hasX {
				x = m.x
				hasX = true
			}
			if m.hasY {
				y = m.y
				hasY = true
			}
			if !m.hasE || m.e <= 0 || (!m.hasX && !m.hasY) || !hasX || !hasY {
				continue
			}
			if hadPrev && !skipNextPrev {
				pts = append(pts, [2]float64{prevX, prevY})
			}
			skipNextPrev = false
			pts = append(pts, [2]float64{x, y})
		}
	}
	return pts
}

func extractSegments(lines []line, from, to int, x, y float64, hasX, hasY bool) []moveSeg {
	var segs []moveSeg
	for i := from; i < to && i < len(lines); i++ {
		m, ok := parseMove(lines[i].text)
		if !ok {
			continue
		}
		if m.hasX {
			x = m.x
			hasX = true
		}
		if m.hasY {
			y = m.y
			hasY = true
		}
		if (!m.hasX && !m.hasY) || !hasX || !hasY {
			continue
		}
		if m.hasE && m.e > 0 {
			segs = append(segs, moveSeg{x: x, y: y, extrude: true, e: m.e})
		} else {
			segs = append(segs, moveSeg{x: x, y: y, extrude: false})
		}
	}
	return segs
}

func precedingCommentsDims(lines []line, start int) (lh, lw float64, hasLH, hasLW bool) {
	for i := start - 1; i >= 0 && i >= start-40; i-- {
		t := strings.TrimSpace(lines[i].text)
		if t == "" {
			continue
		}
		if t[0] != ';' {
			break
		}
		if !hasLH {
			if v, ok := parseCommentFloat(t, "; LAYER_HEIGHT:"); ok {
				lh, hasLH = v, true
			}
		}
		if !hasLW {
			if v, ok := parseCommentFloat(t, "; LINE_WIDTH:"); ok {
				lw, hasLW = v, true
			}
		}
		if hasLH && hasLW {
			break
		}
	}
	return
}

func detectPreObjectState(lines []line, ly layerInfo, baseZ, zHop float64, cfg config, filIdx int) preObjectState {
	objIdx := -1
	for i := ly.start; i < ly.end; i++ {
		if strings.HasPrefix(strings.TrimSpace(lines[i].text), "; OBJECT_ID:") {
			objIdx = i
			break
		}
	}
	start := ly.start
	if objIdx >= 0 {
		start = objIdx + 1
	}
	end := ly.end
	for i := start; i < ly.end; i++ {
		if strings.HasPrefix(strings.TrimSpace(lines[i].text), "; FEATURE:") {
			end = i
			break
		}
	}

	retLen := cfg.floatVal("retraction_length", filIdx, 0.4)
	if retLen <= 0 {
		retLen = 0.4
	}
	retF := cfg.floatVal("retraction_speed", filIdx, 30) * 60
	if retF <= 0 {
		retF = 1800
	}

	candZ := math.Inf(-1)
	foundZ := false
	modalF := 0.0
	for i := start; i < end; i++ {
		m, ok := parseMove(lines[i].text)
		if !ok {
			continue
		}
		if m.hasZ && m.z > baseZ+1e-9 && m.z > candZ {
			candZ = m.z
			foundZ = true
		}
		if m.hasF && m.f > 0 {
			modalF = m.f
		}
		if m.hasE && m.e > 0 {
			retLen = m.e
			if m.hasF && m.f > 0 {
				retF = m.f
			} else if modalF > 0 {
				retF = modalF
			}
		}
	}

	preZ := math.Max(1.0, baseZ+zHop)
	if foundZ {
		preZ = candZ
	}
	return preObjectState{z: preZ, retractLen: retLen, retractF: retF}
}
