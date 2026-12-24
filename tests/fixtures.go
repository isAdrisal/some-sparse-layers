package tests

// fixtures.go generates realistic, minimal Bambu Studio G-code files for the
// synthetic contract tests. The layout intentionally mirrors the structure of
// the real reference fixtures:
//
//   - CONFIG_BLOCK_START / CONFIG_BLOCK_END key/value block
//   - ; CHANGE_LAYER / ; Z_HEIGHT: / ; LAYER_HEIGHT: markers
//   - ; OBJECT_ID: / M624 object start / M625 object stop
//   - ; WIPE_TOWER_START ... ; WIPE_TOWER_END blocks
//   - ; CP EMPTY GRID for the tower core and ; CP TOOLCHANGE START/END for
//     toolchange purge blocks
//   - G3 spiral lifts (tower-local and model-space)
//   - ; FilamentChangeGCodeStart ... End with G2 second spiral lift and
//     G1 modelZ+3.0 clearance move
//
// Tower geometry is a square (symmetric under rotation sign), so tests on
// rotation angle 45 and 90 degrees are unambiguous.

import (
	"fmt"
	"math"
	"strings"
)

// FixtureParams controls the synthetic Bambu Studio G-code fixture.
type FixtureParams struct {
	EnablePrimeTower         bool
	NoSparseLayers           bool
	InitialLayerHeight       float64
	LayerHeight              float64
	LineWidth                float64
	FlowRatio                float64
	FilamentDiameter         float64
	ZHop                     float64
	RotationAngle            float64
	InitialExtruder          int
	RetractLen               float64
	PreObjectZ               float64
	HasBrim                  bool
	HasLayer1Tower           bool
	FirstTowerLayer          int
	NumTowerLayers           int
	IncludeSecondSpiralLift  bool
	IncludeModelZHopInsideWT bool
	CRLF                     bool
}

// DefaultFixtureParams returns realistic Bambu Studio-like defaults.
func DefaultFixtureParams() FixtureParams {
	return FixtureParams{
		EnablePrimeTower:         true,
		NoSparseLayers:           true,
		InitialLayerHeight:       0.2,
		LayerHeight:              0.12,
		LineWidth:                0.42,
		FlowRatio:                0.98,
		FilamentDiameter:         1.75,
		ZHop:                     0.4,
		RotationAngle:            0,
		InitialExtruder:          0,
		RetractLen:               0.4,
		PreObjectZ:               0.6,
		HasBrim:                  true,
		HasLayer1Tower:           false,
		FirstTowerLayer:          5,
		NumTowerLayers:           5,
		IncludeSecondSpiralLift:  true,
		IncludeModelZHopInsideWT: false,
		CRLF:                     false,
	}
}

