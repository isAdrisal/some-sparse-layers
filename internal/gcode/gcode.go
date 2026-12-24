// Package gcode implements the Bambu Studio prime-tower base layer fix.
package gcode

import (
	"bytes"
	"strings"
)

type line struct {
	text string // line contents without terminator
	eol  string // "", "\n" or "\r\n"
}

type config struct {
	vals map[string]string
}

type layerInfo struct {
	index     int // 1-based layer number (first ; CHANGE_LAYER is layer 1)
	start     int // index of ; CHANGE_LAYER line
	end       int // exclusive
	modelZ    float64
	hasModelZ bool
}

type wipeBlock struct {
	start int // index of ; WIPE_TOWER_START
	end   int // index of ; WIPE_TOWER_END
	layer int // 1-based layer index
}

type moveSeg struct {
	x, y    float64
	extrude bool
	e       float64
}

type towerParams struct {
	baseZ         float64
	baseLineWidth float64
	flowRatio     float64
	speedF        float64
	initialAccel  float64
	travelAccel   float64
	travelF       float64
	diameter      float64
	zHop          float64
	rotationDeg   float64
}

type analyzedDoc struct {
	lines      []line
	defaultEOL string
	cfg        config
	filIdx     int
	layers     []layerInfo
	blocks     []wipeBlock
}

// Process applies the prime-tower base layer fix to data. When changed is
// false, data should be preserved byte-for-byte by the caller.
func Process(data []byte) (out []byte, changed bool, err error) {
	doc, ok := analyzeDocument(data)
	if !ok {
		return data, false, nil
	}

	params := resolveTowerParams(doc.cfg, doc.filIdx)
	preObj := detectPreObjectState(doc.lines, doc.layers[0], params.baseZ, params.zHop, doc.cfg, doc.filIdx)

	firstLayerBlocks := blocksOnLayer(doc.blocks, doc.blocks[0].layer)
	fp, ok := inferFootprint(doc.lines, firstLayerBlocks, doc.cfg, params, doc.filIdx)
	if !ok {
		return data, false, nil
	}

	shiftTowerZ(doc.lines, doc.layers, doc.blocks, params.baseZ, params.zHop)

	synth := synthesizeBaseLayer(params, fp, preObj, doc.defaultEOL)
	insertAt := findLayer1InsertPoint(doc.lines, doc.layers[0])

	newLines := make([]line, 0, len(doc.lines)+len(synth))
	newLines = append(newLines, doc.lines[:insertAt]...)
	newLines = append(newLines, synth...)
	newLines = append(newLines, doc.lines[insertAt:]...)

	return joinLines(newLines), true, nil
}

// ---------------------------------------------------------------------------
// Stage 1: Analyze & fast preflight
// ---------------------------------------------------------------------------

var (
	markerChangeLayer = []byte("; CHANGE_LAYER")
	markerWipeStart   = []byte("; WIPE_TOWER_START")
	markerCfgStart    = []byte("; CONFIG_BLOCK_START")
	markerCfgEnd      = []byte("; CONFIG_BLOCK_END")
)

func analyzeDocument(data []byte) (analyzedDoc, bool) {
	// Fast byte-level preflight so no-op files return immediately without
	// allocating a full []line slice.
	layer1Start, layer1End, filIdx, relE, ok := preflightHeaderAndLayer1(data)
	if !ok || !relE {
		return analyzedDoc{}, false
	}

	cfg := parseConfigBytes(data)
	if !cfg.isOne("enable_prime_tower", filIdx) {
		return analyzedDoc{}, false
	}
	if !cfg.isOne("wipe_tower_no_sparse_layers", filIdx) {
		return analyzedDoc{}, false
	}
	if raw, has := cfg.raw("use_relative_e_distances", filIdx); has && strings.TrimSpace(raw) == "0" {
		return analyzedDoc{}, false
	}

	// Layer 1 must not already have a prime-tower visit (makes transform idempotent).
	if containsExactLine(data[layer1Start:layer1End], markerWipeStart) {
		return analyzedDoc{}, false
	}
	// File must contain at least one prime-tower block after Layer 1.
	if !containsExactLine(data[layer1End:], markerWipeStart) {
		return analyzedDoc{}, false
	}

	lines, defaultEOL := splitLines(data)
	layers, blocks := indexLayersAndBlocks(lines)
	if len(layers) == 0 || len(blocks) == 0 {
		return analyzedDoc{}, false
	}
	// Safety check: bail out if any block on the first tower layer switches to M82.
	firstLayer := blocks[0].layer
	for _, b := range blocks {
		if b.layer != firstLayer {
			break
		}
		if blockHasAbsoluteE(lines, b) {
			return analyzedDoc{}, false
		}
	}

	return analyzedDoc{
		lines:      lines,
		defaultEOL: defaultEOL,
		cfg:        cfg,
		filIdx:     filIdx,
		layers:     layers,
		blocks:     blocks,
	}, true
}

