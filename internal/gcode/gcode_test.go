package gcode

import (
	"bytes"
	"strings"
	"testing"
)

func minimalTransformableGCode(headerExtra, cfgExtra string) []byte {
	var b strings.Builder
	b.WriteString("; header\n")
	b.WriteString("T0\n")
	b.WriteString(headerExtra)
	b.WriteString("; CHANGE_LAYER\n")
	b.WriteString("; Z_HEIGHT: 0.2\n")
	b.WriteString("; OBJECT_ID: 1\n")
	b.WriteString("G1 Z1.0 F60000\n")
	b.WriteString("G1 Z0.2\n")
	b.WriteString("G1 E0.4 F1800\n")
	b.WriteString("; FEATURE: Outer wall\n")
	b.WriteString("G1 X10 Y10 E0.5 F3000\n")
	b.WriteString("; CHANGE_LAYER\n")
	b.WriteString("; Z_HEIGHT: 0.32\n")
	b.WriteString("G1 X10 Y10 E0.5 F3000\n")
	b.WriteString("G1 Z0.12 F60000\n")
	b.WriteString("; WIPE_TOWER_START\n")
	b.WriteString("; CP EMPTY GRID START\n")
	b.WriteString("G1 X100 Y100 F60000\n")
	b.WriteString("G1 X120 Y100 E1.0 F3000\n")
	b.WriteString("G1 X120 Y120 E1.0 F3000\n")
	b.WriteString("G1 X100 Y120 E1.0 F3000\n")
	b.WriteString("G1 X100 Y100 E1.0 F3000\n")
	b.WriteString("; CP EMPTY GRID END\n")
	b.WriteString("; WIPE_TOWER_END\n")
	b.WriteString("; CONFIG_BLOCK_START\n")
	b.WriteString("; enable_prime_tower = 1\n")
	b.WriteString("; wipe_tower_no_sparse_layers = 1\n")
	b.WriteString("; initial_layer_print_height = 0.2\n")
	b.WriteString("; layer_height = 0.12\n")
	b.WriteString(cfgExtra)
	b.WriteString("; CONFIG_BLOCK_END\n")
	return []byte(b.String())
}

func TestProcess_AbsoluteExtrusionNoOp(t *testing.T) {
	t.Run("modal M82 before layer 1", func(t *testing.T) {
		in := minimalTransformableGCode("M82\n", "")
		out, changed, err := Process(in)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if changed || !bytes.Equal(out, in) {
			t.Fatalf("expected byte-for-byte no-op on M82 file, got changed=%v", changed)
		}
	})

	t.Run("use_relative_e_distances = 0 in config", func(t *testing.T) {
		in := minimalTransformableGCode("M83\n", "; use_relative_e_distances = 0\n")
		out, changed, err := Process(in)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if changed || !bytes.Equal(out, in) {
			t.Fatalf("expected byte-for-byte no-op when use_relative_e_distances=0, got changed=%v", changed)
		}
	})
}

func TestProcess_EmitsFanOffForBasePad(t *testing.T) {
	in := minimalTransformableGCode("M83\nM106 S255\n", "")
	out, changed, err := Process(in)
	if err != nil || !changed {
		t.Fatalf("expected transform, got changed=%v err=%v", changed, err)
	}
	s := string(out)
	start := strings.Index(s, "; PRIME_TOWER_BASE_SYNTH_START")
	end := strings.Index(s, "; PRIME_TOWER_BASE_SYNTH_END")
	if start < 0 || end < 0 || end <= start {
		t.Fatalf("missing synthesized base block")
	}
	if !strings.Contains(s[start:end], "\nM106 S0\n") {
		t.Fatalf("synthesized base block did not emit M106 S0:\n%s", s[start:end])
	}
}

func TestProcess_LongPreTowerTransitionShifted(t *testing.T) {
	var b strings.Builder
	b.WriteString("T0\nM83\n")
	b.WriteString("; CHANGE_LAYER\n; Z_HEIGHT: 0.2\n; OBJECT_ID: 1\nG1 Z0.2\nG1 E0.4 F1800\n; FEATURE: Outer wall\nG1 X10 Y10 E0.5\n")
	b.WriteString("; CHANGE_LAYER\n; Z_HEIGHT: 1.40\n")
	b.WriteString("G1 X10 Y10 E0.5\n")
	// 20 non-extruding lines (> old 12-line magic lookback) between last model
	// extrusion and ; WIPE_TOWER_START, with the tower Z descent at the start.
	b.WriteString("G1 Z0.12 F60000\n")
	for i := 0; i < 20; i++ {
		b.WriteString("; custom pre-tower comment\n")
	}
	b.WriteString("; WIPE_TOWER_START\n; CP EMPTY GRID START\n")
	b.WriteString("G1 X100 Y100 F60000\nG1 X120 Y100 E1.0\nG1 X120 Y120 E1.0\nG1 X100 Y120 E1.0\n")
	b.WriteString("; CP EMPTY GRID END\n; WIPE_TOWER_END\n")
	b.WriteString("; CONFIG_BLOCK_START\n; enable_prime_tower = 1\n; wipe_tower_no_sparse_layers = 1\n; initial_layer_print_height = 0.2\n; layer_height = 0.12\n; CONFIG_BLOCK_END\n")

	out, changed, err := Process([]byte(b.String()))
	if err != nil || !changed {
		t.Fatalf("expected transform, got changed=%v err=%v", changed, err)
	}
	if !strings.Contains(string(out), "G1 Z0.32 F60000\n") {
		t.Fatalf("expected pre-tower G1 Z0.12 (20 lines before WIPE_TOWER_START) to shift to Z0.32")
	}
}

func TestParseMove(t *testing.T) {
	text := "  g3 X10.5 y-2.25 Z.52 E0.4 F60000 ; spiral lift"
	m, ok := parseMove(text)
	if !ok {
		t.Fatalf("expected parseMove to succeed")
	}
	if m.cmdNum != 3 || !m.isArc() {
		t.Fatalf("got cmdNum=%d isArc=%v, want 3/true", m.cmdNum, m.isArc())
	}
	if !m.hasX || m.x != 10.5 || !m.hasY || m.y != -2.25 || !m.hasZ || m.z != 0.52 || !m.hasE || m.e != 0.4 || !m.hasF || m.f != 60000 {
		t.Fatalf("unexpected parsed fields: %+v", m)
	}
	if got := text[m.zStart:m.zEnd]; got != "Z.52" {
		t.Fatalf("z token slice = %q, want %q", got, "Z.52")
	}
	if _, ok := parseMove("G92 E0"); ok {
		t.Fatalf("G92 should not parse as G0..G3 move")
	}
}

func TestModalXYBefore_Backwards(t *testing.T) {
	lines := []line{
		{text: "G1 X1 Y2"},
		{text: "G1 X10"},
		{text: "; comment"},
		{text: "G1 Y20"},
		{text: "M204 S500"},
	}
	x, y, hasX, hasY := modalXYBefore(lines, 0, len(lines))
	if !hasX || !hasY || x != 10 || y != 20 {
		t.Fatalf("got (%v, %v, %v, %v), want (10, 20, true, true)", x, y, hasX, hasY)
	}
}
