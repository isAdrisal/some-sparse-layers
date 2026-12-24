//go:build ignore

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

type target struct {
	goos    string
	goarch  string
	output  string
	ldflags string
}

func main() {
	outDir := "bin"
	if err := os.MkdirAll(outDir, 0755); err != nil {
		fmt.Fprintf(os.Stderr, "failed to create %s: %v\n", outDir, err)
		os.Exit(1)
	}

	version := os.Getenv("VERSION")
	if version == "" {
		version = "dev"
	}
	baseLDFlags := fmt.Sprintf("-s -w -X main.version=%s", version)

	targets := []target{
		{goos: "linux", goarch: "amd64", output: filepath.Join(outDir, "some-sparse-layers-linux-x86_64"), ldflags: baseLDFlags},
		{goos: "linux", goarch: "arm64", output: filepath.Join(outDir, "some-sparse-layers-linux-arm64"), ldflags: baseLDFlags},
		{goos: "darwin", goarch: "amd64", output: filepath.Join(outDir, "some-sparse-layers-macos-x86_64"), ldflags: baseLDFlags},
		{goos: "darwin", goarch: "arm64", output: filepath.Join(outDir, "some-sparse-layers-macos-arm64"), ldflags: baseLDFlags},
		{goos: "windows", goarch: "amd64", output: filepath.Join(outDir, "some-sparse-layers-windows-x86_64.exe"), ldflags: baseLDFlags + " -H=windowsgui"},
		{goos: "windows", goarch: "arm64", output: filepath.Join(outDir, "some-sparse-layers-windows-arm64.exe"), ldflags: baseLDFlags + " -H=windowsgui"},
	}

	for _, t := range targets {
		fmt.Printf("building %s (%s/%s, version %s)...\n", t.output, t.goos, t.goarch, version)
		args := []string{"build"}
		if t.ldflags != "" {
			args = append(args, "-ldflags="+t.ldflags)
		}
		args = append(args, "-o", t.output, ".")
		cmd := exec.Command("go", args...)
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+t.goos, "GOARCH="+t.goarch)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			fmt.Fprintf(os.Stderr, "build failed for %s/%s: %v\n", t.goos, t.goarch, err)
			os.Exit(1)
		}
	}
}