// GenerateFixture builds a complete synthetic G-code file.
func GenerateFixture(p FixtureParams) []byte {
	if p.FilamentDiameter <= 0 {
		p.FilamentDiameter = 1.75
	}
	if p.LineWidth <= 0 {
		p.LineWidth = 0.42
	}
	if p.InitialLayerHeight <= 0 {
		p.InitialLayerHeight = 0.2
	}
	if p.LayerHeight <= 0 {
		p.LayerHeight = 0.12
	}
	initExt := p.InitialExtruder
	if initExt != 1 {
		initExt = 0
	}
	otherExt := 1 - initExt

	var lines []string
	add := func(format string, args ...interface{}) {
		if len(args) == 0 {
			lines = append(lines, format)
		} else {
			lines = append(lines, fmt.Sprintf(format, args...))
		}
	}

	lastLayer := p.FirstTowerLayer + p.NumTowerLayers - 1
	if p.NumTowerLayers <= 0 {
		lastLayer = p.FirstTowerLayer - 1
		if lastLayer < 1 {
			lastLayer = 1
		}
	}
	if lastLayer < 1 {
		lastLayer = 1
	}

	// Per-extruder config arrays have the active initial extruder value in the
	// slot selected by the last T<n> command before layer 1, and a decoy value
	// in the other slot. This verifies that the initial extruder is inferred
	// rather than assumed to be 0.
	multi := func(active, other float64) string {
		if initExt == 0 {
			return fmt.Sprintf("%s,%s", fnum(active), fnum(other))
		}
		return fmt.Sprintf("%s,%s", fnum(other), fnum(active))
	}

	flowOther := 0.50
	if math.Abs(p.FlowRatio-flowOther) < 0.01 {
		flowOther = 0.91
	}
	diamOther := 2.85
	if math.Abs(p.FilamentDiameter-diamOther) < 0.01 {
		diamOther = 2.0
	}
	zhopOther := 0.2
	if math.Abs(p.ZHop-zhopOther) < 0.01 {
		zhopOther = 0.15
	}
	retractOther := 9.9
	if math.Abs(p.RetractLen-retractOther) < 0.01 {
		retractOther = 8.8
	}

	enableInt := 0
	if p.EnablePrimeTower {
		enableInt = 1
	}
	noSparseInt := 0
	if p.NoSparseLayers {
		noSparseInt = 1
	}
	brimWidth := -1
	ribWall := 1
	ribWidth := 8
	if !p.HasBrim {
		brimWidth = 0
		ribWall = 0
		ribWidth = 0
	}

	add("; HEADER_BLOCK_START")
	add("; BambuStudio synthetic fixture")
	add("; total layer number: %d", lastLayer)
	add("; filament_diameter: %s", fnum(p.FilamentDiameter))
	add("; HEADER_BLOCK_END")
	add("")
	add("; CONFIG_BLOCK_START")
	add("; enable_prime_tower = %d", enableInt)
	add("; wipe_tower_no_sparse_layers = %d", noSparseInt)
	add("; wipe_tower_rotation_angle = %s", fnum(p.RotationAngle))
	add("; wipe_tower_x = 130")
	add("; wipe_tower_y = 190")
	add("; prime_tower_brim_width = %d", brimWidth)
	add("; prime_tower_rib_wall = %d", ribWall)
	add("; prime_tower_rib_width = %d", ribWidth)
	add("; prime_tower_line_width = 0")
	add("; prime_tower_max_speed = 60")
	add("; initial_layer_print_height = %s", fnum(p.InitialLayerHeight))
	add("; layer_height = %s", fnum(p.LayerHeight))
	add("; line_width = %s", fnum(p.LineWidth))
	add("; initial_layer_line_width = %s", fnum(p.LineWidth))
	add("; outer_wall_line_width = %s", fnum(p.LineWidth))
	add("; initial_layer_flow_ratio = %s", fnum(p.FlowRatio))
	add("; filament_flow_ratio = %s", multi(p.FlowRatio, flowOther))
	add("; filament_diameter = %s", multi(p.FilamentDiameter, diamOther))
	add("; filament_retraction_length = %s", multi(p.RetractLen, retractOther))
	add("; retraction_length = %s", multi(p.RetractLen, retractOther))
	add("; retraction_speed = 30,30")
	add("; deretraction_speed = 30,30")
	add("; z_hop = %s", multi(p.ZHop, zhopOther))
	add("; z_hop_types = Auto Lift,Auto Lift")
	add("; use_relative_e_distances = 1")
	add("; extruder_nozzle_diameter = 0.4,0.4")
	add("; nozzle_diameter = 0.4,0.4")
	add("; initial_layer_speed = 50")
	add("; initial_layer_acceleration = 500")
	add("; initial_layer_travel_acceleration = 6000")
	add("; travel_speed = 1000")
	add("; filament_type = PLA;PLA")
	add("; CONFIG_BLOCK_END")
	add("")

	add("; EXECUTABLE_BLOCK_START")
	add("M73 P0 R85")
	add("M201 X20000 Y20000 Z500 E30000")
	add("M203 X1000 Y1000 Z20 E30")
	add("G90")
	add("G21")
	add("M83 ; use relative distances for extrusion")
	add("M204 S10000")
	add("M104 T%d S220", initExt)
	add("M620 S%dA H-1 B ; switch material if AMS exist", initExt)
	add("T%d H-1", initExt)
	add("M400")
	add("M106 S0")
	add("G1 Z%s F60000", fnum(p.InitialLayerHeight+p.ZHop))

	tg := towerGeometry{
		cx:          130,
		cy:          190,
		coreHalf:    12,
		lineWidth:   p.LineWidth,
		layerHeight: p.LayerHeight,
		flowRatio:   p.FlowRatio,
		diameter:    p.FilamentDiameter,
		rotation:    p.RotationAngle,
	}

	tcIndex := 0
	for layer := 1; layer <= lastLayer; layer++ {
		modelZ := p.InitialLayerHeight + float64(layer-1)*p.LayerHeight
		if layer == 1 {
			modelZ = p.InitialLayerHeight
		}

		add("; CHANGE_LAYER")
		add("; Z_HEIGHT: %s", fnum(modelZ))
		if layer == 1 {
			add("; LAYER_HEIGHT: %s", fnum(p.InitialLayerHeight))
		} else {
			add("; LAYER_HEIGHT: %s", fnum(p.LayerHeight))
		}
		if layer == 1 {
			add("G1 E-%s F1800", fnum(p.RetractLen))
		} else {
			add("G1 E-%s F1800", fnum(p.RetractLen))
		}
		add(";======== layer change gcode ==========")
		if layer == 1 {
			add("M106 P2 S102")
			add("M106 P10 S102")
		}
		add("M73 L%d", layer)
		add("M991 S0 P%d ;notify layer change", layer-1)
		if layer == 1 {
			add("M106 S0")
		} else {
			add("M106 S255")
		}

		if layer == 1 && p.HasLayer1Tower {
			// Already-fixed input: a prime-tower visit already exists on
			// Layer 1, so the post-processor must be a byte-for-byte no-op.
			emitSmallLayer1Tower(add, tg, p.InitialLayerHeight, p.LineWidth)
		}

		add("; OBJECT_ID: 208")
		add("; start printing object, unique label id: 208")
		add("M624 AQAAAAAAAAA=")
		add("G1 X60 Y60 F60000")
		if layer == 1 {
			add("G1 Z%s", fnum(p.PreObjectZ))
			add("G1 Z%s", fnum(p.InitialLayerHeight))
			add("G1 E%s F1800", fnum(p.RetractLen))
			add("; FEATURE: Outer wall")
			add("; LINE_WIDTH: %s", fnum(p.LineWidth))
			add("; LAYER_HEIGHT: %s", fnum(p.InitialLayerHeight))
			e := RoundedRectEPerMM(p.LineWidth, p.InitialLayerHeight, p.FilamentDiameter, p.FlowRatio)
			add("G1 F3000")
			add("G1 X70 Y60 E%s", fnum(10*e))
			add("G1 X70 Y70 E%s", fnum(10*e))
			add("G1 X60 Y70 E%s", fnum(10*e))
			add("M625")
		} else {
			add("G3 Z%s I1 J1 P1 F60000", fnum(modelZ+p.ZHop))
			add("G1 X70 Y60 Z%s", fnum(modelZ+p.ZHop))
			add("G1 Z%s", fnum(modelZ))
			add("G1 E%s F1800", fnum(p.RetractLen))
			add("; FEATURE: Outer wall")
			add("; LINE_WIDTH: %s", fnum(p.LineWidth))
			add("; LAYER_HEIGHT: %s", fnum(p.LayerHeight))
			e := RoundedRectEPerMM(p.LineWidth, p.LayerHeight, p.FilamentDiameter, p.FlowRatio)
			add("G1 F3000")
			add("G1 X75 Y60 E%s", fnum(5*e))
			add("G1 X75 Y65 E%s", fnum(5*e))
			add("M625")
		}

		if p.NumTowerLayers > 0 && layer >= p.FirstTowerLayer && layer < p.FirstTowerLayer+p.NumTowerLayers {
			j := layer - p.FirstTowerLayer
			// Bambu's buggy no-sparse-layers output stores the tower stack
			// starting at one layer_height: 0.12, 0.24, 0.36, ...
			origWtZ := float64(j+1) * p.LayerHeight
			tcIndex++
			oldExt := initExt
			newExt := otherExt
			if tcIndex%2 == 0 {
				oldExt, newExt = otherExt, initExt
			}
			emitTowerVisit(add, p, tg, layer, modelZ, origWtZ, tcIndex, oldExt, newExt)
		}
	}

	add("; EXECUTABLE_BLOCK_END")
	add("; end of fixture")

	eol := "\n"
	if p.CRLF {
		eol = "\r\n"
	}
	return []byte(strings.Join(lines, eol) + eol)
}

