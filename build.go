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

	targets := []target{
		{goos: "linux", goarch: "amd64", output: filepath.Join(outDir, "some-sparse-layers")},
		{goos: "windows", goarch: "amd64", output: filepath.Join(outDir, "some-sparse-layers.exe"), ldflags: "-H=windowsgui"},
	}

	for _, t := range targets {
		fmt.Printf("building %s (%s/%s)...\n", t.output, t.goos, t.goarch)
		args := []string{"build"}
		if t.ldflags != "" {
			args = append(args, "-ldflags="+t.ldflags)
		}
		args = append(args, "-o", t.output, ".")
		cmd := exec.Command("go", args...)
		cmd.Env = append(os.Environ(), "GOOS="+t.goos, "GOARCH="+t.goarch)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			fmt.Fprintf(os.Stderr, "build failed for %s/%s: %v\n", t.goos, t.goarch, err)
			os.Exit(1)
		}
	}
}
