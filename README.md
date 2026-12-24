# some-sparse-layers

A zero-dependency Bambu Studio post-processing tool that fixes prime tower bed adhesion when **No Sparse Layers** (`wipe_tower_no_sparse_layers = 1`) is enabled.

## What it does

When **No Sparse Layers** is enabled on a multi-color/multi-material print whose first filament change happens above Layer 1, Bambu Studio skips the prime tower on Layer 1 and later prints the tower's first layer at normal layer height (e.g. `0.12 mm`) with part cooling already running — causing poor bed adhesion and knocked-over prime towers.

`some-sparse-layers` fixes this automatically with zero extra configuration:

- **Synthesizes a Layer 1 prime tower base pad + brim** at `initial_layer_print_height` with the part cooling fan off (`M106 S0`), matching the tower's footprint, rotation, rib brim, line width, speeds, accelerations, and rounded-rectangle extrusion math inferred directly from the G-code.
- **Shifts all original prime-tower Z moves** (including `G2`/`G3` spiral lifts) up by `+initial_layer_print_height`, while leaving all model extrusions and model-space Z moves untouched.
- **Safe to leave enabled everywhere**: if `enable_prime_tower != 1`, `wipe_tower_no_sparse_layers != 1`, there are no prime-tower blocks, or Layer 1 already has a prime tower, it exits `0` as a byte-for-byte no-op (and is idempotent if run twice).

## Download & Bambu Studio setup

You don't need to install Go or build anything yourself — pre-built executables are available on the [Releases page](https://github.com/isAdrisal/some-sparse-layers/releases/latest).

### 1. Download the file for your computer

Go to the [latest release](https://github.com/isAdrisal/some-sparse-layers/releases/latest), expand **Assets**, and download the file that matches your computer:

| Operating System | Computer / Processor Type | File to download |
| --- | --- | --- |
| **Windows** | Most PCs (Intel / AMD 64-bit) | `some-sparse-layers-windows-x86_64.exe` |
| **Windows** | ARM PCs (e.g. Surface / Snapdragon) | `some-sparse-layers-windows-arm64.exe` |
| **macOS** | Apple Silicon (M1 / M2 / M3 / M4) | `some-sparse-layers-macos-arm64` |
| **macOS** | Older Intel Mac | `some-sparse-layers-macos-x86_64` |
| **Linux** | Standard 64-bit PC (Intel / AMD) | `some-sparse-layers-linux-x86_64` |
| **Linux** | ARM64 (e.g. Raspberry Pi 64-bit) | `some-sparse-layers-linux-arm64` |

Move the downloaded file to a permanent folder so it won't accidentally get cleaned out of your Downloads folder. A simple path with **no spaces** works best (for example, `C:\Tools\some-sparse-layers-windows-x86_64.exe` on Windows, or `/Users/<you>/tools/some-sparse-layers-macos-arm64` on macOS).

### 2. Allow the file to run

- **Windows**: Usually ready to use right away. If Windows blocks the downloaded file, right-click it → **Properties** → check **Unblock** at the bottom → click **Apply**.
- **macOS**: Open **Terminal** and run these two commands (replacing the path with where you saved the file) so macOS lets Bambu Studio run it:
  ```bash
  chmod +x /path/to/some-sparse-layers-macos-arm64
  xattr -d com.apple.quarantine /path/to/some-sparse-layers-macos-arm64
  ```
- **Linux**: Make the file executable by running `chmod +x /path/to/some-sparse-layers-linux-x86_64` (or right-click the file → **Properties** → **Allow executing file as program**).

### 3. Add it to Bambu Studio

1. Open Bambu Studio and go to the **Prepare** tab.
2. In the **Process** settings panel on the left, make sure the **Advanced** toggle is turned **on**.
3. Open the **Others** tab and scroll down to **Post-processing Scripts**.
4. Paste the full path to the downloaded file on its own line:
   - **Windows**: `C:\Tools\some-sparse-layers-windows-x86_64.exe` (or `\\wsl.localhost\<distro>\...\some-sparse-layers-windows-x86_64.exe`)
   - **macOS**: `/Users/<your-username>/tools/some-sparse-layers-macos-arm64`
   - **Linux**: `/home/<your-username>/tools/some-sparse-layers-linux-x86_64`
5. Save your Process preset if you'd like to keep this enabled for future prints.

That's it! When you slice a plate, Bambu Studio will automatically run `some-sparse-layers` on the generated G-code. Because it is a no-op whenever **Prime Tower** or **No Sparse Layers** isn't active (or when Layer 1 already has a prime tower), it's safe to leave enabled in your default presets.

## Building from source (Go commands)

Requires Go 1.26+. Run from the repository root:

```bash
# Build all release binaries (Windows, macOS, Linux on x86_64 & arm64) into bin/
go generate

# Build only for the current OS into bin/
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

# Print the embedded version
./bin/some-sparse-layers --version
```

## Repository layout

```text
.
├── .github/workflows/
│   └── release.yml      # GitHub Actions workflow to build & attach release binaries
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
