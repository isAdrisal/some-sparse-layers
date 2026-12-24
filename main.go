//go:generate go run build.go

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"some-sparse-layers/internal/gcode"
)

const usage = "usage: some-sparse-layers [-o output.gcode] input.gcode"

var version = "dev"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "some-sparse-layers: "+err.Error())
		os.Exit(1)
	}
}

func run(args []string) error {
	var input, output string
	outputSet := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-o" || a == "--output":
			if i+1 >= len(args) {
				return fmt.Errorf("missing value for %s\n%s", a, usage)
			}
			if outputSet {
				return fmt.Errorf("output specified multiple times\n%s", usage)
			}
			i++
			output = args[i]
			outputSet = true
		case strings.HasPrefix(a, "-o="):
			if outputSet {
				return fmt.Errorf("output specified multiple times\n%s", usage)
			}
			output = strings.TrimPrefix(a, "-o=")
			if output == "" {
				return fmt.Errorf("missing value for -o\n%s", usage)
			}
			outputSet = true
		case strings.HasPrefix(a, "--output="):
			if outputSet {
				return fmt.Errorf("output specified multiple times\n%s", usage)
			}
			output = strings.TrimPrefix(a, "--output=")
			if output == "" {
				return fmt.Errorf("missing value for --output\n%s", usage)
			}
			outputSet = true
		case a == "-v" || a == "--version":
			fmt.Printf("some-sparse-layers %s\n", version)
			return nil
		case a == "-h" || a == "--help":
			fmt.Println(usage)
			return nil
		case strings.HasPrefix(a, "-") && a != "-":
			return fmt.Errorf("unknown option %q\n%s", a, usage)
		default:
			if input != "" {
				return fmt.Errorf("unexpected extra argument %q\n%s", a, usage)
			}
			input = a
		}
	}
	if input == "" {
		return fmt.Errorf("missing input file\n%s", usage)
	}

	info, err := os.Stat(input)
	if err != nil {
		return fmt.Errorf("cannot access input %q: %w", input, err)
	}
	data, err := os.ReadFile(input)
	if err != nil {
		return fmt.Errorf("cannot read input %q: %w", input, err)
	}

	out, changed, err := gcode.Process(data)
	if err != nil {
		return fmt.Errorf("processing %q failed: %w", input, err)
	}
	if !changed {
		out = data
	}

	if !outputSet {
		if !changed {
			return nil
		}
		if err := writeFileAtomic(input, out, info.Mode().Perm()); err != nil {
			return fmt.Errorf("cannot write %q: %w", input, err)
		}
		return nil
	}

	if output == "" {
		return errors.New("empty output path")
	}
	perm := info.Mode().Perm()
	if err := writeFileAtomic(output, out, perm); err != nil {
		return fmt.Errorf("cannot write output %q: %w", output, err)
	}
	return nil
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".some-sparse-layers-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	remove := true
	defer func() {
		if remove {
			os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	remove = false
	return nil
}
