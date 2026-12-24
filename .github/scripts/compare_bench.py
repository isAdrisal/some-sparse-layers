#!/usr/bin/env python3
"""Parse and compare Go benchmark outputs between main (HEAD) and a PR."""

import re
import statistics
import sys
from collections import defaultdict

BENCH_LINE_RE = re.compile(r"^(Benchmark\S+?)(?:-\d+)?\s+(\d+)\s+(.+)$")
METRIC_RE = re.compile(r"([0-9]+(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?)\s+([^\s]+)")

METRIC_ORDER = ["ns/op", "MB/s", "live-MB", "B/op", "allocs/op"]

METRIC_META = {
    "ns/op": ("Time", "lower", "faster", "slower"),
    "MB/s": ("Throughput", "higher", "faster", "slower"),
    "live-MB": ("Live Heap", "lower", "less", "more"),
    "B/op": ("Memory", "lower", "less", "more"),
    "allocs/op": ("Allocs", "lower", "fewer", "more"),
}


def parse_bench(path: str) -> dict[str, dict[str, list[float]]]:
    data: dict[str, dict[str, list[float]]] = defaultdict(lambda: defaultdict(list))
    with open(path, "r", encoding="utf-8") as f:
        for line in f:
            m = BENCH_LINE_RE.match(line.strip())
            if not m:
                continue
            name = m.group(1)
            rest = m.group(3)
            for val_str, unit in METRIC_RE.findall(rest):
                data[name][unit].append(float(val_str))
    return data


def format_time(ns: float, ref_ns: float) -> str:
    if ref_ns >= 1e9:
        return f"{ns / 1e9:.3f} s/op"
    if ref_ns >= 1e6:
        return f"{ns / 1e6:.2f} ms/op"
    if ref_ns >= 1e3:
        return f"{ns / 1e3:.2f} µs/op"
    return f"{ns:.1f} ns/op"


def format_value(val: float | None, unit: str, ref_val: float | None) -> str:
    if val is None:
        return "—"
    if unit == "ns/op":
        ref = ref_val if ref_val is not None else val
        return format_time(val, ref)
    if unit == "MB/s":
        return f"{val:,.2f} MB/s"
    if unit == "live-MB":
        return f"{val:.3f} live-MB"
    if unit == "B/op":
        return f"{int(round(val)):,} B/op"
    if unit == "allocs/op":
        return f"{int(round(val)):,} allocs/op"
    return f"{val:.3g} {unit}"


def format_comparison(base: float | None, pr: float | None, unit: str) -> str:
    if base is None and pr is not None:
        return "new"
    if base is not None and pr is None:
        return "removed"
    if base is None or pr is None:
        return "—"
    if base == 0 and pr == 0:
        return "1.00x (same)"
    if base == 0 or pr == 0:
        return "—"

    _, direction, better_word, worse_word = METRIC_META.get(
        unit, (unit, "lower", "faster", "slower")
    )

    if direction == "higher":
        if pr >= base:
            ratio, label = pr / base, better_word
        else:
            ratio, label = base / pr, worse_word
    else:
        if pr <= base:
            ratio, label = base / pr, better_word
        else:
            ratio, label = pr / base, worse_word

    if ratio < 1.005:
        return "1.00x (same)"

    text = f"{ratio:.2f}x {label}"
    if ratio >= 1.05:
        return f"**{text}**"
    return text


def main() -> int:
    if len(sys.argv) != 5:
        print(
            "usage: compare_bench.py <base_file> <pr_file> <base_sha> <pr_sha>",
            file=sys.stderr,
        )
        return 1

    base_file, pr_file, base_sha, pr_sha = sys.argv[1:5]
    base_data = parse_bench(base_file)
    pr_data = parse_bench(pr_file)

    # Preserve benchmark order from PR, then append any removed benchmarks from base.
    bench_names = list(pr_data.keys())
    for name in base_data.keys():
        if name not in pr_data:
            bench_names.append(name)

    lines = [
        "<!-- some-sparse-layers-benchmark -->",
        "## Benchmark Results",
        "",
        f"Median of 5 runs on the same runner (`main` `{base_sha[:7]}` vs this PR `{pr_sha[:7]}`):",
        "",
        "| Benchmark | Metric | `main (HEAD)` | `This PR` | Comparison |",
        "| --- | --- | ---: | ---: | ---: |",
    ]

    for name in bench_names:
        base_metrics = base_data.get(name, {})
        pr_metrics = pr_data.get(name, {})

        present_units = set(base_metrics.keys()) | set(pr_metrics.keys())
        ordered_units = [u for u in METRIC_ORDER if u in present_units]
        for u in sorted(present_units):
            if u not in ordered_units:
                ordered_units.append(u)

        for idx, unit in enumerate(ordered_units):
            base_vals = base_metrics.get(unit)
            pr_vals = pr_metrics.get(unit)
            base_med = statistics.median(base_vals) if base_vals else None
            pr_med = statistics.median(pr_vals) if pr_vals else None

            ref_val = base_med if base_med is not None else pr_med
            label = METRIC_META.get(unit, (unit,))[0]
            bench_col = f"`{name}`" if idx == 0 else ""
            base_str = f"`{format_value(base_med, unit, ref_val)}`"
            pr_str = f"`{format_value(pr_med, unit, ref_val)}`"
            comp_str = format_comparison(base_med, pr_med, unit)

            lines.append(
                f"| {bench_col} | {label} | {base_str} | {pr_str} | {comp_str} |"
            )

    with open(base_file, "r", encoding="utf-8") as f:
        raw_base = f.read().strip()
    with open(pr_file, "r", encoding="utf-8") as f:
        raw_pr = f.read().strip()

    lines.extend(
        [
            "",
            "<details>",
            "<summary>Raw benchmark output</summary>",
            "",
            f"### `main (HEAD)` (`{base_sha[:7]}`)",
            "```text",
            raw_base,
            "```",
            "",
            f"### `This PR` (`{pr_sha[:7]}`)",
            "```text",
            raw_pr,
            "```",
            "</details>",
        ]
    )

    print("\n".join(lines))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
