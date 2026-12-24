package tests

// contract_test.go is the executable specification for some-sparse-layers.
//
// The tests never import the Go implementation. They execute the binary
// selected by SOME_SPARSE_LAYERS_BIN (or the module root built in TestMain)
// as a black box and validate the written G-code with the physical simulator
// in simulator.go. Any rewrite in another language must satisfy these same
// contracts:
//
//	some-sparse-layers <input.gcode>
//	    modifies input atomically in place
//	some-sparse-layers -o <output.gcode> <input.gcode>
//	    writes output without touching input (exact copy on no-op)
//	exit code 0 on success (including no-op), non-zero on error
//
// Behavior:
//   - If enable_prime_tower != 1, wipe_tower_no_sparse_layers != 1, there are
//     no ; WIPE_TOWER_START blocks, or Layer 1 already has a prime-tower visit,
//     the file is a byte-for-byte no-op.
//   - Otherwise a Layer 1 base pad is synthesized at initial_layer_print_height
//     with the part fan off and outside M624, covering the first tower layer's
//     core + brim, and every original prime-tower visit is shifted up by
//     +initial_layer_print_height while model-space Z moves are untouched.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

var binaryPath string

func TestMain(m *testing.M) {
	cleanup := func() {}
	if p := os.Getenv("SOME_SPARSE_LAYERS_BIN"); p != "" {
		binaryPath = p
	} else {
		goBin := "go"
		if _, err := exec.LookPath(goBin); err != nil {
			if _, statErr := os.Stat("/usr/local/go/bin/go"); statErr == nil {
				goBin = "/usr/local/go/bin/go"
			}
		}
		tmp, err := os.MkdirTemp("", "some-sparse-layers-test-bin-*")
		if err != nil {
			fmt.Fprintf(os.Stderr, "cannot create temp dir: %v\n", err)
			os.Exit(1)
		}
		cleanup = func() { os.RemoveAll(tmp) }

		wd, _ := os.Getwd()
		root := wd
		for {
			if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
				break
			}
			parent := filepath.Dir(root)
			if parent == root {
				root = wd
				break
			}
			root = parent
		}
		bin := filepath.Join(tmp, "some-sparse-layers")
		cmd := exec.Command(goBin, "build", "-o", bin, ".")
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "failed to build .: %v\n%s\n", err, out)
			os.RemoveAll(tmp)
			os.Exit(1)
		}
		binaryPath = bin
	}
	code := m.Run()
	cleanup()
	os.Exit(code)
}

// ---------------------------------------------------------------------------
// CLI / fixture helpers
// ---------------------------------------------------------------------------

func runBinary(t *testing.T, args ...string) (stdout, stderr string, exitCode int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binaryPath, args...)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		t.Fatalf("binary timed out: %s %v", binaryPath, args)
	}
	if err == nil {
		return outBuf.String(), errBuf.String(), 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return outBuf.String(), errBuf.String(), ee.ExitCode()
	}
	t.Fatalf("failed to execute %s %v: %v", binaryPath, args, err)
	return "", "", -1
}

func mustRunOK(t *testing.T, args ...string) {
	t.Helper()
	stdout, stderr, code := runBinary(t, args...)
	if code != 0 {
		t.Fatalf("command %s %v failed with exit code %d\nstdout:\n%s\nstderr:\n%s", binaryPath, args, code, stdout, stderr)
	}
}

func repoFixturePath(t *testing.T, relPath string) string {
	t.Helper()
	candidates := []string{
		filepath.Join("..", "testdata", relPath),
		filepath.Join("testdata", relPath),
		filepath.Join("..", "..", "testdata", relPath),
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			abs, err := filepath.Abs(c)
			if err != nil {
				return c
			}
			return abs
		}
	}
	t.Fatalf("reference fixture %q not found under testdata/", relPath)
	return ""
}

func baseTransformParams() FixtureParams {
	p := DefaultFixtureParams()
	p.FirstTowerLayer = 10
	p.NumTowerLayers = 3
	p.HasBrim = true
	p.IncludeSecondSpiralLift = true
	p.IncludeModelZHopInsideWT = false
	return p
}

