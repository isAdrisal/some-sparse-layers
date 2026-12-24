package gcode

import (
	"math"
	"strconv"
	"strings"
)

func findLayer1InsertPoint(lines []line, layer1 layerInfo) int {
	for i := layer1.start; i < layer1.end; i++ {
		if strings.HasPrefix(strings.TrimSpace(lines[i].text), "; OBJECT_ID:") {
			return i
		}
	}
	for i := layer1.start; i < layer1.end; i++ {
		if strings.HasPrefix(strings.TrimSpace(lines[i].text), "; FEATURE:") {
			return i
		}
	}
	return layer1.end
}

func synthesizeBaseLayer(params towerParams, fp towerFootprint, preObj preObjectState, defaultEOL string) []line {
	ePerMM := extrusionPerMM(params.baseLineWidth, params.baseZ, params.flowRatio, params.diameter)

	p0x, p0y := fp.toWorld(fp.minU, fp.minV)
	p1x, p1y := fp.toWorld(fp.maxU, fp.minV)
	p2x, p2y := fp.toWorld(fp.maxU, fp.maxV)
	p3x, p3y := fp.toWorld(fp.minU, fp.maxV)

	synth := make([]line, 0, 64+len(fp.brimSegs))
	add := func(text string) {
		synth = append(synth, line{text: text, eol: defaultEOL})
	}
	accelMode := 2 // wrapper sets travel acceleration
	setMode := func(mode int) {
		if accelMode == mode {
			return
		}
		if mode == 1 {
			add("M204 S" + fmtNum(params.initialAccel, 4))
		} else {
			add("M204 S" + fmtNum(params.travelAccel, 4))
		}
		accelMode = mode
	}
	emitExtrude := func(x, y, e float64) {
		setMode(1)
		add("G1 X" + fmtNum(x, 4) + " Y" + fmtNum(y, 4) +
			" E" + fmtNum(e, 4) + " F" + fmtNum(params.speedF, 4))
	}
	emitTravel := func(x, y float64) {
		setMode(2)
		add("G1 X" + fmtNum(x, 4) + " Y" + fmtNum(y, 4) +
			" F" + fmtNum(params.travelF, 4))
	}

	add("; PRIME_TOWER_BASE_SYNTH_START")
	add("M106 S0")
	add("G1 X" + fmtNum(p0x, 4) + " Y" + fmtNum(p0y, 4) + " F" + fmtNum(params.travelF, 4))
	add("M204 S" + fmtNum(params.travelAccel, 4))
	add("G1 Z" + fmtNum(preObj.z, 4))
	add("G1 Z" + fmtNum(params.baseZ, 4))
	add("G1 E" + fmtNum(preObj.retractLen, 4) + " F" + fmtNum(preObj.retractF, 4))
	add("; LAYER_HEIGHT: " + strconv.FormatFloat(params.baseZ, 'f', 6, 64))
	add("; FEATURE: Prime tower")
	add("; LINE_WIDTH: " + strconv.FormatFloat(params.baseLineWidth, 'f', 6, 64))
	add("; WIPE_TOWER_START")

	// Outer perimeter rectangle.
	emitExtrude(p1x, p1y, math.Hypot(p1x-p0x, p1y-p0y)*ePerMM)
	emitExtrude(p2x, p2y, math.Hypot(p2x-p1x, p2y-p1y)*ePerMM)
	emitExtrude(p3x, p3y, math.Hypot(p3x-p2x, p3y-p2y)*ePerMM)
	emitExtrude(p0x, p0y, math.Hypot(p0x-p3x, p0y-p3y)*ePerMM)

	// Solid 100% zig-zag infill, inset by one line width in U and V.
	w := params.baseLineWidth
	uLo := fp.minU + w
	uHi := fp.maxU - w
	if uHi < uLo {
		mid := (fp.minU + fp.maxU) / 2
		uLo, uHi = mid, mid
	}
	vLo := fp.minV + w
	vHi := fp.maxV - w
	var vLines []float64
	if vHi < vLo-1e-9 || w <= 0 {
		vLines = []float64{(fp.minV + fp.maxV) / 2}
	} else {
		n := int(math.Floor((vHi-vLo)/w + 1e-9))
		vLines = make([]float64, 0, n+1)
		for i := 0; i <= n; i++ {
			vLines = append(vLines, vLo+float64(i)*w)
		}
	}

	startWorldX, startWorldY := fp.toWorld(uLo, vLines[0])
	emitTravel(startWorldX, startWorldY)
	add(";--------------------")
	add("; CP EMPTY GRID START")
	for i, v := range vLines {
		fromU, toU := uLo, uHi
		if i%2 == 1 {
			fromU, toU = uHi, uLo
		}
		wx, wy := fp.toWorld(toU, v)
		emitExtrude(wx, wy, math.Abs(toU-fromU)*ePerMM)
		if i+1 < len(vLines) {
			nv := vLines[i+1]
			cx2, cy2 := fp.toWorld(toU, nv)
			emitExtrude(cx2, cy2, math.Abs(nv-v)*ePerMM)
		}
	}
	add("; CP EMPTY GRID END")
	add(";------------------")

	// Replay extracted brim/rib segments rescaled for the base layer.
	for _, seg := range fp.brimSegs {
		if seg.extrude {
			emitExtrude(seg.x, seg.y, seg.e*fp.brimScale)
		} else {
			emitTravel(seg.x, seg.y)
		}
	}

	add("; WIPE_TOWER_END")
	add("G1 E" + fmtNum(-preObj.retractLen, 4) + " F" + fmtNum(preObj.retractF, 4))
	add("M204 S" + fmtNum(params.travelAccel, 4))
	add("G1 Z" + fmtNum(preObj.z, 4) + " F" + fmtNum(params.travelF, 4))
	add("; PRIME_TOWER_BASE_SYNTH_END")

	return synth
}

func crossSection(w, h float64) float64 {
	if w < h {
		return w * h
	}
	r := h / 2
	return (w-h)*h + math.Pi*r*r
}

func extrusionPerMM(w, h, flow, diameter float64) float64 {
	if diameter <= 0 {
		diameter = 1.75
	}
	r := diameter / 2
	filArea := math.Pi * r * r
	if filArea <= 0 {
		return 0
	}
	return crossSection(w, h) / filArea * flow
}