// emitSmallLayer1Tower emits a pre-existing prime-tower visit on Layer 1.
func emitSmallLayer1Tower(add func(string, ...interface{}), tg towerGeometry, baseZ, lineWidth float64) {
	add("G1 Z%s", fnum(baseZ))
	add("; LAYER_HEIGHT: %s", fnum(baseZ))
	add("; FEATURE: Prime tower")
	add("; LINE_WIDTH: %s", fnum(lineWidth))
	add("; WIPE_TOWER_START")
	e := RoundedRectEPerMM(lineWidth, baseZ, tg.diameter, tg.flowRatio)
	x0, y0 := tg.toWorld(-2, -2)
	x1, y1 := tg.toWorld(2, -2)
	x2, y2 := tg.toWorld(2, 2)
	x3, y3 := tg.toWorld(-2, 2)
	add("M204 S500")
	add("G1 X%s Y%s E%s F3000", fnum(x1), fnum(y1), fnum(4*e))
	add("G1 X%s Y%s E%s", fnum(x2), fnum(y2), fnum(4*e))
	add("G1 X%s Y%s E%s", fnum(x3), fnum(y3), fnum(4*e))
	add("G1 X%s Y%s E%s", fnum(x0), fnum(y0), fnum(4*e))
	add("; WIPE_TOWER_END")
}

