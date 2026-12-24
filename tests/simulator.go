package tests

// simulator.go implements a small, self-contained G-code physical-state
// simulator and invariant checker.
//
// Everything in this package treats the post-processor under test as a black
// box: it only reads/writes G-code files and observes the resulting toolpath.
// A rewrite in any language can therefore be validated with the same checks
// by pointing SOME_SPARSE_LAYERS_BIN at the new executable.

import (
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// Point is an XY coordinate on the build plate.
type Point struct {
	X, Y float64
}

// Segment is a single positive-extrusion XY move.
type Segment struct {
	LineNo           int
	Layer            int
	BlockID          int
	InWipeTower      bool
	InM624           bool
	InFilamentChange bool
	IsGrid           bool
	IsToolchange     bool
	Fan              float64
	Z                float64
	X0, Y0, X1, Y1   float64
	E                float64
	Dist             float64
	EPerMM           float64
	Feature          string
}

// ZMove is any G0/G1/G2/G3 command that carries a Z word.
type ZMove struct {
	LineNo           int
	Layer            int
	BlockID          int
	Cmd              string // G0, G1, G2 or G3
	From, To         float64
	InWipeTower      bool
	InM624           bool
	InFilamentChange bool
	IsGrid           bool
	IsToolchange     bool
	Fan              float64
	HasXY            bool
	HasE             bool
	Raw              string
}

// ObjectIDEvent records the extruder state at a `; OBJECT_ID:` marker.
type ObjectIDEvent struct {
	LineNo      int
	Layer       int
	InWipeTower bool
	InM624      bool
	PureE       float64 // cumulative E delta of pure E-only (retract/deretract) moves
	CumE        float64 // cumulative E delta of all E moves
}

// TowerBlock is one `; WIPE_TOWER_START ... ; WIPE_TOWER_END` region.
type TowerBlock struct {
	ID           int
	Layer        int
	StartLine    int
	EndLine      int
	IsGrid       bool
	IsToolchange bool
	SegmentIdx   []int
}

// GCode is the parsed simulation of a G-code file.
type GCode struct {
	Raw       []byte
	Lines     []string
	CRLF      bool
	Config    map[string]string
	Segments  []Segment
	ZMoves    []ZMove
	Blocks    []TowerBlock
	LayerZ    map[int]float64
	ObjectIDs []ObjectIDEvent
	NumLayers int
}

// ParseGCode parses G-code bytes into modal state and paths.
func ParseGCode(data []byte) *GCode {
	g := &GCode{
		Raw:    data,
		Config: make(map[string]string),
		LayerZ: make(map[int]float64),
	}
	g.CRLF = strings.Contains(string(data), "\r\n")

	rawLines := strings.Split(string(data), "\n")
	if len(rawLines) > 0 && rawLines[len(rawLines)-1] == "" {
		rawLines = rawLines[:len(rawLines)-1]
	}
	g.Lines = make([]string, len(rawLines))
	for i, l := range rawLines {
		g.Lines[i] = strings.TrimSuffix(l, "\r")
	}

	// Modal machine state.
	absPos := true
	absE := true
	var x, y, z, lastAbsE float64
	var pureE, cumE float64
	var partFan float64
	inM624 := false
	inWT := false
	inFilament := false
	inConfig := false
	layer := 0
	feature := ""
	curBlock := -1

	for i, raw := range g.Lines {
		lineNo := i + 1
		trim := strings.TrimSpace(raw)

		// Config block first (its lines are comments).
		if trim == "; CONFIG_BLOCK_START" {
			inConfig = true
			continue
		}
		if trim == "; CONFIG_BLOCK_END" {
			inConfig = false
			continue
		}
		if inConfig && strings.HasPrefix(trim, ";") {
			body := strings.TrimSpace(strings.TrimPrefix(trim, ";"))
			if eq := strings.IndexByte(body, '='); eq > 0 {
				k := strings.TrimSpace(body[:eq])
				v := strings.TrimSpace(body[eq+1:])
				g.Config[k] = v
			}
			continue
		}

		if strings.HasPrefix(trim, ";") {
			switch {
			case trim == "; CHANGE_LAYER":
				layer++
				if layer > g.NumLayers {
					g.NumLayers = layer
				}
			case strings.HasPrefix(trim, "; Z_HEIGHT:"):
				if v, ok := parseTrailingFloat(trim[len("; Z_HEIGHT:"):]); ok {
					g.LayerZ[layer] = v
				}
			case strings.HasPrefix(trim, "; FEATURE:"):
				feature = strings.TrimSpace(strings.TrimPrefix(trim, "; FEATURE:"))
			case trim == "; WIPE_TOWER_START":
				inWT = true
				b := TowerBlock{
					ID:        len(g.Blocks) + 1,
					Layer:     layer,
					StartLine: lineNo,
				}
				g.Blocks = append(g.Blocks, b)
				curBlock = len(g.Blocks) - 1
			case trim == "; WIPE_TOWER_END":
				if curBlock >= 0 {
					g.Blocks[curBlock].EndLine = lineNo
				}
				inWT = false
				curBlock = -1
			case trim == "; FilamentChangeGCodeStart":
				inFilament = true
			case trim == "; FilamentChangeGCodeEnd":
				inFilament = false
			case strings.HasPrefix(trim, "; OBJECT_ID:"):
				g.ObjectIDs = append(g.ObjectIDs, ObjectIDEvent{
					LineNo:      lineNo,
					Layer:       layer,
					InWipeTower: inWT,
					InM624:      inM624,
					PureE:       pureE,
					CumE:        cumE,
				})
			}
			continue
		}

		// Strip inline comments and tokenize.
		code := raw
		if semi := strings.IndexByte(code, ';'); semi >= 0 {
			code = code[:semi]
		}
		code = strings.TrimSpace(code)
		if code == "" {
			continue
		}
		fields := strings.Fields(code)
		if len(fields) == 0 {
			continue
		}
		cmd := strings.ToUpper(fields[0])

		switch {
		case cmd == "M82":
			absE = true
			continue
		case cmd == "M83":
			absE = false
			continue
		case cmd == "M106":
			pPin := 0
			sVal := 255.0
			for _, f := range fields[1:] {
				if len(f) < 2 {
					continue
				}
				switch f[0] {
				case 'P', 'p':
					if v, err := strconv.ParseFloat(f[1:], 64); err == nil {
						pPin = int(v)
					}
				case 'S', 's':
					if v, err := strconv.ParseFloat(f[1:], 64); err == nil {
						sVal = v
					}
				}
			}
			if pPin == 0 {
				partFan = sVal
			}
			continue
		case cmd == "M107":
			partFan = 0
			continue
		case cmd == "M624":
			inM624 = true
			continue
		case cmd == "M625":
			inM624 = false
			continue
		case cmd == "G90":
			absPos = true
			continue
		case cmd == "G91":
			absPos = false
			continue
		case cmd == "G92":
			for _, f := range fields[1:] {
				if len(f) >= 2 && (f[0] == 'E' || f[0] == 'e') {
					if v, err := strconv.ParseFloat(f[1:], 64); err == nil {
						lastAbsE = v
					}
				}
			}
			continue
		}

		if cmd != "G0" && cmd != "G1" && cmd != "G2" && cmd != "G3" {
			continue
		}

		words := make(map[byte]float64)
		for _, f := range fields[1:] {
			if len(f) < 2 {
				continue
			}
			c := f[0]
			if c >= 'a' && c <= 'z' {
				c -= 32
			}
			v, err := strconv.ParseFloat(f[1:], 64)
			if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
				continue
			}
			if _, exists := words[c]; !exists {
				words[c] = v
			}
		}

		oldX, oldY, oldZ := x, y, z
		hasX, hasY, hasZ := false, false, false
		if v, ok := words['X']; ok {
			if absPos {
				x = v
			} else {
				x += v
			}
			hasX = true
		}
		if v, ok := words['Y']; ok {
			if absPos {
				y = v
			} else {
				y += v
			}
			hasY = true
		}
		if v, ok := words['Z']; ok {
			if absPos {
				z = v
			} else {
				z += v
			}
			hasZ = true
		}
		hasXY := hasX || hasY

		var deltaE float64
		eVal, hasEWord := words['E']
		if hasEWord {
			if absE {
				deltaE = eVal - lastAbsE
				lastAbsE = eVal
			} else {
				deltaE = eVal
			}
			cumE += deltaE
		}

		if hasZ {
			zm := ZMove{
				LineNo:           lineNo,
				Layer:            layer,
				BlockID:          blockIDAt(g, curBlock),
				Cmd:              cmd,
				From:             oldZ,
				To:               z,
				InWipeTower:      inWT,
				InM624:           inM624,
				InFilamentChange: inFilament,
				Fan:              partFan,
				HasXY:            hasXY,
				HasE:             hasEWord,
				Raw:              raw,
			}
			g.ZMoves = append(g.ZMoves, zm)
		}

		// Pure E-only moves model retract / deretract state.
		if hasEWord && deltaE != 0 && !hasXY && !hasZ {
			pureE += deltaE
		}

		if hasEWord && deltaE > 1e-9 && hasXY {
			dist := math.Hypot(x-oldX, y-oldY)
			if dist > 1e-6 {
				seg := Segment{
					LineNo:           lineNo,
					Layer:            layer,
					BlockID:          blockIDAt(g, curBlock),
					InWipeTower:      inWT,
					InM624:           inM624,
					InFilamentChange: inFilament,
					Fan:              partFan,
					Z:                z,
					X0:               oldX,
					Y0:               oldY,
					X1:               x,
					Y1:               y,
					E:                deltaE,
					Dist:             dist,
					EPerMM:           deltaE / dist,
					Feature:          feature,
				}
				idx := len(g.Segments)
				g.Segments = append(g.Segments, seg)
				if curBlock >= 0 {
					g.Blocks[curBlock].SegmentIdx = append(g.Blocks[curBlock].SegmentIdx, idx)
				}
			}
		}
	}

	// Fill in block end lines for malformed/unclosed blocks, then classify
	// blocks from their raw comment markers and propagate flags.
	blockGrid := make(map[int]bool, len(g.Blocks))
	blockTC := make(map[int]bool, len(g.Blocks))
	for bi := range g.Blocks {
		b := &g.Blocks[bi]
		if b.EndLine == 0 {
			b.EndLine = len(g.Lines)
		}
		for ln := b.StartLine; ln <= b.EndLine && ln-1 < len(g.Lines); ln++ {
			up := strings.ToUpper(g.Lines[ln-1])
			if strings.Contains(up, "CP EMPTY GRID START") {
				b.IsGrid = true
			}
			if strings.Contains(up, "CP TOOLCHANGE") ||
				strings.Contains(up, "CP_TOOLCHANGE") ||
				strings.Contains(up, "NOZZLE_CHANGE_START") {
				b.IsToolchange = true
			}
		}
		blockGrid[b.ID] = b.IsGrid
		blockTC[b.ID] = b.IsToolchange
	}
	for i := range g.Segments {
		if id := g.Segments[i].BlockID; id != 0 {
			g.Segments[i].IsGrid = blockGrid[id]
			g.Segments[i].IsToolchange = blockTC[id]
		}
	}
	for i := range g.ZMoves {
		if id := g.ZMoves[i].BlockID; id != 0 {
			g.ZMoves[i].IsGrid = blockGrid[id]
			g.ZMoves[i].IsToolchange = blockTC[id]
		}
	}
	return g
}