// runTransformFixture writes a synthetic fixture, runs the binary with -o, and
// verifies the input file was not touched.
func runTransformFixture(t *testing.T, p FixtureParams) (input, output []byte, inG, outG *GCode) {
	t.Helper()
	dir := t.TempDir()
	inPath := filepath.Join(dir, "in.gcode")
	outPath := filepath.Join(dir, "out.gcode")
	input = GenerateFixture(p)
	if err := os.WriteFile(inPath, input, 0644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	mustRunOK(t, "-o", outPath, inPath)

	gotIn, err := os.ReadFile(inPath)
	if err != nil {
		t.Fatalf("read input after -o run: %v", err)
	}
	if !bytes.Equal(gotIn, input) {
		t.Fatalf("-o mode modified the input file")
	}
	output, err = os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	inG = ParseGCode(input)
	outG = ParseGCode(output)
	return
}

func assertNoOpFixture(t *testing.T, p FixtureParams) {
	t.Helper()
	dir := t.TempDir()
	inPath := filepath.Join(dir, "in.gcode")
	outPath := filepath.Join(dir, "out.gcode")
	input := GenerateFixture(p)
	if err := os.WriteFile(inPath, input, 0644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	mustRunOK(t, "-o", outPath, inPath)
	got, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if !bytes.Equal(got, input) {
		t.Fatalf("expected byte-for-byte no-op, got %d bytes differing (input %d bytes, output %d bytes)",
			diffByteCount(input, got), len(input), len(got))
	}
	gotIn, _ := os.ReadFile(inPath)
	if !bytes.Equal(gotIn, input) {
		t.Fatalf("-o no-op modified input file")
	}
}

func diffByteCount(a, b []byte) int {
	n := 0
	max := len(a)
	if len(b) > max {
		max = len(b)
	}
	for i := 0; i < max; i++ {
		if i >= len(a) || i >= len(b) || a[i] != b[i] {
			n++
		}
	}
	return n
}

// assertCommonTowerFix checks the physical invariants shared by all
// transformable synthetic fixtures.
func assertCommonTowerFix(t *testing.T, p FixtureParams, inG, outG *GCode, expectBrim bool) {
	t.Helper()
	expectedE := RoundedRectEPerMM(p.LineWidth, p.InitialLayerHeight, p.FilamentDiameter, p.FlowRatio)
	AssertLayer1BasePad(t, outG, p.InitialLayerHeight, expectedE, 0.10)

	inZ := inG.TowerPrintZ()
	if len(inZ) == 0 {
		t.Fatalf("synthetic fixture has no original tower layers")
	}
	outZ := AssertTowerStack(t, outG, p.InitialLayerHeight)
	if len(outZ) != len(inZ)+1 {
		t.Errorf("tower layer count: output=%d, want %d (original %d + Layer 1 pad)", len(outZ), len(inZ)+1, len(inZ))
	}
	for l, iz := range inZ {
		oz, ok := outZ[l]
		if !ok {
			t.Errorf("tower layer %d missing from output", l)
			continue
		}
		want := iz + p.InitialLayerHeight
		if math.Abs(oz-want) > 2e-3 {
			t.Errorf("tower layer %d Z=%.4f, want original %.4f + initial layer %.4f = %.4f", l, oz, iz, p.InitialLayerHeight, want)
		}
	}
	firstLayer := inG.SortedTowerLayers()[0]
	wantFirst := p.InitialLayerHeight + inZ[firstLayer]
	if math.Abs(outZ[firstLayer]-wantFirst) > 2e-3 {
		t.Errorf("first original tower layer %d Z=%.4f, want initial_layer_print_height + orig_wt_z = %.4f", firstLayer, outZ[firstLayer], wantFirst)
	}

	if expectBrim {
		AssertBrimSupported(t, outG, firstLayer, 1.0)
	}
	AssertCoreCovered(t, outG, firstLayer, 1.0)
	AssertPadWithinFootprint(t, outG, firstLayer, 1.0)
	AssertNonTowerExtrusionsUnchanged(t, inG, outG)

	towerSet := make(map[int]bool)
	for l := range inZ {
		towerSet[l] = true
	}
	AssertZPreservation(t, inG, outG, p.InitialLayerHeight, towerSet)
}

func movesOnLayer(g *GCode, layer int) []ZMove {
	var out []ZMove
	for _, m := range g.ZMoves {
		if m.Layer == layer {
			out = append(out, m)
		}
	}
	return out
}

func filterMoves(ms []ZMove, pred func(ZMove) bool) []ZMove {
	var out []ZMove
	for _, m := range ms {
		if pred(m) {
			out = append(out, m)
		}
	}
	return out
}

func moveValues(ms []ZMove) []float64 {
	out := make([]float64, len(ms))
	for i, m := range ms {
		out[i] = m.To
	}
	sort.Float64s(out)
	return out
}

func assertValuesNear(t *testing.T, label string, got, want []float64, tol float64) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s: got %d values %v, want %d values %v", label, len(got), got, len(want), want)
		return
	}
	for i := range want {
		if math.Abs(got[i]-want[i]) > tol {
			t.Errorf("%s: value[%d]=%.4f, want %.4f (got %v, want %v)", label, i, got[i], want[i], got, want)
		}
	}
}

