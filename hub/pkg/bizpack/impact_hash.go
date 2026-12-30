package bizpack

import (
	"fmt"
	"strconv"
	"strings"
)

// NormalizeAndHashSlice normalizes CRLF to LF on content, slices the 1-indexed
// inclusive line range in linesSpec (e.g. "42", "42-58", or "" for the full file),
// and computes "sha256:<hex>".
//
// When expectedHash != "", actualHash != expectedHash, linesSpec != "", and
// symbol != "", it searches the full normalized file for a window of the same
// line count containing symbol whose hash matches expectedHash; if found,
// symbolShifted is true so callers can distinguish pure line-offset drift from
// genuine content edits.
func NormalizeAndHashSlice(content []byte, linesSpec string, symbol string, expectedHash string) (actualHash string, symbolShifted bool, err error) {
	norm := strings.ReplaceAll(string(content), "\r\n", "\n")
	if linesSpec == "" {
		return sha256Digest([]byte(norm)), false, nil
	}

	start, end, err := parseLinesSpec(linesSpec)
	if err != nil {
		return "", false, err
	}

	lines := splitNormalizedLines(norm)
	if end > len(lines) {
		return "", false, fmt.Errorf("bizpack: line range %q out of bounds for %d-line content", linesSpec, len(lines))
	}

	actualHash = hashLineWindow(lines, start-1, end-start+1)
	if sym := strings.TrimSpace(symbol); expectedHash != "" && actualHash != expectedHash && sym != "" {
		symbolShifted = detectSymbolShift(lines, end-start+1, sym, expectedHash)
	}
	return actualHash, symbolShifted, nil
}

func parseLinesSpec(spec string) (int, int, error) {
	startRaw, endRaw, hasRange := strings.Cut(spec, "-")
	start, err := parsePositiveLineNum(startRaw, spec)
	if err != nil {
		return 0, 0, err
	}
	if !hasRange {
		return start, start, nil
	}
	end, err := parsePositiveLineNum(endRaw, spec)
	if err != nil {
		return 0, 0, err
	}
	if start > end {
		return 0, 0, fmt.Errorf("bizpack: invalid line range %q: start %d > end %d", spec, start, end)
	}
	return start, end, nil
}

func parsePositiveLineNum(raw, fullSpec string) (int, error) {
	if raw == "" {
		return 0, fmt.Errorf("bizpack: invalid line range %q", fullSpec)
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, fmt.Errorf("bizpack: invalid line number %q in %q", raw, fullSpec)
		}
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("bizpack: line number must be >= 1 in %q", fullSpec)
	}
	return n, nil
}

func splitNormalizedLines(norm string) []string {
	if len(norm) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(norm, "\n"), "\n")
}

func hashLineWindow(lines []string, startIdx, windowLen int) string {
	return sha256Digest([]byte(strings.Join(lines[startIdx:startIdx+windowLen], "\n")))
}

func detectSymbolShift(lines []string, windowLen int, symbol, expectedHash string) bool {
	if windowLen <= 0 || windowLen > len(lines) {
		return false
	}
	leaf := symbolLeafName(symbol)
	checked := make(map[int]struct{})
	tryWindow := func(wStart int) bool {
		if _, seen := checked[wStart]; seen {
			return false
		}
		checked[wStart] = struct{}{}
		return hashLineWindow(lines, wStart, windowLen) == expectedHash
	}

	limit := len(lines) - windowLen
	for i, line := range lines {
		if !lineMatchesSymbol(line, symbol, leaf) {
			continue
		}
		minStart := max(0, i-windowLen+1)
		maxStart := min(i, limit)
		if i <= maxStart && tryWindow(i) {
			return true
		}
		for wStart := minStart; wStart <= maxStart; wStart++ {
			if tryWindow(wStart) {
				return true
			}
		}
	}
	return false
}

func symbolLeafName(symbol string) string {
	leaf := symbol
	for _, sep := range []string{"::", ".", "#"} {
		if idx := strings.LastIndex(leaf, sep); idx >= 0 {
			leaf = leaf[idx+len(sep):]
		}
	}
	leaf = strings.TrimSpace(leaf)
	if leaf == "" || leaf == symbol {
		return ""
	}
	return leaf
}

func lineMatchesSymbol(line, fullSym, leafSym string) bool {
	return containsSymbolToken(line, fullSym) || (leafSym != "" && containsSymbolToken(line, leafSym))
}

func containsSymbolToken(line, token string) bool {
	if token == "" {
		return false
	}
	checkLeft := isASCIIIdentByte(token[0])
	checkRight := isASCIIIdentByte(token[len(token)-1])
	if !checkLeft && !checkRight {
		return strings.Contains(line, token)
	}
	for offset := 0; offset <= len(line)-len(token); {
		rel := strings.Index(line[offset:], token)
		if rel < 0 {
			return false
		}
		pos := offset + rel
		end := pos + len(token)
		leftOK := !checkLeft || pos == 0 || !isASCIIIdentByte(line[pos-1])
		rightOK := !checkRight || end == len(line) || !isASCIIIdentByte(line[end])
		if leftOK && rightOK {
			return true
		}
		offset = pos + 1
	}
	return false
}

func isASCIIIdentByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}