func blockIDAt(g *GCode, curBlock int) int {
	if curBlock >= 0 && curBlock < len(g.Blocks) {
		return g.Blocks[curBlock].ID
	}
	return 0
}

func parseTrailingFloat(s string) (float64, bool) {
	fields := strings.Fields(strings.TrimSpace(s))
	if len(fields) == 0 {
		return 0, false
	}
	v, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

// ParseGCodeFile reads and parses a G-code file.
func ParseGCodeFile(path string) (*GCode, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseGCode(data), nil
}

// ConfigFloat returns the idx-th comma-separated value of a config key.
// Falling back to the first value mirrors Bambu Studio's single-value keys.
func (g *GCode) ConfigFloat(key string, idx int, def float64) float64 {
	raw, ok := g.Config[key]
	if !ok {
		return def
	}
	parts := strings.Split(raw, ",")
	pick := ""
	if idx >= 0 && idx < len(parts) {
		pick = strings.TrimSpace(parts[idx])
	}
	if pick == "" && len(parts) > 0 {
		pick = strings.TrimSpace(parts[0])
	}
	v, err := strconv.ParseFloat(pick, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return def
	}
	return v
}

// ConfigIsOne reports whether key equals "1".
func (g *GCode) ConfigIsOne(key string) bool {
	v, ok := g.Config[key]
	return ok && strings.TrimSpace(strings.Split(v, ",")[0]) == "1"
}

// TowerPrintZRanges returns [min,max] extrusion Z for every layer that has
// positive-extrusion prime-tower moves.
func (g *GCode) TowerPrintZRanges() map[int][2]float64 {
	out := make(map[int][2]float64)
	for _, s := range g.Segments {
		if !s.InWipeTower || s.E <= 0 || s.Dist <= 1e-6 {
			continue
		}
		r, ok := out[s.Layer]
		if !ok {
			out[s.Layer] = [2]float64{s.Z, s.Z}
			continue
		}
		if s.Z < r[0] {
			r[0] = s.Z
		}
		if s.Z > r[1] {
			r[1] = s.Z
		}
		out[s.Layer] = r
	}
	return out
}

// TowerPrintZ returns the printing Z per tower layer (midpoint of min/max).
func (g *GCode) TowerPrintZ() map[int]float64 {
	ranges := g.TowerPrintZRanges()
	out := make(map[int]float64, len(ranges))
	for l, r := range ranges {
		out[l] = (r[0] + r[1]) / 2
	}
	return out
}

// SortedTowerLayers returns tower layers in ascending layer order.
func (g *GCode) SortedTowerLayers() []int {
	m := g.TowerPrintZRanges()
	layers := make([]int, 0, len(m))
	for l := range m {
		layers = append(layers, l)
	}
	sort.Ints(layers)
	return layers
}

// Layer1PadSegments returns all positive-extrusion prime-tower segments on
// Layer 1 (the synthesized base pad).
func (g *GCode) Layer1PadSegments() []Segment {
	var out []Segment
	for _, s := range g.Segments {
		if s.Layer == 1 && s.InWipeTower && s.E > 0 && s.Dist > 1e-6 {
			out = append(out, s)
		}
	}
	return out
}

// BlocksForLayer returns tower blocks that start on the given layer.
func (g *GCode) BlocksForLayer(layer int) []TowerBlock {
	var out []TowerBlock
	for _, b := range g.Blocks {
		if b.Layer == layer {
			out = append(out, b)
		}
	}
	return out
}

// BlockSegments returns positive-extrusion segments belonging to a block.
func (g *GCode) BlockSegments(b TowerBlock) []Segment {
	out := make([]Segment, 0, len(b.SegmentIdx))
	for _, idx := range b.SegmentIdx {
		s := g.Segments[idx]
		if s.E > 0 && s.Dist > 1e-6 {
			out = append(out, s)
		}
	}
	return out
}

// FirstObjectID returns the first `; OBJECT_ID:` event on a layer.
func (g *GCode) FirstObjectID(layer int) (ObjectIDEvent, bool) {
	for _, ev := range g.ObjectIDs {
		if ev.Layer == layer {
			return ev, true
		}
	}
	return ObjectIDEvent{}, false
}

// ZMovesByLayer groups Z moves by layer.
func (g *GCode) ZMovesByLayer() map[int][]ZMove {
	out := make(map[int][]ZMove)
	for _, m := range g.ZMoves {
		out[m.Layer] = append(out[m.Layer], m)
	}
	return out
}

// ---------------------------------------------------------------------------
// Assertion helpers
// ---------------------------------------------------------------------------

// AssertLayer1BasePad verifies the physical requirements for the synthesized
// Layer 1 prime-tower pad:
//   - a WIPE_TOWER block(s) exists on Layer 1 with positive extrusion,
//   - every pad extrusion is at expectedZ (initial_layer_print_height),
//   - the part cooling fan is off (fanSpeed == 0),
//   - the pad is emitted outside M624 object printing,
//   - extrusion per mm matches expectedEPerMM within relTol.
func AssertLayer1BasePad(t *testing.T, g *GCode, expectedZ, expectedEPerMM, relTol float64) []Segment {
	t.Helper()
	pad := g.Layer1PadSegments()
	if len(pad) == 0 {
		t.Fatalf("Layer 1 has no positive-extrusion prime-tower base pad (no WIPE_TOWER_START extrusion on layer 1)")
	}
	minE, maxE := math.Inf(1), 0.0
	for i, s := range pad {
		if math.Abs(s.Z-expectedZ) > 1e-3 {
			t.Errorf("layer 1 pad segment %d (line %d): Z=%.4f, want %.4f", i, s.LineNo, s.Z, expectedZ)
		}
		if s.Fan != 0 {
			t.Errorf("layer 1 pad segment %d (line %d): part cooling fan S=%.4f, want 0", i, s.LineNo, s.Fan)
		}
		if s.InM624 {
			t.Errorf("layer 1 pad segment %d (line %d): printed inside M624 object region", i, s.LineNo)
		}
		if s.Dist <= 1e-6 || s.E <= 0 {
			t.Errorf("layer 1 pad segment %d (line %d): degenerate extrusion dist=%g E=%g", i, s.LineNo, s.Dist, s.E)
		}
		if expectedEPerMM > 0 {
			relErr := math.Abs(s.EPerMM-expectedEPerMM) / expectedEPerMM
			if relErr > relTol {
				t.Errorf("layer 1 pad segment %d (line %d): E/mm=%.6f, want %.6f ±%.0f%%",
					i, s.LineNo, s.EPerMM, expectedEPerMM, relTol*100)
			}
		}
		if s.EPerMM < minE {
			minE = s.EPerMM
		}
		if s.EPerMM > maxE {
			maxE = s.EPerMM
		}
	}
	t.Logf("layer 1 base pad: %d extrusion segments at Z=%.4f, fan=0, M624=false, E/mm=[%.6f, %.6f]",
		len(pad), expectedZ, minE, maxE)
	return pad
}

// AssertTowerStack checks the monotonic prime-tower stack and tower clearance:
//   - every tower layer extrudes at a single Z,
//   - tower printing Z strictly increases from Layer 1 upward,
//   - Layer 1 is at initialLayerHeight,
//   - every tower printing Z <= model layer Z (the tower never prints above the
//     current model layer).
func AssertTowerStack(t *testing.T, g *GCode, initialLayerHeight float64) map[int]float64 {
	t.Helper()
	ranges := g.TowerPrintZRanges()
	if len(ranges) == 0 {
		t.Fatalf("no prime-tower extrusion layers found")
	}
	layers := make([]int, 0, len(ranges))
	for l := range ranges {
		layers = append(layers, l)
	}
	sort.Ints(layers)

	r1, ok := ranges[1]
	if !ok {
		t.Fatalf("Layer 1 has no prime-tower extrusion (base pad missing)")
	}
	if math.Abs(r1[0]-initialLayerHeight) > 1e-3 || math.Abs(r1[1]-initialLayerHeight) > 1e-3 {
		t.Errorf("layer 1 tower Z=[%.4f,%.4f], want %.4f", r1[0], r1[1], initialLayerHeight)
	}

	zMap := make(map[int]float64, len(layers))
	var prev float64
	first := true
	for _, l := range layers {
		r := ranges[l]
		if r[1]-r[0] > 1e-3 {
			t.Errorf("layer %d prints prime tower at multiple Z values: [%.4f, %.4f]", l, r[0], r[1])
		}
		z := (r[0] + r[1]) / 2
		zMap[l] = z
		if !first && !(z > prev+1e-6) {
			t.Errorf("prime tower stack is not strictly increasing: layer %d Z=%.4f is not above previous Z=%.4f", l, z, prev)
		}
		prev = z
		first = false

		layerZ, hasZ := g.LayerZ[l]
		if !hasZ {
			t.Errorf("layer %d has no ; Z_HEIGHT model Z", l)
		} else if z > layerZ+1e-4 {
			t.Errorf("tower clearance violated on layer %d: tower printing Z=%.4f > model Z=%.4f", l, z, layerZ)
		}
	}
	t.Logf("prime tower stack: %d layers, layer1=%.3f, top=%.3f (layer %d)", len(layers), zMap[1], zMap[layers[len(layers)-1]], layers[len(layers)-1])
	return zMap
}

// AssertBrimSupported verifies that every point of the first original tower
// layer's brim/rib block lies within tol mm of a Layer 1 base-pad extrusion.
func AssertBrimSupported(t *testing.T, g *GCode, firstTowerLayer int, tol float64) float64 {
	t.Helper()
	var query []Segment
	for _, b := range g.BlocksForLayer(firstTowerLayer) {
		if b.IsGrid || b.IsToolchange {
			continue
		}
		segs := g.BlockSegments(b)
		if len(segs) > 0 {
			query = append(query, segs...)
		}
	}
	if len(query) == 0 {
		t.Fatalf("layer %d has no brim/rib prime-tower block", firstTowerLayer)
	}
	support := g.Layer1PadSegments()
	if len(support) == 0 {
		t.Fatalf("Layer 1 has no base pad to support layer %d brim", firstTowerLayer)
	}
	pts := sampleSegments(query, 0.25)
	maxDist := maxDistanceToSegments(pts, support)
	if maxDist > tol {
		t.Errorf("layer %d brim/rib overhang: max distance to Layer 1 pad = %.4f mm (limit %.4f mm)", firstTowerLayer, maxDist, tol)
	}
	t.Logf("brim support: layer %d -> layer 1 max distance = %.4f mm", firstTowerLayer, maxDist)
	return maxDist
}

// AssertCoreCovered verifies that Layer 1 pad extrusion bounds contain the
// first tower layer's core bounding box and that every point of the core block
// is supported within tol mm by Layer 1 extrusions.
func AssertCoreCovered(t *testing.T, g *GCode, firstTowerLayer int, tol float64) float64 {
	t.Helper()
	var core []Segment
	for _, b := range g.BlocksForLayer(firstTowerLayer) {
		if !b.IsGrid {
			continue
		}
		core = append(core, g.BlockSegments(b)...)
	}
	if len(core) == 0 {
		t.Fatalf("layer %d has no CP EMPTY GRID core block", firstTowerLayer)
	}
	support := g.Layer1PadSegments()
	if len(support) == 0 {
		t.Fatalf("Layer 1 has no base pad to cover layer %d core", firstTowerLayer)
	}

	cMinX, cMinY, cMaxX, cMaxY := segmentsBBox(core)
	pMinX, pMinY, pMaxX, pMaxY := segmentsBBox(support)
	const bboxTol = 1.0
	if pMinX > cMinX+bboxTol || pMinY > cMinY+bboxTol || pMaxX < cMaxX-bboxTol || pMaxY < cMaxY-bboxTol {
		t.Errorf("Layer 1 pad bbox [%.3f..%.3f, %.3f..%.3f] does not cover layer %d core bbox [%.3f..%.3f, %.3f..%.3f]",
			pMinX, pMaxX, pMinY, pMaxY, firstTowerLayer, cMinX, cMaxX, cMinY, cMaxY)
	}

	pts := sampleSegments(core, 0.25)
	maxDist := maxDistanceToSegments(pts, support)
	if maxDist > tol {
		t.Errorf("layer %d core support: max distance to Layer 1 pad = %.4f mm (limit %.4f mm)", firstTowerLayer, maxDist, tol)
	}
	t.Logf("core coverage: layer %d bbox [%.3f..%.3f, %.3f..%.3f] covered; max support distance = %.4f mm",
		firstTowerLayer, cMinX, cMaxX, cMinY, cMaxY, maxDist)
	return maxDist
}

// AssertPadWithinFootprint verifies that every sampled Layer 1 base-pad point
// lies inside the convex hull of the first original tower layer's extrusions
// (i.e., it does not spill outside the tower's rotated footprint).
func AssertPadWithinFootprint(t *testing.T, g *GCode, firstTowerLayer int, tol float64) float64 {
	t.Helper()
	var layerSegs []Segment
	for _, b := range g.BlocksForLayer(firstTowerLayer) {
		layerSegs = append(layerSegs, g.BlockSegments(b)...)
	}
	if len(layerSegs) == 0 {
		t.Fatalf("layer %d has no prime-tower extrusions to define footprint", firstTowerLayer)
	}
	var pts []Point
	for _, s := range layerSegs {
		pts = append(pts, Point{s.X0, s.Y0}, Point{s.X1, s.Y1})
	}
	hull := convexHull(pts)
	if len(hull) < 3 {
		t.Fatalf("layer %d tower footprint hull has fewer than 3 points", firstTowerLayer)
	}

	pad := g.Layer1PadSegments()
	if len(pad) == 0 {
		t.Fatalf("Layer 1 has no base pad")
	}
	padPts := sampleSegments(pad, 0.5)
	maxOut := 0.0
	var worst Point
	for _, p := range padPts {
		if d := distanceOutsideConvexHull(p, hull); d > maxOut {
			maxOut = d
			worst = p
		}
	}
	if maxOut > tol {
		t.Errorf("Layer 1 pad spills outside layer %d tower footprint by %.4f mm at (%.3f, %.3f) (limit %.4f mm)", firstTowerLayer, maxOut, worst.X, worst.Y, tol)
	}
	t.Logf("footprint containment: layer %d hull=%d points, pad max outside distance = %.4f mm", firstTowerLayer, len(hull), maxOut)
	return maxOut
}

// AssertNonTowerExtrusionsUnchanged verifies that all model (non-prime-tower)
// positive extrusions are bit-for-bit numerically unchanged.
func AssertNonTowerExtrusionsUnchanged(t *testing.T, in, out *GCode) {
	t.Helper()
	var a, b []Segment
	for _, s := range in.Segments {
		if !s.InWipeTower {
			a = append(a, s)
		}
	}
	for _, s := range out.Segments {
		if !s.InWipeTower {
			b = append(b, s)
		}
	}
	if len(a) != len(b) {
		t.Fatalf("model extrusion count changed: input=%d output=%d", len(a), len(b))
	}
	const eps = 1e-6
	for i := range a {
		x, y := a[i], b[i]
		if x.Layer != y.Layer || x.InM624 != y.InM624 ||
			math.Abs(x.Fan-y.Fan) > eps ||
			math.Abs(x.Z-y.Z) > eps ||
			math.Abs(x.X0-y.X0) > eps || math.Abs(x.Y0-y.Y0) > eps ||
			math.Abs(x.X1-y.X1) > eps || math.Abs(x.Y1-y.Y1) > eps ||
			math.Abs(x.E-y.E) > eps || math.Abs(x.Dist-y.Dist) > eps {
			t.Errorf("model extrusion %d changed: input={L%d M624=%v fan=%.1f Z=%.4f (%.4f,%.4f)->(%.4f,%.4f) E=%.6f} output={L%d M624=%v fan=%.1f Z=%.4f (%.4f,%.4f)->(%.4f,%.4f) E=%.6f}",
				i,
				x.Layer, x.InM624, x.Fan, x.Z, x.X0, x.Y0, x.X1, x.Y1, x.E,
				y.Layer, y.InM624, y.Fan, y.Z, y.X0, y.Y0, y.X1, y.Y1, y.E)
			return
		}
	}
	t.Logf("model extrusions unchanged: %d segments", len(a))
}

// AssertZPreservation verifies the model/tower Z classification:
//   - on non-tower layers, all Z moves are unchanged,
//   - on tower layers, tower-local Z moves (below model layer Z) are shifted
//     by exactly +initialLayerHeight, while model-space Z moves are unchanged,
//   - on Layer 1, all original model Z moves remain present (extra base-pad
//     travel moves are allowed).
func AssertZPreservation(t *testing.T, in, out *GCode, initialLayerHeight float64, towerLayers map[int]bool) {
	t.Helper()
	inBy := in.ZMovesByLayer()
	outBy := out.ZMovesByLayer()
	maxLayer := in.NumLayers
	if out.NumLayers > maxLayer {
		maxLayer = out.NumLayers
	}

	// Layer 1: allow added base-pad Z moves, but every original move must
	// still exist unchanged.
	missing := unmatchedMoves(inBy[1], outBy[1], 2e-3)
	if len(missing) > 0 {
		t.Errorf("layer 1: %d original model Z moves missing/changed, e.g. %+v", len(missing), missing[0])
	}

	for layer := 2; layer <= maxLayer; layer++ {
		ims := inBy[layer]
		oms := outBy[layer]
		layerZ, hasZ := in.LayerZ[layer]
		if towerLayers[layer] && hasZ && len(ims) > 0 {
			thresh := layerZ - 1e-3
			var inTower, inModel, outTower, outModel []ZMove
			for _, m := range ims {
				if m.To < thresh {
					inTower = append(inTower, m)
				} else {
					inModel = append(inModel, m)
				}
			}
			for _, m := range oms {
				if m.To < thresh {
					outTower = append(outTower, m)
				} else {
					outModel = append(outModel, m)
				}
			}
			expectedTower := make([]ZMove, len(inTower))
			for i, m := range inTower {
				exp := m
				exp.To = m.To + initialLayerHeight
				expectedTower[i] = exp
			}
			compareValuesByCmd(t, fmt.Sprintf("layer %d tower-local Z moves", layer), expectedTower, outTower, 2e-3)
			compareValuesByCmd(t, fmt.Sprintf("layer %d model-space Z moves", layer), inModel, outModel, 2e-3)
		} else {
			missing := unmatchedMoves(ims, oms, 2e-3)
			if len(missing) > 0 {
				t.Errorf("layer %d: %d Z moves missing or changed, e.g. %+v", layer, len(missing), missing[0])
				continue
			}
			extra := unmatchedMoves(oms, ims, 2e-3)
			if len(extra) > 0 {
				t.Errorf("layer %d: %d unexpected extra/changed Z moves, e.g. %+v", layer, len(extra), extra[0])
			}
		}
	}
}

func compareValuesByCmd(t *testing.T, label string, want, got []ZMove, tol float64) {
	t.Helper()
	wantMap := make(map[string][]float64)
	gotMap := make(map[string][]float64)
	for _, m := range want {
		wantMap[m.Cmd] = append(wantMap[m.Cmd], m.To)
	}
	for _, m := range got {
		gotMap[m.Cmd] = append(gotMap[m.Cmd], m.To)
	}
	cmds := make(map[string]bool)
	for c := range wantMap {
		cmds[c] = true
	}
	for c := range gotMap {
		cmds[c] = true
	}
	for c := range cmds {
		w := wantMap[c]
		gv := gotMap[c]
		sort.Float64s(w)
		sort.Float64s(gv)
		if len(w) != len(gv) {
			t.Errorf("%s (%s): count=%d, want %d (got %v, want %v)", label, c, len(gv), len(w), gv, w)
			continue
		}
		for i := range w {
			if math.Abs(w[i]-gv[i]) > tol {
				t.Errorf("%s (%s): value[%d]=%.4f, want %.4f", label, c, i, gv[i], w[i])
			}
		}
	}
}

func unmatchedMoves(want, got []ZMove, tol float64) []ZMove {
	used := make([]bool, len(got))
	var missing []ZMove
	for _, w := range want {
		found := false
		for j, g := range got {
			if used[j] || g.Cmd != w.Cmd {
				continue
			}
			if math.Abs(g.From-w.From) <= tol && math.Abs(g.To-w.To) <= tol {
				used[j] = true
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, w)
		}
	}
	return missing
}

// RoundedRectEPerMM returns Bambu Studio's rounded-rectangle extrusion rate:
//
//	((w-h)*h + pi*(h/2)^2) / (pi*(D/2)^2) * flowRatio
func RoundedRectEPerMM(w, h, diameter, flowRatio float64) float64 {
	if w < h {
		w = h
	}
	area := (w-h)*h + math.Pi*math.Pow(h/2, 2)
	filArea := math.Pi * math.Pow(diameter/2, 2)
	if filArea <= 0 {
		return 0
	}
	return area / filArea * flowRatio
}

// ---------------------------------------------------------------------------
// Geometry helpers
// ---------------------------------------------------------------------------

func sampleSegments(segs []Segment, step float64) []Point {
	var pts []Point
	for _, s := range segs {
		pts = append(pts, Point{s.X0, s.Y0})
		dx := s.X1 - s.X0
		dy := s.Y1 - s.Y0
		length := math.Hypot(dx, dy)
		if length > step*1.5 {
			n := int(math.Ceil(length / step))
			for i := 1; i < n; i++ {
				t := float64(i) / float64(n)
				pts = append(pts, Point{s.X0 + dx*t, s.Y0 + dy*t})
			}
		}
		pts = append(pts, Point{s.X1, s.Y1})
	}
	return pts
}

func maxDistanceToSegments(pts []Point, segs []Segment) float64 {
	maxD := 0.0
	for _, p := range pts {
		minD := math.Inf(1)
		for _, s := range segs {
			d := pointSegmentDistance(p.X, p.Y, s.X0, s.Y0, s.X1, s.Y1)
			if d < minD {
				minD = d
				if minD == 0 {
					break
				}
			}
		}
		if minD > maxD {
			maxD = minD
		}
	}
	return maxD
}

func pointSegmentDistance(px, py, x0, y0, x1, y1 float64) float64 {
	dx := x1 - x0
	dy := y1 - y0
	l2 := dx*dx + dy*dy
	if l2 == 0 {
		return math.Hypot(px-x0, py-y0)
	}
	t := ((px-x0)*dx + (py-y0)*dy) / l2
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	return math.Hypot(px-(x0+t*dx), py-(y0+t*dy))
}

func segmentsBBox(segs []Segment) (minX, minY, maxX, maxY float64) {
	minX, minY = math.Inf(1), math.Inf(1)
	maxX, maxY = math.Inf(-1), math.Inf(-1)
	for _, s := range segs {
		for _, p := range [][2]float64{{s.X0, s.Y0}, {s.X1, s.Y1}} {
			if p[0] < minX {
				minX = p[0]
			}
			if p[0] > maxX {
				maxX = p[0]
			}
			if p[1] < minY {
				minY = p[1]
			}
			if p[1] > maxY {
				maxY = p[1]
			}
		}
	}
	return
}

func convexHull(points []Point) []Point {
	if len(points) <= 1 {
		return points
	}
	pts := append([]Point(nil), points...)
	sort.Slice(pts, func(i, j int) bool {
		if pts[i].X != pts[j].X {
			return pts[i].X < pts[j].X
		}
		return pts[i].Y < pts[j].Y
	})
	// Deduplicate near-identical points (into a fresh slice: uniq must not
	// alias pts while we are still ranging over it).
	uniq := make([]Point, 0, len(pts))
	for _, p := range pts {
		if len(uniq) == 0 || math.Hypot(p.X-uniq[len(uniq)-1].X, p.Y-uniq[len(uniq)-1].Y) > 1e-6 {
			uniq = append(uniq, p)
		}
	}
	pts = uniq
	if len(pts) <= 2 {
		return pts
	}
	cross := func(o, a, b Point) float64 {
		return (a.X-o.X)*(b.Y-o.Y) - (a.Y-o.Y)*(b.X-o.X)
	}
	lower := make([]Point, 0, len(pts))
	for _, p := range pts {
		for len(lower) >= 2 && cross(lower[len(lower)-2], lower[len(lower)-1], p) <= 1e-9 {
			lower = lower[:len(lower)-1]
		}
		lower = append(lower, p)
	}
	upper := make([]Point, 0, len(pts))
	for i := len(pts) - 1; i >= 0; i-- {
		p := pts[i]
		for len(upper) >= 2 && cross(upper[len(upper)-2], upper[len(upper)-1], p) <= 1e-9 {
			upper = upper[:len(upper)-1]
		}
		upper = append(upper, p)
	}
	hull := lower[:len(lower)-1]
	hull = append(hull, upper[:len(upper)-1]...)
	return hull
}

// distanceOutsideConvexHull returns 0 if p is inside/on the CCW convex hull,
// otherwise the distance to the nearest hull edge.
func distanceOutsideConvexHull(p Point, hull []Point) float64 {
	inside := true
	minDist := math.Inf(1)
	n := len(hull)
	for i := 0; i < n; i++ {
		a := hull[i]
		b := hull[(i+1)%n]
		cross := (b.X-a.X)*(p.Y-a.Y) - (b.Y-a.Y)*(p.X-a.X)
		if cross < -1e-7 {
			inside = false
		}
		d := pointSegmentDistance(p.X, p.Y, a.X, a.Y, b.X, b.Y)
		if d < minDist {
			minDist = d
		}
	}
	if inside {
		return 0
	}
	return minDist
}
