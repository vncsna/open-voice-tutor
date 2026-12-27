// Package envfile reads simple .env files without external dependencies. It
// supports comments, blank lines, an optional "export " prefix, single- and
// double-quoted values, and common backslash escapes in double quotes.
package envfile

import (
	"fmt"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Load reads path and returns its key/value pairs. A missing file returns an
// error for which errors.Is(err, os.ErrNotExist) is true.
func Load(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	values, err := Parse(string(data))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return values, nil
}

// Parse parses .env content into a map. Later assignments to the same key win.
// Values are literal: no shell or ${VAR} expansion is performed.
func Parse(content string) (map[string]string, error) {
	content = strings.TrimPrefix(content, "\ufeff")
	values := make(map[string]string)

	lines := strings.Split(content, "\n")
	for i, original := range lines {
		lineNo := i + 1
		line := strings.TrimRight(original, "\r")
		trimmed := strings.TrimLeftFunc(line, unicode.IsSpace)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		trimmed = stripExportPrefix(trimmed)

		eq := strings.IndexByte(trimmed, '=')
		if eq < 0 {
			return nil, fmt.Errorf("line %d: expected KEY=VALUE", lineNo)
		}
		key := strings.TrimSpace(trimmed[:eq])
		if !validKey(key) {
			return nil, fmt.Errorf("line %d: invalid variable name", lineNo)
		}
		value, err := parseValue(trimmed[eq+1:])
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", lineNo, err)
		}
		values[key] = value
	}
	return values, nil
}

func stripExportPrefix(line string) string {
	const prefix = "export"
	if !strings.HasPrefix(line, prefix) || len(line) == len(prefix) {
		return line
	}
	r, _ := utf8.DecodeRuneInString(line[len(prefix):])
	if !unicode.IsSpace(r) {
		return line
	}
	return strings.TrimLeftFunc(line[len(prefix):], unicode.IsSpace)
}

func validKey(key string) bool {
	if key == "" {
		return false
	}
	for i, r := range key {
		switch {
		case r == '_':
		case r >= 'A' && r <= 'Z':
		case r >= 'a' && r <= 'z':
		case i > 0 && r >= '0' && r <= '9':
		default:
			return false
		}
	}
	return true
}

func parseValue(raw string) (string, error) {
	value := strings.TrimLeftFunc(raw, unicode.IsSpace)
	if value == "" {
		return "", nil
	}
	switch value[0] {
	case '\'':
		return parseQuoted(value, '\'', false)
	case '"':
		return parseQuoted(value, '"', true)
	default:
		return parseUnquoted(raw), nil
	}
}

// parseUnquoted strips an inline comment only when # is preceded by whitespace
// (or is the first non-space character on the line), so secrets containing #
// are preserved.
func parseUnquoted(raw string) string {
	cut := -1
	for i, r := range raw {
		if r != '#' || i == 0 {
			continue
		}
		prev, _ := utf8.DecodeLastRuneInString(raw[:i])
		if unicode.IsSpace(prev) {
			cut = i
			break
		}
	}
	if cut >= 0 {
		raw = raw[:cut]
	}
	return strings.TrimSpace(raw)
}

func parseQuoted(s string, quote byte, escapes bool) (string, error) {
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		c := s[i]
		if c == quote {
			rest := strings.TrimSpace(s[i+1:])
			if rest != "" && !strings.HasPrefix(rest, "#") {
				return "", fmt.Errorf("unexpected characters after closing %c", quote)
			}
			return b.String(), nil
		}
		if escapes && c == '\\' {
			if i+1 >= len(s) {
				return "", fmt.Errorf("unterminated double-quoted value")
			}
			i++
			switch s[i] {
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case '"':
				b.WriteByte('"')
			case '\\':
				b.WriteByte('\\')
			default:
				// Preserve unknown escapes verbatim (e.g. regexes or paths).
				b.WriteByte('\\')
				b.WriteByte(s[i])
			}
			continue
		}
		b.WriteByte(c)
	}
	return "", fmt.Errorf("unterminated %c-quoted value", quote)
}