func hasValue(vals []float64, v, tol float64) bool {
	for _, x := range vals {
		if math.Abs(x-v) <= tol {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Real reference fixture tests
// ---------------------------------------------------------------------------

type realFixtureCase struct {
	name            string
	defaultRelPath  string
	noSparseRelPath string
	wantFirstLayer  int
	wantLastLayer   int
	wantTowerCount  int
}

var realFixtureCases = []realFixtureCase{
	{
		name:            "prime-tower-test",
		defaultRelPath:  "prime-tower-test/prime-tower-test_PLA_1h10m_default.gcode",
		noSparseRelPath: "prime-tower-test/prime-tower-test_PLA_1h6m_no_sparse_layers.gcode",
		wantFirstLayer:  67,
		wantLastLayer:   133,
		wantTowerCount:  67,
	},
}

func TestRealFixture_DefaultIsNoOp(t *testing.T) {
	for _, tc := range realFixtureCases {
		t.Run(tc.name, func(t *testing.T) {
			src := repoFixturePath(t, tc.defaultRelPath)
			input, err := os.ReadFile(src)
			if err != nil {
				t.Fatalf("read fixture: %v", err)
			}
			dir := t.TempDir()
			outPath := filepath.Join(dir, "out.gcode")
			mustRunOK(t, "-o", outPath, src)
			out, err := os.ReadFile(outPath)
			if err != nil {
				t.Fatalf("read output: %v", err)
			}
			if !bytes.Equal(out, input) {
				t.Fatalf("default fixture (wipe_tower_no_sparse_layers = 0) was modified: %d differing bytes", diffByteCount(input, out))
			}
			// The source fixture must never be modified by a -o run.
			after, _ := os.ReadFile(src)
			if !bytes.Equal(after, input) {
				t.Fatalf("source fixture was modified")
			}

			// In-place no-op must also preserve bytes exactly.
			noopPath := filepath.Join(dir, "noop.gcode")
			if err := os.WriteFile(noopPath, input, 0644); err != nil {
				t.Fatalf("write copy: %v", err)
			}
			mustRunOK(t, noopPath)
			got, _ := os.ReadFile(noopPath)
			if !bytes.Equal(got, input) {
				t.Fatalf("in-place no-op on default fixture changed bytes (%d differing)", diffByteCount(input, got))
			}
		})
	}
}

func TestRealFixture_NoSparseLayers_PhysicalInvariants(t *testing.T) {
	for _, tc := range realFixtureCases {
		t.Run(tc.name, func(t *testing.T) {
			src := repoFixturePath(t, tc.noSparseRelPath)
			input, err := os.ReadFile(src)
			if err != nil {
				t.Fatalf("read fixture: %v", err)
			}
			dir := t.TempDir()
			outPath := filepath.Join(dir, "out.gcode")
			mustRunOK(t, "-o", outPath, src)
			out, err := os.ReadFile(outPath)
			if err != nil {
				t.Fatalf("read output: %v", err)
			}
			after, _ := os.ReadFile(src)
			if !bytes.Equal(after, input) {
				t.Fatalf("-o run modified the source fixture")
			}
			if bytes.Equal(out, input) {
				t.Fatalf("no_sparse_layers fixture was not transformed")
			}

			inG := ParseGCode(input)
			outG := ParseGCode(out)

			initialH := inG.ConfigFloat("initial_layer_print_height", 0, 0.2)
			lineW := inG.ConfigFloat("initial_layer_line_width", 0, 0.5)
			flow := inG.ConfigFloat("initial_layer_flow_ratio", 0, 1.0)
			diam := inG.ConfigFloat("filament_diameter", 0, 1.75)
			expectedE := RoundedRectEPerMM(lineW, initialH, diam, flow)

			// --- Layer 1 base pad: Z=initialH, fan off, outside M624, valid E/mm --
			AssertLayer1BasePad(t, outG, initialH, expectedE, 0.25)

			// --- Original tower layers all shifted +initialH ---------------------
			inZ := inG.TowerPrintZ()
			inLayers := inG.SortedTowerLayers()
			if len(inLayers) == 0 {
				t.Fatalf("reference input has no prime-tower layers")
			}
			firstL := inLayers[0]
			lastL := inLayers[len(inLayers)-1]
			if tc.wantTowerCount > 0 && len(inZ) != tc.wantTowerCount {
				t.Fatalf("reference input: got %d tower layers, want %d", len(inZ), tc.wantTowerCount)
			}
			if tc.wantFirstLayer > 0 && (firstL != tc.wantFirstLayer || lastL != tc.wantLastLayer) {
				t.Fatalf("reference tower layers span %d..%d, want %d..%d", firstL, lastL, tc.wantFirstLayer, tc.wantLastLayer)
			}

			outZ := AssertTowerStack(t, outG, initialH)
			if len(outZ) != len(inZ)+1 {
				t.Errorf("output tower layer count = %d, want %d (Layer 1 base + %d original)", len(outZ), len(inZ)+1, len(inZ))
			}
			if math.Abs(outZ[1]-initialH) > 1e-4 {
				t.Errorf("Layer 1 base pad Z=%.4f, want %.4f", outZ[1], initialH)
			}
			for _, l := range inLayers {
				want := inZ[l] + initialH
				if math.Abs(outZ[l]-want) > 1e-4 {
					t.Errorf("tower layer %d shifted to Z=%.4f, want %.4f (orig %.4f + %.2f)", l, outZ[l], want, inZ[l], initialH)
				}
			}

			// --- Brim + core of L_first fully supported by Layer 1 pad -----------
			brimDist := AssertBrimSupported(t, outG, firstL, 1.0)
			if brimDist > 0.1 {
				t.Logf("note: brim max support distance %.4f mm is within 1.0 mm contract but above 0.1 mm", brimDist)
			}
			AssertCoreCovered(t, outG, firstL, 1.0)
			AssertPadWithinFootprint(t, outG, firstL, 1.0)

			// --- Retraction balance at first OBJECT_ID on Layer 1 ----------------
			inEv, okIn := inG.FirstObjectID(1)
			outEv, okOut := outG.FirstObjectID(1)
			if !okIn || !okOut {
				t.Fatalf("missing first OBJECT_ID event on Layer 1 (input=%v output=%v)", okIn, okOut)
			}
			if math.Abs(outEv.PureE-inEv.PureE) > 1e-3 {
				t.Errorf("retraction state changed at first Layer 1 OBJECT_ID: input PureE=%.4f output PureE=%.4f", inEv.PureE, outEv.PureE)
			}
			t.Logf("retraction state at first Layer 1 OBJECT_ID preserved: PureE=%.4f", outEv.PureE)

			// --- Model extrusions and Z moves untouched --------------------------
			AssertNonTowerExtrusionsUnchanged(t, inG, outG)
			towerSet := make(map[int]bool)
			for _, l := range inLayers {
				towerSet[l] = true
			}
			AssertZPreservation(t, inG, outG, initialH, towerSet)

			// --- G2 second spiral lifts shifted by +initialH ---------------------
			inG2 := filterMoves(inG.ZMoves, func(m ZMove) bool { return m.Cmd == "G2" })
			outG2 := filterMoves(outG.ZMoves, func(m ZMove) bool { return m.Cmd == "G2" })
			inByLayer := make(map[int]float64)
			for _, m := range inG2 {
				inByLayer[m.Layer] = m.To
			}
			outByLayer := make(map[int]float64)
			for _, m := range outG2 {
				outByLayer[m.Layer] = m.To
			}
			for l, iz := range inByLayer {
				oz, ok := outByLayer[l]
				if !ok {
					t.Errorf("G2 spiral lift on layer %d missing from output", l)
					continue
				}
				if math.Abs(oz-(iz+initialH)) > 1e-4 {
					t.Errorf("G2 spiral lift on layer %d shifted to %.4f, want %.4f", l, oz, iz+initialH)
				}
			}
		})
	}
}

func TestRealFixture_Idempotent(t *testing.T) {
	for _, tc := range realFixtureCases {
		t.Run(tc.name, func(t *testing.T) {
			src := repoFixturePath(t, tc.noSparseRelPath)
			dir := t.TempDir()
			out1 := filepath.Join(dir, "out1.gcode")
			out2 := filepath.Join(dir, "out2.gcode")
			mustRunOK(t, "-o", out1, src)
			mustRunOK(t, "-o", out2, out1)
			b1, err := os.ReadFile(out1)
			if err != nil {
				t.Fatalf("read first output: %v", err)
			}
			b2, err := os.ReadFile(out2)
			if err != nil {
				t.Fatalf("read second output: %v", err)
			}
			if bytes.Equal(b1, mustReadFile(t, src)) {
				t.Fatalf("first run did not transform no_sparse_layers fixture")
			}
			if !bytes.Equal(b1, b2) {
				t.Fatalf("second run is not byte-for-byte idempotent: %d differing bytes", diffByteCount(b1, b2))
			}

			// In-place second run on a copy of the first output must also be a no-op.
			inplace := filepath.Join(dir, "inplace.gcode")
			if err := os.WriteFile(inplace, b1, 0644); err != nil {
				t.Fatalf("write copy: %v", err)
			}
			mustRunOK(t, inplace)
			b3, _ := os.ReadFile(inplace)
			if !bytes.Equal(b1, b3) {
				t.Fatalf("in-place second run changed bytes (%d differing)", diffByteCount(b1, b3))
			}
		})
	}
}

func mustReadFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return b
}

// ---------------------------------------------------------------------------
// No-op contract tests
// ---------------------------------------------------------------------------

func TestNoOp_PrimeTowerDisabled(t *testing.T) {
	p := baseTransformParams()
	p.EnablePrimeTower = false
	// Keep tower blocks in the fixture to verify the config gate itself.
	input := GenerateFixture(p)
	if ParseGCode(input).ConfigIsOne("enable_prime_tower") {
		t.Fatal("fixture config enable_prime_tower should be 0")
	}
	if len(ParseGCode(input).Blocks) == 0 {
		t.Fatal("fixture should still contain WIPE_TOWER blocks")
	}
	assertNoOpFixture(t, p)
}

func TestNoOp_SingleColorNoTowerBlocks(t *testing.T) {
	p := baseTransformParams()
	p.NoSparseLayers = true
	p.FirstTowerLayer = 5
	p.NumTowerLayers = 0
	input := GenerateFixture(p)
	if bytes.Contains(input, []byte("; WIPE_TOWER_START")) {
		t.Fatal("fixture must not contain WIPE_TOWER_START")
	}
	assertNoOpFixture(t, p)
}

func TestNoOp_AlreadyHasLayer1Tower(t *testing.T) {
	p := baseTransformParams()
	p.HasLayer1Tower = true
	p.FirstTowerLayer = 3
	p.NumTowerLayers = 2
	input := GenerateFixture(p)
	g := ParseGCode(input)
	if len(g.Layer1PadSegments()) == 0 {
		t.Fatal("fixture must already contain a prime-tower visit on Layer 1")
	}
	assertNoOpFixture(t, p)
}

// ---------------------------------------------------------------------------
// Synthetic transform / invariant tests
// ---------------------------------------------------------------------------

func TestSynthetic_RotatedTower_45And90Deg(t *testing.T) {
	for _, rot := range []float64{45, 90} {
		rot := rot
		t.Run(fmt.Sprintf("%gdeg", rot), func(t *testing.T) {
			p := baseTransformParams()
			p.RotationAngle = rot
			input, output, inG, outG := runTransformFixture(t, p)
			if bytes.Equal(input, output) {
				t.Fatalf("rotation %g: output was not transformed", rot)
			}
			assertCommonTowerFix(t, p, inG, outG, true)
		})
	}
}

func TestSynthetic_NoBrimBlock(t *testing.T) {
	p := baseTransformParams()
	p.HasBrim = false
	p.FirstTowerLayer = 10
	p.NumTowerLayers = 3
	input, output, inG, outG := runTransformFixture(t, p)
	if bytes.Equal(input, output) {
		t.Fatalf("no-brim output was not transformed")
	}
	if inG.ConfigFloat("prime_tower_brim_width", 0, -1) != 0 {
		t.Fatalf("fixture config prime_tower_brim_width should be 0")
	}
	assertCommonTowerFix(t, p, inG, outG, false)
}

func TestSynthetic_FirstToolchangeOnLayer2(t *testing.T) {
	p := baseTransformParams()
	p.FirstTowerLayer = 2
	p.NumTowerLayers = 2
	p.IncludeSecondSpiralLift = false
	p.IncludeModelZHopInsideWT = false
	// Model Z on layer 2 = 0.2 + 0.12 = 0.32; original tower wtZ = 0.12.
	input, output, inG, outG := runTransformFixture(t, p)
	if bytes.Equal(input, output) {
		t.Fatalf("output was not transformed")
	}

	expectedE := RoundedRectEPerMM(p.LineWidth, p.InitialLayerHeight, p.FilamentDiameter, p.FlowRatio)
	AssertLayer1BasePad(t, outG, p.InitialLayerHeight, expectedE, 0.10)

	modelZ2 := inG.LayerZ[2]
	if math.Abs(modelZ2-0.32) > 1e-9 {
		t.Fatalf("fixture layer 2 modelZ=%.4f, want 0.32", modelZ2)
	}
	if math.Abs(inG.TowerPrintZ()[2]-0.12) > 1e-9 {
		t.Fatalf("fixture layer 2 tower wtZ=%.4f, want 0.12", inG.TowerPrintZ()[2])
	}

	outZ := AssertTowerStack(t, outG, p.InitialLayerHeight)
	if math.Abs(outZ[2]-modelZ2) > 1e-4 {
		t.Errorf("layer 2 tower Z=%.4f, want shifted wtZ=%.4f == modelZ", outZ[2], modelZ2)
	}
	if outZ[2] > modelZ2+1e-4 {
		t.Errorf("tower clearance violated on layer 2: %.4f > modelZ %.4f", outZ[2], modelZ2)
	}
	// Every tower layer's printing Z must be <= its model layer Z.
	inZ := inG.TowerPrintZ()
	outZAll := outG.TowerPrintZ()
	for l, z := range outZAll {
		if l != 1 && z > outG.LayerZ[l]+1e-4 {
			t.Errorf("tower clearance violated on layer %d: tower Z=%.4f > model Z=%.4f", l, z, outG.LayerZ[l])
		}
	}
	for l, iz := range inZ {
		if math.Abs(outZ[l]-(iz+p.InitialLayerHeight)) > 2e-3 {
			t.Errorf("tower layer %d Z=%.4f, want %.4f", l, outZ[l], iz+p.InitialLayerHeight)
		}
	}

	// Model-space G3 z-hop on layer 2 (modelZ + zHop = 0.72) must be untouched.
	inModelLifts := filterMoves(movesOnLayer(inG, 2), func(m ZMove) bool {
		return m.Cmd == "G3" && !m.InWipeTower && math.Abs(m.To-(modelZ2+p.ZHop)) < 1e-4
	})
	outModelLifts := filterMoves(movesOnLayer(outG, 2), func(m ZMove) bool {
		return m.Cmd == "G3" && !m.InWipeTower && math.Abs(m.To-(modelZ2+p.ZHop)) < 1e-4
	})
	if len(inModelLifts) == 0 || len(outModelLifts) != len(inModelLifts) {
		t.Errorf("layer 2 model-space G3 lift %.4f: input=%d output=%d", modelZ2+p.ZHop, len(inModelLifts), len(outModelLifts))
	}

	AssertBrimSupported(t, outG, 2, 1.0)
	AssertCoreCovered(t, outG, 2, 1.0)
	AssertPadWithinFootprint(t, outG, 2, 1.0)
	AssertNonTowerExtrusionsUnchanged(t, inG, outG)
}

func TestSynthetic_ModelZMovesInsideWipeTowerUntouched(t *testing.T) {
	p := baseTransformParams()
	p.FirstTowerLayer = 10
	p.NumTowerLayers = 3
	p.IncludeSecondSpiralLift = true
	p.IncludeModelZHopInsideWT = true
	input, output, inG, outG := runTransformFixture(t, p)
	if bytes.Equal(input, output) {
		t.Fatalf("output was not transformed")
	}
	assertCommonTowerFix(t, p, inG, outG, true)

	dt := p.InitialLayerHeight
	zh := p.ZHop
	for j := 0; j < p.NumTowerLayers; j++ {
		layer := p.FirstTowerLayer + j
		modelZ := p.InitialLayerHeight + float64(layer-1)*p.LayerHeight
		wtZ := float64(j+1) * p.LayerHeight

		inMoves := movesOnLayer(inG, layer)
		outMoves := movesOnLayer(outG, layer)

		// G3 spiral lifts inside WIPE_TOWER_START:
		//   - start-of-toolchange lift is model-space (modelZ + zHop) -> unchanged
		//   - post-Filament return lift is model-space (modelZ + zHop) -> unchanged
		//   - post-wipe tower lift is tower-local (wtZ + zHop) -> +dt
		inG3WT := filterMoves(inMoves, func(m ZMove) bool { return m.Cmd == "G3" && m.InWipeTower })
		if len(inG3WT) != 3 {
			t.Fatalf("layer %d fixture expected 3 G3 moves inside WIPE_TOWER_START, got %d", layer, len(inG3WT))
		}
		outG3WT := filterMoves(outMoves, func(m ZMove) bool { return m.Cmd == "G3" && m.InWipeTower })
		wantG3 := []float64{wtZ + zh + dt, modelZ + zh, modelZ + zh}
		sort.Float64s(wantG3)
		assertValuesNear(t, fmt.Sprintf("layer %d G3 moves inside WIPE_TOWER_START", layer), moveValues(outG3WT), wantG3, 2e-3)

		// Explicitly ensure the model-space lift was not shifted.
		modelLiftVals := moveValues(outG3WT)
		if !hasValue(modelLiftVals, modelZ+zh, 2e-3) {
			t.Errorf("layer %d: model-space G3 Z%.4f inside WIPE_TOWER_START was changed", layer, modelZ+zh)
		}
		if hasValue(modelLiftVals, modelZ+zh+dt, 2e-3) {
			t.Errorf("layer %d: model-space G3 Z%.4f inside WIPE_TOWER_START was wrongly shifted to %.4f", layer, modelZ+zh, modelZ+zh+dt)
		}

		// G2 second spiral lift inside FilamentChangeGCodeStart: tower-local -> +dt.
		inG2 := filterMoves(inMoves, func(m ZMove) bool {
			return m.Cmd == "G2" && m.InFilamentChange
		})
		outG2 := filterMoves(outMoves, func(m ZMove) bool {
			return m.Cmd == "G2" && m.InFilamentChange
		})
		if len(inG2) != 1 || math.Abs(inG2[0].To-(wtZ+2*zh)) > 1e-4 {
			t.Fatalf("layer %d fixture G2 lift = %v, want one at %.4f", layer, inG2, wtZ+2*zh)
		}
		assertValuesNear(t, fmt.Sprintf("layer %d G2 second spiral lift", layer), moveValues(outG2), []float64{wtZ + 2*zh + dt}, 2e-3)

		// G1 clearance move Z = modelZ + 3.0 inside FilamentChange: model-space -> unchanged.
		inClear := filterMoves(inMoves, func(m ZMove) bool {
			return m.Cmd == "G1" && m.InFilamentChange && math.Abs(m.To-(modelZ+3.0)) < 1e-4
		})
		outClear := filterMoves(outMoves, func(m ZMove) bool {
			return m.Cmd == "G1" && m.InFilamentChange && math.Abs(m.To-(modelZ+3.0)) < 1e-4
		})
		if len(inClear) == 0 {
			t.Fatalf("layer %d fixture missing FilamentChange G1 Z%.4f", layer, modelZ+3.0)
		}
		if len(outClear) != len(inClear) {
			t.Errorf("layer %d FilamentChange model clearance Z%.4f count changed: input=%d output=%d", layer, modelZ+3.0, len(inClear), len(outClear))
		}
		wrongClear := filterMoves(outMoves, func(m ZMove) bool {
			return m.Cmd == "G1" && m.InFilamentChange && math.Abs(m.To-(modelZ+3.0+dt)) < 1e-4
		})
		if len(wrongClear) > 0 {
			t.Errorf("layer %d FilamentChange model clearance Z%.4f was wrongly shifted by +%.2f", layer, modelZ+3.0, dt)
		}
	}
}

func TestSynthetic_NonDefaultPrinterAndFilament(t *testing.T) {
	p := DefaultFixtureParams()
	p.InitialExtruder = 1
	p.InitialLayerHeight = 0.28
	p.LayerHeight = 0.16
	p.LineWidth = 0.6
	p.FilamentDiameter = 1.75
	p.FlowRatio = 0.98
	p.RetractLen = 1.2
	p.PreObjectZ = 1.5
	p.ZHop = 0.6
	p.HasBrim = true
	p.FirstTowerLayer = 12
	p.NumTowerLayers = 3
	p.IncludeSecondSpiralLift = true
	p.IncludeModelZHopInsideWT = false

	input, output, inG, outG := runTransformFixture(t, p)
	if bytes.Equal(input, output) {
		t.Fatalf("output was not transformed")
	}
	assertCommonTowerFix(t, p, inG, outG, true)

	// 1. Initial layer height (0.28) and layer height (0.16) inferred.
	expectedE := RoundedRectEPerMM(0.6, 0.28, 1.75, 0.98)
	AssertLayer1BasePad(t, outG, 0.28, expectedE, 0.10)
	outZ := outG.TowerPrintZ()
	wantZ := map[int]float64{
		12: 0.28 + 1*0.16, // 0.44
		13: 0.28 + 2*0.16, // 0.60
		14: 0.28 + 3*0.16, // 0.76
	}
	for l, w := range wantZ {
		if math.Abs(outZ[l]-w) > 2e-3 {
			t.Errorf("non-default tower layer %d Z=%.4f, want %.4f", l, outZ[l], w)
		}
	}

	// 2. Retraction length = 1.2 inferred from Layer 1 and preserved.
	inEv, okIn := inG.FirstObjectID(1)
	outEv, okOut := outG.FirstObjectID(1)
	if !okIn || !okOut {
		t.Fatalf("missing first OBJECT_ID on Layer 1")
	}
	if math.Abs(inEv.PureE-(-1.2)) > 1e-3 {
		t.Errorf("fixture Layer 1 retract state=%.4f, want -1.2", inEv.PureE)
	}
	if math.Abs(outEv.PureE-inEv.PureE) > 1e-3 {
		t.Errorf("retraction balance not preserved: input PureE=%.4f output PureE=%.4f", inEv.PureE, outEv.PureE)
	}

	// 3. preObjectZ = 1.5 inferred from Layer 1 pre-feature lift. The pad must
	// use that travel height (more Z=1.5 moves appear in output) while all pad
	// extrusions stay at initial_layer_print_height = 0.28 (checked above).
	countZ := func(g *GCode, layer int, z float64) int {
		n := 0
		for _, m := range movesOnLayer(g, layer) {
			if math.Abs(m.To-z) < 1e-4 {
				n++
			}
		}
		return n
	}
	if countZ(outG, 1, 1.5) <= countZ(inG, 1, 1.5) {
		t.Errorf("preObjectZ=1.5 was not used by the synthesized base-pad travel (layer 1 Z=1.5 moves input=%d output=%d)",
			countZ(inG, 1, 1.5), countZ(outG, 1, 1.5))
	}

	// 4. zHop = 0.6 inferred: first tower layer G3 spiral lift
	//    orig wtZ (0.16) + zHop (0.6) = 0.76, shifted by +0.28 -> 1.04.
	g3ValsL12 := moveValues(filterMoves(movesOnLayer(outG, 12), func(m ZMove) bool {
		return m.Cmd == "G3" && m.InWipeTower
	}))
	if !hasValue(g3ValsL12, 0.16+0.6+0.28, 2e-3) {
		t.Errorf("layer 12 tower G3 spiral lift not shifted to %.4f (got %v)", 0.16+0.6+0.28, g3ValsL12)
	}
	// Model z-hop lift on layer 12: modelZ = 0.28 + 11*0.16 = 2.04; +0.6 = 2.64.
	outModelLift := filterMoves(movesOnLayer(outG, 12), func(m ZMove) bool {
		return m.Cmd == "G3" && !m.InWipeTower && math.Abs(m.To-(2.04+0.6)) < 1e-4
	})
	if len(outModelLift) == 0 {
		t.Errorf("layer 12 model z-hop G3 Z%.4f was changed", 2.04+0.6)
	}

	// 5. initialExtruder = 1: config arrays are asymmetric; tool must select
	// slot 1 based on T1 before layer 1 (covered by E/mm above), and toolchange
	// comments/sequence must be preserved unchanged.
	assertSubstringCountEqual(t, input, output, "NOZZLE_CHANGE_START OF1 NF0 ON1 NN0")
	assertSubstringCountEqual(t, input, output, "; toolchange #")
}

func assertSubstringCountEqual(t *testing.T, input, output []byte, sub string) {
	t.Helper()
	want := bytes.Count(input, []byte(sub))
	got := bytes.Count(output, []byte(sub))
	if want == 0 {
		t.Errorf("fixture missing expected substring %q", sub)
	}
	if got != want {
		t.Errorf("substring %q count changed: input=%d output=%d", sub, want, got)
	}
}

func TestSynthetic_CRLFLineEndingsPreserved(t *testing.T) {
	p := baseTransformParams()
	p.CRLF = true
	input, output, inG, outG := runTransformFixture(t, p)
	if bytes.Equal(input, output) {
		t.Fatalf("output was not transformed")
	}
	lf := bytes.Count(output, []byte("\n"))
	crlf := bytes.Count(output, []byte("\r\n"))
	cr := bytes.Count(output, []byte("\r"))
	if crlf == 0 {
		t.Fatalf("CRLF fixture output contains no CRLF line endings")
	}
	if lf != crlf {
		t.Errorf("output has %d LF but only %d CRLF (lone LF introduced)", lf, crlf)
	}
	if cr != crlf {
		t.Errorf("output has %d CR but %d CRLF (invalid line endings)", cr, crlf)
	}
	assertCommonTowerFix(t, p, inG, outG, true)
}

// ---------------------------------------------------------------------------
// CLI contract tests
// ---------------------------------------------------------------------------

func TestCLI_InPlaceAndErrorHandling(t *testing.T) {
	p := baseTransformParams()
	input := GenerateFixture(p)
	dir := t.TempDir()

	// Default in-place mode transforms the file.
	inPlace := filepath.Join(dir, "inplace.gcode")
	if err := os.WriteFile(inPlace, input, 0644); err != nil {
		t.Fatalf("write input: %v", err)
	}
	mustRunOK(t, inPlace)
	gotInPlace, err := os.ReadFile(inPlace)
	if err != nil {
		t.Fatalf("read in-place result: %v", err)
	}
	if bytes.Equal(gotInPlace, input) {
		t.Fatalf("in-place mode did not modify transformable file")
	}
	if len(ParseGCode(gotInPlace).Layer1PadSegments()) == 0 {
		t.Fatalf("in-place output has no Layer 1 base pad")
	}

	// -o mode must not touch input and must produce the same deterministic result.
	src := filepath.Join(dir, "src.gcode")
	out := filepath.Join(dir, "out.gcode")
	if err := os.WriteFile(src, input, 0644); err != nil {
		t.Fatalf("write src: %v", err)
	}
	mustRunOK(t, "-o", out, src)
	gotSrc, _ := os.ReadFile(src)
	if !bytes.Equal(gotSrc, input) {
		t.Fatalf("-o mode modified input")
	}
	gotOut, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read -o output: %v", err)
	}
	if !bytes.Equal(gotOut, gotInPlace) {
		t.Fatalf("in-place and -o outputs differ (%d differing bytes)", diffByteCount(gotOut, gotInPlace))
	}

	// Missing input file: non-zero exit, no output file created.
	missing := filepath.Join(dir, "does-not-exist.gcode")
	ghostOut := filepath.Join(dir, "ghost-out.gcode")
	_, stderr, code := runBinary(t, "-o", ghostOut, missing)
	if code == 0 {
		t.Errorf("missing input with -o exited 0, want non-zero")
	}
	if strings.TrimSpace(stderr) == "" {
		t.Errorf("missing input with -o produced no error message on stderr")
	}
	if _, err := os.Stat(ghostOut); !os.IsNotExist(err) {
		t.Errorf("missing input with -o created output file %s", ghostOut)
	}

	// Missing input with an existing sentinel output must not corrupt it.
	sentinel := filepath.Join(dir, "sentinel.out")
	sentinelContent := []byte("do-not-touch-sentinel\n")
	if err := os.WriteFile(sentinel, sentinelContent, 0644); err != nil {
		t.Fatalf("write sentinel: %v", err)
	}
	_, _, code = runBinary(t, "-o", sentinel, missing)
	if code == 0 {
		t.Errorf("missing input with existing -o path exited 0, want non-zero")
	}
	gotSentinel, _ := os.ReadFile(sentinel)
	if !bytes.Equal(gotSentinel, sentinelContent) {
		t.Errorf("missing input corrupted existing -o output file")
	}

	// Missing input without -o: non-zero exit.
	_, _, code = runBinary(t, missing)
	if code == 0 {
		t.Errorf("missing input in-place exited 0, want non-zero")
	}
}
