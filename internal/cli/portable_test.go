package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestPortableInspectionCommands(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"--version"}, {"--list-profiles"}} {
		var out, stderr bytes.Buffer
		code := Run(context.Background(), args, Deps{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &stderr, Getenv: func(string) string { return "" }})
		if code != 0 || out.Len() == 0 || stderr.Len() != 0 {
			t.Fatalf("%v: code %d, output %q, stderr %q", args, code, out.String(), stderr.String())
		}
	}
}

func TestDSAProfileDiagnostics(t *testing.T) {
	var out, stderr bytes.Buffer
	code := Run(context.Background(), []string{"--show-profile", "--profile", "dsa"}, Deps{
		Stdin: strings.NewReader(""), Stdout: &out, Stderr: &stderr, Getenv: func(string) string { return "" },
	})
	if code != 0 {
		t.Fatalf("code %d: %s", code, stderr.String())
	}
	var result struct {
		ID      string `json:"id"`
		Runtime struct {
			Audio   string `json:"audio_backend"`
			Capture string `json:"capture_backend"`
		} `json:"runtime"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.ID != "dsa" || result.Runtime.Audio == "" || result.Runtime.Capture == "" {
		t.Fatalf("unexpected diagnostics: %+v", result)
	}
}
