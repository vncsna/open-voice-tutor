package envfile

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseBasicAndQuotedValues(t *testing.T) {
	content := "\ufeff# comment\n" +
		"\n" +
		"OPENROUTER_API_KEY=sk-or-plain-key\n" +
		"export VOICE_TUTOR_MODEL=qwen/qwen4-35b-a3b\n" +
		"  export   VOICE_TUTOR_REASONING_EFFORT = low  \n" +
		"SINGLE='value with spaces # not a comment = ok'\n" +
		"DOUBLE=\"line1\\nline2\\t\\\"quoted\\\" \\\\ end\"\n" +
		"COMMENTED=value # trailing comment\n" +
		"HASH_INSIDE=abc#def\n" +
		"LEADING_HASH=#fragment\n" +
		"ONLY_COMMENT= # nothing here\n" +
		"EMPTY=\n" +
		"QUOTED_THEN_COMMENT=\"hello\" # comment\n" +
		"SINGLE_THEN_COMMENT='literal \\n' # comment\n" +
		"DUP=first\n" +
		"DUP=second\n" +
		"UNKNOWN_ESCAPE=\"a\\qb\"\n" +
		"EXPORTED_KEY=export-not-prefix\n" +
		"export=value-for-export-name\n"
	got, err := Parse(content)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := map[string]string{
		"OPENROUTER_API_KEY":           "sk-or-plain-key",
		"VOICE_TUTOR_MODEL":            "qwen/qwen4-35b-a3b",
		"VOICE_TUTOR_REASONING_EFFORT": "low",
		"SINGLE":                       "value with spaces # not a comment = ok",
		"DOUBLE":                       "line1\nline2\t\"quoted\" \\ end",
		"COMMENTED":                    "value",
		"HASH_INSIDE":                  "abc#def",
		"LEADING_HASH":                 "#fragment",
		"ONLY_COMMENT":                 "",
		"EMPTY":                        "",
		"QUOTED_THEN_COMMENT":          "hello",
		"SINGLE_THEN_COMMENT":          "literal \\n",
		"DUP":                          "second",
		"UNKNOWN_ESCAPE":               "a\\qb",
		"EXPORTED_KEY":                 "export-not-prefix",
		"export":                       "value-for-export-name",
	}
	if len(got) != len(want) {
		t.Errorf("got %d keys, want %d: %#v", len(got), len(want), got)
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s = %q, want %q", k, got[k], w)
		}
	}
}

func TestParseCRLFAndEmptyContent(t *testing.T) {
	got, err := Parse("A=1\r\nB='two'\r\n")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got["A"] != "1" || got["B"] != "two" {
		t.Errorf("CRLF parse = %#v", got)
	}
	empty, err := Parse("")
	if err != nil || len(empty) != 0 {
		t.Errorf("empty parse = %#v, %v", empty, err)
	}
	commentsOnly, err := Parse("# a\n\n   # b\n")
	if err != nil || len(commentsOnly) != 0 {
		t.Errorf("comments parse = %#v, %v", commentsOnly, err)
	}
}

func TestParseErrors(t *testing.T) {
	cases := []struct {
		name, content, want string
	}{
		{"missing equals", "OPENROUTER_API_KEY\n", "line 1: expected KEY=VALUE"},
		{"empty key", "=value\n", "line 1: invalid variable name"},
		{"digit first", "1KEY=value\n", "line 1: invalid variable name"},
		{"dash in key", "MY-KEY=value\n", "line 1: invalid variable name"},
		{"space in key", "MY KEY=value\n", "line 1: invalid variable name"},
		{"unterminated single", "KEY='value\n", "line 1: unterminated '-quoted value"},
		{"unterminated double", "KEY=\"value\n", "line 1: unterminated \"-quoted value"},
		{"unterminated double escape", "KEY=\"value\\", "line 1: unterminated double-quoted value"},
		{"garbage after double", "KEY=\"value\" trailing\n", "line 1: unexpected characters after closing \""},
		{"garbage after single", "KEY='value' trailing\n", "line 1: unexpected characters after closing '"},
		{"second line error", "OK=1\nBACKSLASH=\"x\\", "line 2:"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(tc.content)
			if err == nil {
				t.Fatal("expected error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %q, want substring %q", err, tc.want)
			}
		})
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte("OPENROUTER_API_KEY=from-file\nVOICE_TUTOR_MODEL=\"qwen/qwen4-35b-a3b\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got["OPENROUTER_API_KEY"] != "from-file" || got["VOICE_TUTOR_MODEL"] != "qwen/qwen4-35b-a3b" {
		t.Errorf("Load = %#v", got)
	}

	if _, err := Load(filepath.Join(dir, "missing.env")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file error = %v, want os.ErrNotExist", err)
	}

	bad := filepath.Join(dir, "bad.env")
	if err := os.WriteFile(bad, []byte("NOT VALID\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = Load(bad)
	if err == nil || !strings.Contains(err.Error(), bad) || !strings.Contains(err.Error(), "line 1") {
		t.Errorf("parse error = %v, want file path and line number", err)
	}
	// Errors must not leak secrets from other lines.
	secretPath := filepath.Join(dir, "secret.env")
	if err := os.WriteFile(secretPath, []byte("OPENROUTER_API_KEY=super-secret-value\nBROKEN LINE\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = Load(secretPath)
	if err == nil || strings.Contains(err.Error(), "super-secret-value") {
		t.Errorf("parse error leaked a secret: %v", err)
	}
}