// towerGeometry maps local tower coordinates (centered at the tower centre)
// to world XY.
type towerGeometry struct {
	cx, cy      float64
	coreHalf    float64
	lineWidth   float64
	layerHeight float64
	flowRatio   float64
	diameter    float64
	rotation    float64 // degrees
}

func (tg towerGeometry) toWorld(u, v float64) (float64, float64) {
	rad := tg.rotation * math.Pi / 180
	c, s := math.Cos(rad), math.Sin(rad)
	return tg.cx + u*c - v*s, tg.cy + u*s + v*c
}

func (tg towerGeometry) origEPerMM() float64 {
	// Bambu's original tower extrusions in the reference fixture are emitted
	// with the rounded-rectangle area at the source line width/height. The
	// flow ratio is applied by the base-layer synthesis when rescaling.
	return RoundedRectEPerMM(tg.lineWidth, tg.layerHeight, tg.diameter, 1.0)
}

func emitTowerVisit(
	add func(string, ...interface{}),
	p FixtureParams,
	tg towerGeometry,
	layer int,
	modelZ, wtZ float64,
	tcIndex, oldExt, newExt int,
) {
	// Lead-in from the model to the tower at the current model Z, then descend
	// to the tower-local Z (kept within the 12-line lookback window used by
	// typical post-processors).
	leadX, leadY := tg.toWorld(-tg.coreHalf-2, -tg.coreHalf-2)
	add("M204 S10000")
	add("G17")
	add("G3 Z%s I1.0 J1.0 P1 F60000", fnum(modelZ+p.ZHop))
	add("G1 X%s Y%s Z%s", fnum(leadX), fnum(leadY), fnum(modelZ+p.ZHop))
	add("G1 Z%s", fnum(modelZ))
	add("G1 E%s F1800", fnum(p.RetractLen))
	add("G1 E-%s", fnum(p.RetractLen))
	add("G1 Z%s F60000", fnum(wtZ))
	add("G1 E%s F1800", fnum(p.RetractLen))

	if p.HasBrim {
		emitBrimBlock(add, tg)
	}
	emitCoreGridBlock(add, tg, layer)
	emitToolchangeBlock(add, p, tg, layer, modelZ, wtZ, tcIndex, oldExt, newExt)
}