// preflightHeaderAndLayer1 scans data up to the second "; CHANGE_LAYER" line
// without allocating. It returns the byte range of Layer 1, the active
// extruder index before Layer 1, and whether relative extrusion (M83) is active.
func preflightHeaderAndLayer1(data []byte) (layer1Start, layer1End, filIdx int, relE, ok bool) {
	relE = true
	layer1Start = -1
	layer1End = len(data)

	pos := 0
	for pos < len(data) {
		nl := bytes.IndexByte(data[pos:], '\n')
		var lineBytes []byte
		var nextPos int
		if nl < 0 {
			lineBytes = data[pos:]
			nextPos = len(data)
		} else {
			lineBytes = data[pos : pos+nl]
			nextPos = pos + nl + 1
		}
		trimmed := bytes.TrimSpace(lineBytes)
		if bytes.Equal(trimmed, markerChangeLayer) {
			if layer1Start < 0 {
				layer1Start = pos
			} else {
				layer1End = pos
				return layer1Start, layer1End, filIdx, relE, true
			}
		} else if layer1Start < 0 && len(trimmed) > 0 && trimmed[0] != ';' {
			if n, isT := parseToolchangeBytes(trimmed); isT {
				filIdx = n
			} else if isExtruderModeBytes(trimmed, '2') {
				relE = false
			} else if isExtruderModeBytes(trimmed, '3') {
				relE = true
			}
		}
		pos = nextPos
	}
	return layer1Start, layer1End, filIdx, relE, layer1Start >= 0
}

func containsExactLine(data, marker []byte) bool {
	offset := 0
	for {
		idx := bytes.Index(data[offset:], marker)
		if idx < 0 {
			return false
		}
		abs := offset + idx
		lineStart := bytes.LastIndexByte(data[:abs], '\n') + 1
		lineEnd := bytes.IndexByte(data[abs:], '\n')
		if lineEnd < 0 {
			lineEnd = len(data)
		} else {
			lineEnd += abs
		}
		if bytes.Equal(bytes.TrimSpace(data[lineStart:lineEnd]), marker) {
			return true
		}
		offset = lineEnd
		if offset >= len(data) {
			return false
		}
	}
}

func indexLayersAndBlocks(lines []line) ([]layerInfo, []wipeBlock) {
	var layers []layerInfo
	var blocks []wipeBlock
	curLayerIdx := -1
	inBlock := false
	blockStart := -1

	for i, l := range lines {
		t := strings.TrimSpace(l.text)
		if len(t) == 0 || t[0] != ';' {
			continue
		}
		switch {
		case t == "; CHANGE_LAYER":
			if curLayerIdx >= 0 {
				layers[curLayerIdx].end = i
			}
			inBlock = false
			layers = append(layers, layerInfo{
				index: len(layers) + 1,
				start: i,
				end:   len(lines),
			})
			curLayerIdx = len(layers) - 1
		case curLayerIdx >= 0 && !layers[curLayerIdx].hasModelZ && strings.HasPrefix(t, "; Z_HEIGHT:"):
			if v, ok := parseCommentFloat(t, "; Z_HEIGHT:"); ok {
				layers[curLayerIdx].modelZ = v
				layers[curLayerIdx].hasModelZ = true
			}
		case curLayerIdx >= 0 && t == "; WIPE_TOWER_START":
			if !inBlock {
				inBlock = true
				blockStart = i
			}
		case curLayerIdx >= 0 && t == "; WIPE_TOWER_END":
			if inBlock {
				blocks = append(blocks, wipeBlock{
					start: blockStart,
					end:   i,
					layer: layers[curLayerIdx].index,
				})
				inBlock = false
			}
		}
	}
	return layers, blocks
}

func blockHasAbsoluteE(lines []line, b wipeBlock) bool {
	for i := b.start + 1; i < b.end; i++ {
		if isExtruderModeString(lines[i].text, '2') {
			return true
		}
	}
	return false
}

func blocksOnLayer(blocks []wipeBlock, layer int) []wipeBlock {
	var out []wipeBlock
	for _, b := range blocks {
		if b.layer == layer {
			out = append(out, b)
		}
	}
	return out
}

func resolveTowerParams(cfg config, filIdx int) towerParams {
	baseZ := cfg.floatVal("initial_layer_print_height", filIdx, 0)
	if baseZ <= 0 {
		baseZ = cfg.floatVal("layer_height", filIdx, 0.2)
		if baseZ <= 0 {
			baseZ = 0.2
		}
	}
	baseLineWidth := cfg.floatVal("initial_layer_line_width", filIdx, 0)
	if baseLineWidth <= 0 {
		baseLineWidth = cfg.floatVal("line_width", filIdx, 0.5)
		if baseLineWidth <= 0 {
			baseLineWidth = 0.5
		}
	}
	flowRatio := cfg.floatVal("initial_layer_flow_ratio", filIdx, 1.0)
	if flowRatio <= 0 {
		flowRatio = 1.0
	}
	speedF := cfg.floatVal("initial_layer_speed", filIdx, 50) * 60
	if speedF <= 0 {
		speedF = 3000
	}
	initialAccel := cfg.floatVal("initial_layer_acceleration", filIdx, 500)
	if initialAccel <= 0 {
		initialAccel = 500
	}
	travelAccel := cfg.floatVal("initial_layer_travel_acceleration", filIdx, 6000)
	if travelAccel <= 0 {
		travelAccel = 6000
	}
	travelF := cfg.floatVal("travel_speed", filIdx, 1000) * 60
	if travelF <= 0 {
		travelF = 60000
	}
	diameter := cfg.floatVal("filament_diameter", filIdx, 1.75)
	if diameter <= 0 {
		diameter = 1.75
	}
	zHop := cfg.floatVal("z_hop", filIdx, 0.4)
	if zHop < 0 {
		zHop = 0.4
	}
	return towerParams{
		baseZ:         baseZ,
		baseLineWidth: baseLineWidth,
		flowRatio:     flowRatio,
		speedF:        speedF,
		initialAccel:  initialAccel,
		travelAccel:   travelAccel,
		travelF:       travelF,
		diameter:      diameter,
		zHop:          zHop,
		rotationDeg:   cfg.floatVal("wipe_tower_rotation_angle", filIdx, 0.0),
	}
}
