package flowlang

import "strings"

// FormatSource deterministically formats FlowLang (.api, .flow, .fn) source code.
// It normalizes 2-space indentation, brace spacing, trailing whitespace, and consecutive blank lines
// while preserving // and /// comments and string literals verbatim.
func FormatSource(src string) string {
	normalized := strings.ReplaceAll(src, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	rawLines := strings.Split(normalized, "\n")

	var out []string
	indent := 0
	prevBlank := true

	for _, raw := range rawLines {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			if !prevBlank {
				out = append(out, "")
				prevBlank = true
			}
			continue
		}
		prevBlank = false

		code, comment := splitCodeAndComment(trimmed)
		if code == "" {
			out = append(out, strings.Repeat("  ", indent)+comment)
			continue
		}

		formattedCode := formatCodeBraces(code)
		leadingClose, tailDelta := scanBraceDelta(formattedCode)
		lineIndent := indent - leadingClose
		if lineIndent < 0 {
			lineIndent = 0
		}

		line := strings.Repeat("  ", lineIndent) + formattedCode
		if comment != "" {
			line += " " + comment
		}
		out = append(out, strings.TrimRight(line, " \t"))

		indent = lineIndent + tailDelta
		if indent < 0 {
			indent = 0
		}
	}

	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	if len(out) == 0 {
		return ""
	}
	return strings.Join(out, "\n") + "\n"
}

func splitCodeAndComment(line string) (string, string) {
	var quote byte
	escaped := false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if quote != 0 {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		if ch == '/' && i+1 < len(line) && line[i+1] == '/' {
			code := strings.TrimRight(line[:i], " \t")
			comment := strings.TrimRight(line[i:], " \t")
			return code, comment
		}
	}
	return strings.TrimRight(line, " \t"), ""
}

func formatCodeBraces(code string) string {
	var sb strings.Builder
	var quote byte
	escaped := false

	for i := 0; i < len(code); i++ {
		ch := code[i]
		if quote != 0 {
			sb.WriteByte(ch)
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			sb.WriteByte(ch)
			continue
		}
		if ch == '{' {
			i = writeFormattedOpenBrace(&sb, code, i)
			continue
		}
		if ch == '}' {
			writeFormattedCloseBrace(&sb)
			continue
		}
		sb.WriteByte(ch)
	}
	return strings.TrimRight(sb.String(), " \t")
}

func writeFormattedOpenBrace(sb *strings.Builder, code string, idx int) int {
	cur := strings.TrimRight(sb.String(), " \t")
	sb.Reset()
	sb.WriteString(cur)
	if len(cur) > 0 {
		prev := cur[len(cur)-1]
		if prev != '(' && prev != '[' && prev != '{' && prev != '<' && prev != ',' {
			sb.WriteByte(' ')
		}
	}
	sb.WriteByte('{')

	next := idx + 1
	for next < len(code) && (code[next] == ' ' || code[next] == '\t') {
		next++
	}
	if next >= len(code) {
		return next - 1
	}
	if code[next] == '}' {
		return next - 1
	}
	sb.WriteByte(' ')
	return next - 1
}

func writeFormattedCloseBrace(sb *strings.Builder) {
	cur := strings.TrimRight(sb.String(), " \t")
	sb.Reset()
	sb.WriteString(cur)
	if len(cur) > 0 {
		prev := cur[len(cur)-1]
		if prev != '{' && prev != '(' && prev != '[' {
			sb.WriteByte(' ')
		}
	}
	sb.WriteByte('}')
}

func scanBraceDelta(code string) (int, int) {
	var quote byte
	escaped := false
	leading := true
	leadingClose := 0
	tailDelta := 0

	for i := 0; i < len(code); i++ {
		ch := code[i]
		if quote != 0 {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			leading = false
			quote = ch
			continue
		}
		if leading {
			if ch == ' ' || ch == '\t' {
				continue
			}
			if ch == '}' {
				leadingClose++
				continue
			}
			leading = false
		}
		if ch == '{' {
			tailDelta++
		} else if ch == '}' {
			tailDelta--
		}
	}
	return leadingClose, tailDelta
}
