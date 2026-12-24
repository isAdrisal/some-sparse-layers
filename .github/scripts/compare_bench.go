//go:build ignore

// compare_bench parses and compares Go benchmark outputs between main (HEAD) and a PR.
package main

import (
	"bufio"
	"fmt"
	"math"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var (
	benchLineRe = regexp.MustCompile(`^(Benchmark\S+?)(?:-\d+)?\s+(\d+)\s+(.+)$`)
	metricRe    = regexp.MustCompile(`([0-9]+(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?)\s+([^\s]+)`)
)

type metricMeta struct {
	label      string
	direction  string // "lower" or "higher"
	betterWord string
	worseWord  string
}

var metricOrder = []string{"ns/op", "MB/s", "live-MB", "B/op", "allocs/op"}

var metricMetaMap = map[string]metricMeta{
	"ns/op":     {label: "Time", direction: "lower", betterWord: "faster", worseWord: "slower"},
	"MB/s":      {label: "Throughput", direction: "higher", betterWord: "faster", worseWord: "slower"},
	"live-MB":   {label: "Live Heap", direction: "lower", betterWord: "less", worseWord: "more"},
	"B/op":      {label: "Memory", direction: "lower", betterWord: "less", worseWord: "more"},
	"allocs/op": {label: "Allocs", direction: "lower", betterWord: "fewer", worseWord: "more"},
}

type benchData struct {
	order   []string
	metrics map[string]map[string][]float64
}

func parseBench(path string) (*benchData, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	bd := &benchData{
		metrics: make(map[string]map[string][]float64),
	}
	seen := make(map[string]bool)

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		m := benchLineRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		name := m[1]
		rest := m[3]
		if !seen[name] {
			seen[name] = true
			bd.order = append(bd.order, name)
			bd.metrics[name] = make(map[string][]float64)
		}
		for _, mm := range metricRe.FindAllStringSubmatch(rest, -1) {
			val, err := strconv.ParseFloat(mm[1], 64)
			if err != nil {
				continue
			}
			unit := mm[2]
			bd.metrics[name][unit] = append(bd.metrics[name][unit], val)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return bd, nil
}

func median(vals []float64) (float64, bool) {
	if len(vals) == 0 {
		return 0, false
	}
	cp := make([]float64, len(vals))
	copy(cp, vals)
	sort.Float64s(cp)
	mid := len(cp) / 2
	if len(cp)%2 == 1 {
		return cp[mid], true
	}
	return (cp[mid-1] + cp[mid]) / 2, true
}

func formatIntCommas(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	s := strconv.FormatInt(n, 10)
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	rem := len(s) % 3
	if rem > 0 {
		b.WriteString(s[:rem])
		if len(s) > rem {
			b.WriteByte(',')
		}
	}
	for i := rem; i < len(s); i += 3 {
		b.WriteString(s[i : i+3])
		if i+3 < len(s) {
			b.WriteByte(',')
		}
	}
	return b.String()
}

func formatFloatCommas(v float64, decimals int) string {
	formatted := fmt.Sprintf("%.*f", decimals, v)
	parts := strings.SplitN(formatted, ".", 2)
	intVal, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return formatted
	}
	if len(parts) == 2 {
		return formatIntCommas(intVal) + "." + parts[1]
	}
	return formatIntCommas(intVal)
}

func formatTime(ns, refNS float64) string {
	switch {
	case refNS >= 1e9:
		return fmt.Sprintf("%.3f s/op", ns/1e9)
	case refNS >= 1e6:
		return fmt.Sprintf("%.2f ms/op", ns/1e6)
	case refNS >= 1e3:
		return fmt.Sprintf("%.2f µs/op", ns/1e3)
	default:
		return fmt.Sprintf("%.1f ns/op", ns)
	}
}

func formatValue(val float64, ok bool, unit string, refVal float64, refOK bool) string {
	if !ok {
		return "—"
	}
	switch unit {
	case "ns/op":
		ref := val
		if refOK {
			ref = refVal
		}
		return formatTime(val, ref)
	case "MB/s":
		return formatFloatCommas(val, 2) + " MB/s"
	case "live-MB":
		return fmt.Sprintf("%.3f live-MB", val)
	case "B/op":
		return formatIntCommas(int64(math.Round(val))) + " B/op"
	case "allocs/op":
		return formatIntCommas(int64(math.Round(val))) + " allocs/op"
	default:
		return fmt.Sprintf("%.3g %s", val, unit)
	}
}

func formatComparison(base float64, baseOK bool, pr float64, prOK bool, unit string) string {
	if !baseOK && prOK {
		return "new"
	}
	if baseOK && !prOK {
		return "removed"
	}
	if !baseOK || !prOK {
		return "—"
	}
	if base == 0 && pr == 0 {
		return "1.00x (same)"
	}
	if base == 0 || pr == 0 {
		return "—"
	}

	meta, ok := metricMetaMap[unit]
	if !ok {
		meta = metricMeta{label: unit, direction: "lower", betterWord: "faster", worseWord: "slower"}
	}

	var ratio float64
	var label string
	if meta.direction == "higher" {
		if pr >= base {
			ratio, label = pr/base, meta.betterWord
		} else {
			ratio, label = base/pr, meta.worseWord
		}
	} else {
		if pr <= base {
			ratio, label = base/pr, meta.betterWord
		} else {
			ratio, label = pr/base, meta.worseWord
		}
	}

	if ratio < 1.005 {
		return "1.00x (same)"
	}
	text := fmt.Sprintf("%.2fx %s", ratio, label)
	if ratio >= 1.05 {
		return "**" + text + "**"
	}
	return text
}

func shortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

func main() {
	if len(os.Args) != 5 {
		fmt.Fprintln(os.Stderr, "usage: compare_bench <base_file> <pr_file> <base_sha> <pr_sha>")
		os.Exit(1)
	}

	baseFile, prFile, baseSHA, prSHA := os.Args[1], os.Args[2], os.Args[3], os.Args[4]

	baseData, err := parseBench(baseFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to parse base benchmarks: %v\n", err)
		os.Exit(1)
	}
	prData, err := parseBench(prFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to parse PR benchmarks: %v\n", err)
		os.Exit(1)
	}

	// Preserve benchmark order from PR, then append any removed benchmarks from base.
	var benchNames []string
	seen := make(map[string]bool)
	for _, name := range prData.order {
		seen[name] = true
		benchNames = append(benchNames, name)
	}
	for _, name := range baseData.order {
		if !seen[name] {
			benchNames = append(benchNames, name)
		}
	}

	var lines []string
	lines = append(lines,
		"<!-- some-sparse-layers-benchmark -->",
		"## Benchmark Results",
		"",
		fmt.Sprintf("Median of 5 runs on the same runner (`main` `%s` vs this PR `%s`):", shortSHA(baseSHA), shortSHA(prSHA)),
		"",
		"| Benchmark | Metric | `main (HEAD)` | `This PR` | Comparison |",
		"| --- | --- | ---: | ---: | ---: |",
	)

	for _, name := range benchNames {
		baseMetrics := baseData.metrics[name]
		prMetrics := prData.metrics[name]

		present := make(map[string]bool)
		for u := range baseMetrics {
			present[u] = true
		}
		for u := range prMetrics {
			present[u] = true
		}

		var orderedUnits []string
		inOrdered := make(map[string]bool)
		for _, u := range metricOrder {
			if present[u] {
				orderedUnits = append(orderedUnits, u)
				inOrdered[u] = true
			}
		}
		var extras []string
		for u := range present {
			if !inOrdered[u] {
				extras = append(extras, u)
			}
		}
		sort.Strings(extras)
		orderedUnits = append(orderedUnits, extras...)

		for idx, unit := range orderedUnits {
			baseMed, baseOK := median(baseMetrics[unit])
			prMed, prOK := median(prMetrics[unit])

			refVal, refOK := baseMed, baseOK
			if !refOK {
				refVal, refOK = prMed, prOK
			}

			label := unit
			if meta, ok := metricMetaMap[unit]; ok {
				label = meta.label
			}
			benchCol := ""
			if idx == 0 {
				benchCol = "`" + name + "`"
			}
			baseStr := "`" + formatValue(baseMed, baseOK, unit, refVal, refOK) + "`"
			prStr := "`" + formatValue(prMed, prOK, unit, refVal, refOK) + "`"
			compStr := formatComparison(baseMed, baseOK, prMed, prOK, unit)

			lines = append(lines, fmt.Sprintf("| %s | %s | %s | %s | %s |", benchCol, label, baseStr, prStr, compStr))
		}
	}

	rawBaseBytes, err := os.ReadFile(baseFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to read base file: %v\n", err)
		os.Exit(1)
	}
	rawPRBytes, err := os.ReadFile(prFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to read PR file: %v\n", err)
		os.Exit(1)
	}

	lines = append(lines,
		"",
		"<details>",
		"<summary>Raw benchmark output</summary>",
		"",
		fmt.Sprintf("### `main (HEAD)` (`%s`)", shortSHA(baseSHA)),
		"```text",
		strings.TrimSpace(string(rawBaseBytes)),
		"```",
		"",
		fmt.Sprintf("### `This PR` (`%s`)", shortSHA(prSHA)),
		"```text",
		strings.TrimSpace(string(rawPRBytes)),
		"```",
		"</details>",
	)

	fmt.Println(strings.Join(lines, "\n"))
}
