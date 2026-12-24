package gcode

import (
	"bytes"
	"math"
	"strconv"
	"strings"
)

// moveCmd is a zero-allocation parsed representation of a G0/G1/G2/G3 move.
type moveCmd struct {
	cmdNum                       int // 0..3
	hasX, hasY, hasZ, hasE, hasF bool
	x, y, z, e, f                float64
	zStart, zEnd                 int // byte range of Z word in the source line
}

func (m moveCmd) isArc() bool {
	return m.cmdNum == 2 || m.cmdNum == 3
}

func splitLines(data []byte) ([]line, string) {
	s := string(data)
	defaultEOL := "\n"
	if idx := strings.IndexByte(s, '\n'); idx > 0 && s[idx-1] == '\r' {
		defaultEOL = "\r\n"
	}
	lines := make([]line, 0, bytes.Count(data, []byte{'\n'})+1)
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			text := s[start:i]
			eol := "\n"
			if len(text) > 0 && text[len(text)-1] == '\r' {
				text = text[:len(text)-1]
				eol = "\r\n"
			}
			lines = append(lines, line{text: text, eol: eol})
			start = i + 1
		}
	}
	if start < len(s) {
		lines = append(lines, line{text: s[start:], eol: ""})
	}
	return lines, defaultEOL
}

func joinLines(lines []line) []byte {
	total := 0
	for _, l := range lines {
		total += len(l.text) + len(l.eol)
	}
	out := make([]byte, 0, total)
	for _, l := range lines {
		out = append(out, l.text...)
		out = append(out, l.eol...)
	}
	return out
}

func parseConfigBytes(data []byte) config {
	vals := make(map[string]string)
	pos := 0
	for pos < len(data) {
		idx := bytes.Index(data[pos:], markerCfgStart)
		if idx < 0 {
			break
		}
		abs := pos + idx
		lineStart := bytes.LastIndexByte(data[:abs], '\n') + 1
		lineEnd := bytes.IndexByte(data[abs:], '\n')
		if lineEnd < 0 {
			break
		}
		lineEnd += abs
		if !bytes.Equal(bytes.TrimSpace(data[lineStart:lineEnd]), markerCfgStart) {
			pos = lineEnd + 1
			continue
		}

		cur := lineEnd + 1
		for cur < len(data) {
			nl := bytes.IndexByte(data[cur:], '\n')
			var raw []byte
			var next int
			if nl < 0 {
				raw = data[cur:]
				next = len(data)
			} else {
				raw = data[cur : cur+nl]
				next = cur + nl + 1
			}
			t := bytes.TrimSpace(raw)
			if bytes.Equal(t, markerCfgEnd) {
				cur = next
				break
			}
			if len(t) > 0 && t[0] == ';' {
				body := bytes.TrimSpace(t[1:])
				if eq := bytes.IndexByte(body, '='); eq > 0 {
					k := string(bytes.TrimSpace(body[:eq]))
					v := string(bytes.TrimSpace(body[eq+1:]))
					if k != "" {
						vals[k] = v
					}
				}
			}
			cur = next
		}
		pos = cur
	}
	return config{vals: vals}
}

func (c config) raw(key string, idx int) (string, bool) {
	v, ok := c.vals[key]
	if !ok {
		return "", false
	}
	parts := strings.Split(v, ",")
	if idx >= 0 && idx < len(parts) {
		if t := strings.TrimSpace(parts[idx]); t != "" {
			return t, true
		}
	}
	if len(parts) > 0 {
		if t := strings.TrimSpace(parts[0]); t != "" {
			return t, true
		}
	}
	return "", false
}

func (c config) isOne(key string, idx int) bool {
	s, ok := c.raw(key, idx)
	return ok && strings.TrimSpace(s) == "1"
}

func (c config) floatVal(key string, idx int, def float64) float64 {
	s, ok := c.raw(key, idx)
	if !ok {
		return def
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return def
	}
	return v
}