func emitBrimBlock(add func(string, ...interface{}), tg towerGeometry) {
	ePerMM := tg.origEPerMM()
	add("; LAYER_HEIGHT: %s", fnum(tg.layerHeight))
	add("; FEATURE: Prime tower")
	add("; LINE_WIDTH: %s", fnum(tg.lineWidth))
	add("; WIPE_TOWER_START")
	add("M204 S6000")
	for loop := 0; loop < 4; loop++ {
		half := tg.coreHalf + (float64(loop)+0.5)*tg.lineWidth
		us := []float64{-half, half, half, -half, -half}
		vs := []float64{-half, -half, half, half, -half}
		x0, y0 := tg.toWorld(us[0], vs[0])
		// Travel move to start of this loop (must not carry E).
		add("G1 X%s Y%s", fnum(x0), fnum(y0))
		add("M204 S500")
		for k := 1; k < len(us); k++ {
			x1, y1 := tg.toWorld(us[k], vs[k])
			dist := math.Hypot(x1-x0, y1-y0)
			add("G1 X%s Y%s E%s F3000", fnum(x1), fnum(y1), fnum(dist*ePerMM))
			x0, y0 = x1, y1
		}
	}
	add("; WIPE_TOWER_END")
}

func emitCoreGridBlock(add func(string, ...interface{}), tg towerGeometry, layer int) {
	ePerMM := tg.origEPerMM()
	add("G1 X%s Y%s F3600", fnum(tg.cx), fnum(tg.cy))
	add("; LAYER_HEIGHT: %s", fnum(tg.layerHeight))
	add("; FEATURE: Prime tower")
	add("; LINE_WIDTH: %s", fnum(tg.lineWidth))
	add("; WIPE_TOWER_START")
	add("M204 S6000")
	add("G1 X%s Y%s", fnum(tg.cx), fnum(tg.cy))

	// Perimeter.
	S := tg.coreHalf
	corners := [][2]float64{{-S, -S}, {S, -S}, {S, S}, {-S, S}, {-S, -S}}
	x0, y0 := tg.toWorld(corners[0][0], corners[0][1])
	add("G1 X%s Y%s", fnum(x0), fnum(y0))
	add("M204 S500")
	for k := 1; k < len(corners); k++ {
		x1, y1 := tg.toWorld(corners[k][0], corners[k][1])
		dist := math.Hypot(x1-x0, y1-y0)
		add("G1 X%s Y%s E%s F3000", fnum(x1), fnum(y1), fnum(dist*ePerMM))
		x0, y0 = x1, y1
	}

	// Dense zig-zag fill inside the core, symmetric in V so its centroid is
	// the tower centre.
	add(";--------------------")
	add("; CP EMPTY GRID START")
	add("; layer #%d", layer+1)
	add("M204 S500")
	uEdge := S - tg.lineWidth
	vEdge := S - tg.lineWidth
	nRows := int(math.Floor(2 * vEdge / tg.lineWidth))
	if nRows < 1 {
		nRows = 1
	}
	if nRows%2 == 1 {
		nRows++ // keep first/last rows symmetric
	}
	var rows []float64
	for i := 0; i <= nRows; i++ {
		rows = append(rows, -vEdge+2*vEdge*float64(i)/float64(nRows))
	}
	leftX, leftY := tg.toWorld(-uEdge, rows[0])
	add("G1 X%s Y%s F60000", fnum(leftX), fnum(leftY))
	for i, v := range rows {
		toU := uEdge
		if i%2 == 1 {
			toU = -uEdge
		}
		wx, wy := tg.toWorld(toU, v)
		add("G1 X%s Y%s E%s F3000", fnum(wx), fnum(wy), fnum(2*uEdge*ePerMM))
		if i+1 < len(rows) {
			// The next row starts at this endpoint; make the small vertical
			// step part of the extruded zig-zag (as Bambu Studio does).
			nx, ny := tg.toWorld(toU, rows[i+1])
			add("G1 X%s Y%s E%s F3000", fnum(nx), fnum(ny), fnum(math.Abs(rows[i+1]-v)*ePerMM))
		}
	}
	add("; CP EMPTY GRID END")
	add(";------------------")
	add("; WIPE_TOWER_END")
}

