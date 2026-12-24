# some-sparse-layers

A zero-dependency Bambu Studio post-processing tool that fixes prime tower bed adhesion when **No Sparse Layers** (`wipe_tower_no_sparse_layers = 1`) is enabled.

## What it does

When **No Sparse Layers** is enabled on a multi-color/multi-material print whose first filament change happens above Layer 1, Bambu Studio skips the prime tower on Layer 1 and later prints the tower's first layer at normal layer height (e.g. `0.12 mm`) with part cooling already running — causing poor bed adhesion and knocked-over prime towers.

`some-sparse-layers` fixes this automatically with zero extra configuration:

- **Synthesizes a Layer 1 prime tower base pad + brim** at `initial_layer_print_height` with the part cooling fan off (`M106 S0`), matching the tower's footprint, rotation, rib brim, line width, speeds, accelerations, and rounded-rectangle extrusion math inferred directly from the G-code.
- **Shifts all original prime-tower Z moves** (including `G2`/`G3` spiral lifts) up by `+initial_layer_print_height`, while leaving all model extrusions and model-space Z moves untouched.
- **Safe to leave enabled everywhere**: if `enable_prime_tower != 1`, `wipe_tower_no_sparse_layers != 1`, there are no prime-tower blocks, or Layer 1 already has a prime tower, it exits `0` as a byte-for-byte no-op (and is idempotent if run twice).

## Go commands

Requires Go 1.26+. Run from the repository root:

```bash
# Build both Linux (bin/some-sparse-layers) and Windows (bin/some-sparse-layers.exe) binaries
go generate

# Build only for the current OS
go build -o bin/ .

# Run the full black-box contract & physical-invariant test suite
go test ./...

# Run the contract test suite against an alternative binary / rewrite
SOME_SPARSE_LAYERS_BIN=/path/to/binary go test -v ./tests/...

# Run performance & memory benchmarks (latency, MB/s, live heap, B/op, allocs/op)
go test -bench=. -benchmem -count=5 ./internal/gcode

# Capture a memory profile for peak heap / allocation inspection
go test -bench=BenchmarkProcess_RealNoSparse -benchmem -memprofile=mem.out ./internal/gcode
go tool pprof -top mem.out
```

## CLI usage

```bash
# Modify a G-code file atomically in place (how Bambu Studio invokes it)
./bin/some-sparse-layers input.gcode

# Write to a separate output file without modifying input
./bin/some-sparse-layers -o output.gcode input.gcode
```

### Bambu Studio setup

In **Prepare → Process (Advanced) → Others → Post-processing Scripts**, add the full path to the executable on its own line:

- **Linux**: `/path/to/some-sparse-layers`
- **Windows**: `C:\path\to\some-sparse-layers.exe` (or `\\wsl.localhost\<distro>\...\some-sparse-layers.exe`)

## Repository layout

```text
.
├── main.go              # CLI entrypoint (in-place atomic write, -o flag, //go:generate hook)
├── build.go             # Cross-platform build helper invoked by `go generate`
├── go.mod               # Module definition (Go 1.26, zero external dependencies)
├── internal/
│   └── gcode/           # G-code parser, config/geometry inference, pad synthesis, Z-shifter, unit tests & benchmarks
├── tests/
│   ├── simulator.go     # Modal-state G-code simulator & physical-invariant assertions
│   ├── fixtures.go      # Synthetic Bambu Studio G-code generator for edge cases
│   └── contract_test.go # Black-box contract test suite (driven via SOME_SPARSE_LAYERS_BIN)
└── testdata/            # Real Bambu Studio reference fixtures (default & no_sparse_layers)
    └── prime-tower-test/
```
