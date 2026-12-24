package gcode

import (
	"math"
	"strings"
)

func shiftTowerZ(lines []line, layers []layerInfo, blocks []wipeBlock, baseZ, zHop float64) {
	bi := 0
	for _, ly := range layers {
		for bi < len(blocks) && blocks[bi].layer < ly.index {
			bi++
		}
		if bi >= len(blocks) || blocks[bi].layer != ly.index {
			continue
		}
		firstStart := blocks[bi].start
		lastEnd := blocks[bi].end
		for bi < len(blocks) && blocks[bi].layer == ly.index {
			if blocks[bi].end > lastEnd {
				lastEnd = blocks[bi].end
			}
			bi++
		}
		if !ly.hasModelZ {
			continue
		}

		// Bound the pre-tower transition window by scanning backwards from
		// firstStart until the last positive XY extrusion move on this layer
		// (the end of the preceding object feature).
		winStart := findTowerEntryStart(lines, ly.start, firstStart)
		winEnd := lastEnd
		if winEnd >= ly.end {
			winEnd = ly.end - 1
		}
		if winStart > winEnd {
			continue
		}

		wtZ, ok := minZInRange(lines, winStart, winEnd)
		if !ok {
			continue
		}
		inTowerZ := false
		for i := winStart; i <= winEnd; i++ {
			nt, did, nextInTower := shiftZLine(lines[i].text, baseZ, wtZ, ly.modelZ, zHop, inTowerZ)
			if did {
				lines[i].text = nt
			}
			inTowerZ = nextInTower
		}
	}
}

// findTowerEntryStart walks backwards from firstStart-1 to layerStart and stops
// right after the last positive XY extrusion move (the end of the previous
// feature), capturing the exact travel/retract/Z-descent sequence into the tower.
func findTowerEntryStart(lines []line, layerStart, firstStart int) int {
	for i := firstStart - 1; i >= layerStart; i-- {
		m, ok := parseMove(lines[i].text)
		if ok && m.hasE && m.e > 0 && (m.hasX || m.hasY) {
			return i + 1
		}
	}
	return layerStart
}

func minZInRange(lines []line, start, end int) (float64, bool) {
	minZ := math.Inf(1)
	found := false
	for i := start; i <= end && i < len(lines); i++ {
		m, ok := parseMove(lines[i].text)
		if !ok || !m.hasZ {
			continue
		}
		if !found || m.z < minZ {
			minZ = m.z
			found = true
		}
	}
	return minZ, found
}

func shiftZLine(text string, deltaZ, wtZ, modelZ, zHop float64, inTowerZ bool) (string, bool, bool) {
	m, ok := parseMove(text)
	if !ok || !m.hasZ {
		return text, false, inTowerZ
	}

	z := m.z
	upper := wtZ + math.Max(1.0, 2.5*zHop)
	atWtZ := math.Abs(z-wtZ) <= 0.05
	nearModelClearance := z >= modelZ+2.0-0.05
	nearModelZ := math.Abs(z-modelZ) <= 0.05 || math.Abs(z-(modelZ+zHop)) <= 0.05

	shouldShift := false
	nextInTower := inTowerZ
	if atWtZ && wtZ < modelZ-0.05 {
		shouldShift = true
		nextInTower = true
	} else if inTowerZ && !nearModelClearance && z >= wtZ-0.05 && z <= upper {
		// While at tower Z, tower-relative hops (wtZ + zHop, wtZ + 2*zHop)
		// shift even on early layers where wtZ + zHop >= modelZ.
		if m.isArc() || !nearModelZ {
			shouldShift = true
		} else {
			nextInTower = false
		}
	} else if nearModelClearance || nearModelZ || z >= modelZ-0.05 {
		nextInTower = false
	}

	if !shouldShift {
		return text, false, nextInTower
	}
	var b strings.Builder
	b.Grow(len(text) + 8)
	b.WriteString(text[:m.zStart])
	b.WriteByte('Z')
	b.WriteString(fmtNum(z+deltaZ, 4))
	b.WriteString(text[m.zEnd:])
	return b.String(), true, nextInTower
}