func parseCommentFloat(trimmed, prefix string) (float64, bool) {
	if !strings.HasPrefix(trimmed, prefix) {
		return 0, false
	}
	rest := strings.TrimSpace(trimmed[len(prefix):])
	if rest == "" {
		return 0, false
	}
	end := strings.IndexAny(rest, " \t\r")
	if end >= 0 {
		rest = rest[:end]
	}
	v, err := strconv.ParseFloat(rest, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func isSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r'
}

// parseMove parses a G0/G1/G2/G3 command line without heap allocations.
func parseMove(text string) (moveCmd, bool) {
	limit := strings.IndexByte(text, ';')
	if limit < 0 {
		limit = len(text)
	}
	i := 0
	for i < limit && isSpace(text[i]) {
		i++
	}
	if i >= limit {
		return moveCmd{}, false
	}
	cmdStart := i
	for i < limit && !isSpace(text[i]) {
		i++
	}
	cmd := text[cmdStart:i]
	if len(cmd) < 2 || (cmd[0] != 'G' && cmd[0] != 'g') {
		return moveCmd{}, false
	}
	cmdNum := 0
	for k := 1; k < len(cmd); k++ {
		if cmd[k] < '0' || cmd[k] > '9' {
			return moveCmd{}, false
		}
		cmdNum = cmdNum*10 + int(cmd[k]-'0')
		if cmdNum > 3 {
			return moveCmd{}, false
		}
	}

	m := moveCmd{cmdNum: cmdNum}
	for i < limit {
		for i < limit && isSpace(text[i]) {
			i++
		}
		if i >= limit {
			break
		}
		tokStart := i
		for i < limit && !isSpace(text[i]) {
			i++
		}
		tok := text[tokStart:i]
		if len(tok) < 2 {
			continue
		}
		c := tok[0]
		if c >= 'a' && c <= 'z' {
			c -= 32
		}
		switch c {
		case 'X', 'Y', 'Z', 'E', 'F':
		default:
			continue
		}
		v, err := strconv.ParseFloat(tok[1:], 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		switch c {
		case 'X':
			m.x, m.hasX = v, true
		case 'Y':
			m.y, m.hasY = v, true
		case 'Z':
			m.z, m.hasZ = v, true
			m.zStart, m.zEnd = tokStart, i
		case 'E':
			m.e, m.hasE = v, true
		case 'F':
			m.f, m.hasF = v, true
		}
	}
	return m, true
}

func isToolchangeString(text string) bool {
	limit := strings.IndexByte(text, ';')
	if limit < 0 {
		limit = len(text)
	}
	i := 0
	for i < limit && isSpace(text[i]) {
		i++
	}
	start := i
	for i < limit && !isSpace(text[i]) {
		i++
	}
	tok := text[start:i]
	if len(tok) < 2 || (tok[0] != 'T' && tok[0] != 't') {
		return false
	}
	for k := 1; k < len(tok); k++ {
		if tok[k] < '0' || tok[k] > '9' {
			return false
		}
	}
	return true
}

func parseToolchangeBytes(trimmed []byte) (int, bool) {
	limit := bytes.IndexByte(trimmed, ';')
	if limit >= 0 {
		trimmed = trimmed[:limit]
	}
	end := 0
	for end < len(trimmed) && !isSpace(trimmed[end]) {
		end++
	}
	tok := trimmed[:end]
	if len(tok) < 2 || (tok[0] != 'T' && tok[0] != 't') {
		return 0, false
	}
	n := 0
	for k := 1; k < len(tok); k++ {
		if tok[k] < '0' || tok[k] > '9' {
			return 0, false
		}
		n = n*10 + int(tok[k]-'0')
	}
	return n, true
}

func isExtruderModeBytes(trimmed []byte, digit byte) bool {
	limit := bytes.IndexByte(trimmed, ';')
	if limit >= 0 {
		trimmed = trimmed[:limit]
	}
	end := 0
	for end < len(trimmed) && !isSpace(trimmed[end]) {
		end++
	}
	tok := trimmed[:end]
	return len(tok) == 3 && (tok[0] == 'M' || tok[0] == 'm') && tok[1] == '8' && tok[2] == digit
}

func isExtruderModeString(text string, digit byte) bool {
	limit := strings.IndexByte(text, ';')
	if limit < 0 {
		limit = len(text)
	}
	i := 0
	for i < limit && isSpace(text[i]) {
		i++
	}
	start := i
	for i < limit && !isSpace(text[i]) {
		i++
	}
	tok := text[start:i]
	return len(tok) == 3 && (tok[0] == 'M' || tok[0] == 'm') && tok[1] == '8' && tok[2] == digit
}

func roundTo(v float64, places int) float64 {
	p := math.Pow10(places)
	r := math.Round(v*p) / p
	if r == 0 {
		return 0
	}
	return r
}

func fmtNum(v float64, places int) string {
	r := roundTo(v, places)
	return strconv.FormatFloat(r, 'f', -1, 64)
}