func emitToolchangeBlock(
	add func(string, ...interface{}),
	p FixtureParams,
	tg towerGeometry,
	layer int,
	modelZ, wtZ float64,
	tcIndex, oldExt, newExt int,
) {
	ePerMM := tg.origEPerMM()
	// Travel to the center before the toolchange block.
	add("G1 X%s Y%s F3600", fnum(tg.cx), fnum(tg.cy))
	add("; LAYER_HEIGHT: %s", fnum(tg.layerHeight))
	add("; FEATURE: Prime tower")
	add("; LINE_WIDTH: %s", fnum(tg.lineWidth))
	add(";--------------------")
	add("; CP TOOLCHANGE START")
	add("; toolchange #%d", tcIndex)
	add("; material : PLA -> PLA")
	add(";--------------------")
	add("M220 B")
	add("M220 S100")
	add("; WIPE_TOWER_START")

	if p.IncludeModelZHopInsideWT {
		add("G1 E-%s F1200", fnum(p.RetractLen))
		add("M204 S10000")
		add("G17")
		add("G3 Z%s I1.217 J0 P1 F60000", fnum(modelZ+p.ZHop))
	} else {
		add("G1 E-%s F1800", fnum(p.RetractLen))
		add("M204 S10000")
		add("G17")
		add("G3 Z%s I1.217 J0 P1 F60000", fnum(wtZ+p.ZHop))
	}
	add("; stop printing object, unique label id: 208")
	add("M625")
	travelX, travelY := tg.toWorld(-tg.coreHalf+2, -2)
	add("G1 X%s Y%s", fnum(travelX), fnum(travelY))
	add("G1 Z%s", fnum(wtZ))
	add("G1 E%s F1800", fnum(p.RetractLen))
	add("; LAYER_HEIGHT: %s", fnum(tg.layerHeight))
	add("; FEATURE: Prime tower")
	add("; LINE_WIDTH: %s", fnum(tg.lineWidth))
	add("; NOZZLE_CHANGE_START OF%d NF%d ON%d NN%d", oldExt, newExt, oldExt, newExt)
	add("M204 S500")
	emitPurgeLines(add, tg, wtZ, ePerMM, 4)
	add("; NOZZLE_CHANGE_END OF%d NF%d ON%d NN%d", oldExt, newExt, oldExt, newExt)
	add("M400")
	add("M104 T%d S25 N0 C ;Multi extruder pre cooling", oldExt)
	add("; WIPE_START")
	add("G1 F3600")
	add("M204 S500")
	wipeX, wipeY := tg.toWorld(-tg.coreHalf+1, 2)
	add("G1 X%s Y%s E-%s F1800", fnum(wipeX), fnum(wipeY), fnum(p.RetractLen))
	add("; WIPE_END")
	add("G1 E-.1 F1200")
	add("M204 S10000")
	add("G17")
	add("G3 Z%s I1.217 J0 P1 F5400", fnum(wtZ+p.ZHop))
	add("; filament end gcode")
	add("")
	add("")
	add("; FilamentChangeGCodeStart")
	add(";======== X2D filament_change gcode ==========")
	add(";===== 2026/07/29 =====")
	add("")
	add("M620 S%dA B H-1", newExt)
	add(";M204 S9000")
	add("")
	if p.IncludeSecondSpiralLift {
		add("G17")
		add("G2 Z%s I0.86 J0.86 P1 F10000 ; spiral lift a little from second lift", fnum(wtZ+2*p.ZHop))
		add("")
	}
	add(";nozzle_change_gcode")
	add("")
	add("G1 Z%s F1200", fnum(modelZ+3.0))
	add("M400")
	add("M106 P1 S0")
	add("M620.10 A0 F149.669 L0 H0.4 T240 P220 S1")
	add("M620.10 A1 F299.339 L0 H0.4 T220 P220 S1")
	add("M620.15 C210")
	add("M620.11 P0 L0 I%d B-1 E0", newExt)
	add("M620.22 I%d P1 ; enable remote extruder runout auto purge.", newExt)
	add("T%d H-1", newExt)
	add("M73 E%d", tcIndex)
	add(";deretract")
	add("M1002 set_filament_type:PLA")
	add("M400")
	add("M83")
	add("M620.10 R%s", fnum(p.RetractLen))
	add("M628 S0")
	add("M629")
	add("M400")
	add("M983.3 F5 A0.4 R%s", fnum(p.RetractLen))
	add("M400")
	add("G1 Z%s F3000", fnum(modelZ+3.0))
	add("M621 S%dA B", newExt)
	add("M622.1 S0 ;for prev version, default skip")
	add("M622 J1")
	add("M983.3 F5 A0.4 R%s", fnum(p.RetractLen))
	add("M400")
	add("G1 Z%s", fnum(modelZ+3.0))
	add("M623")
	add("M620.6 I%d H-1 W1 ;enable ams air printing detect", newExt)
	add("M1015.3 S0;disable tpu clog detect")
	add("M1015.4 S1 K1 H0.4 ;enable E air printing detect")
	add("M204 S10000")
	add("G1 Y256 F18000")
	add("; FilamentChangeGCodeEnd")
	add("M106 S255")
	backX, backY := tg.toWorld(-tg.coreHalf-2, 2)
	add("G1 X%s Y%s F60000", fnum(backX), fnum(backY))
	add("G1 Z%s", fnum(modelZ))
	add("G17")
	add("G3 Z%s I0 J1.217 P1", fnum(modelZ+p.ZHop))
	add("G1 X%s Y%s Z%s", fnum(backX), fnum(backY), fnum(modelZ+p.ZHop))
	add("G1 Z%s", fnum(modelZ))
	add("G1 E%s F1800", fnum(p.RetractLen))
	add("G1 Z%s F60000", fnum(wtZ))
	add("G4 S0")
	add("; CP_TOOLCHANGE_WIPE CT%d FL%d", newExt, oldExt)
	add("; LINE_WIDTH: %s", fnum(tg.lineWidth))
	add("; LAYER_HEIGHT: %s", fnum(tg.layerHeight))
	add("M204 S500")
	emitPurgeLines(add, tg, wtZ, ePerMM, 4)
	add("; WIPE_TOWER_END")
	add("M220 R")
	add("G1 F60000")
	add("G4 S0")
	add("G92 E0")
	add("; CP TOOLCHANGE END")
	add(";------------------")
	add("")
}

// emitPurgeLines emits n symmetric horizontal extrusion lines inside the core.
func emitPurgeLines(add func(string, ...interface{}), tg towerGeometry, z, ePerMM float64, n int) {
	u2 := tg.coreHalf - 2
	v2 := tg.coreHalf - 3
	var rows []float64
	if n <= 1 {
		rows = []float64{0}
	} else {
		for i := 0; i < n; i++ {
			rows = append(rows, -v2+2*v2*float64(i)/float64(n-1))
		}
	}
	for i, v := range rows {
		var fromU, toU float64
		if i%2 == 0 {
			fromU, toU = -u2, u2
		} else {
			fromU, toU = u2, -u2
		}
		fx, fy := tg.toWorld(fromU, v)
		tx, ty := tg.toWorld(toU, v)
		add("G1 X%s Y%s F60000", fnum(fx), fnum(fy))
		add("G1 X%s Y%s E%s F3000", fnum(tx), fnum(ty), fnum(2*u2*ePerMM))
	}
}

func fnum(v float64) string {
	s := fmt.Sprintf("%.4f", v)
	s = strings.TrimRight(s, "0")
	s = strings.TrimRight(s, ".")
	if s == "" || s == "-0" {
		return "0"
	}
	return s
}
