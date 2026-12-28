package profile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveBuiltinSystemDesign(t *testing.T) {
	loader := NewLoader(filepath.Join(t.TempDir(), "does-not-exist"))
	p, err := loader.Resolve("")
	if err != nil {
		t.Fatalf("Resolve default: %v", err)
	}
	if p.ID != DefaultID {
		t.Errorf("ID = %q, want %q", p.ID, DefaultID)
	}
	if p.Name != "System Design Tutor" {
		t.Errorf("Name = %q", p.Name)
	}
	if !p.CaptureScreen {
		t.Error("CaptureScreen = false, want true")
	}
	if p.Model != DefaultModel {
		t.Errorf("Model = %q, want %q", p.Model, DefaultModel)
	}
	if p.STTModel != DefaultSTTModel {
		t.Errorf("STTModel = %q, want %q", p.STTModel, DefaultSTTModel)
	}
	if p.TTSModel != DefaultTTSModel {
		t.Errorf("TTSModel = %q, want %q", p.TTSModel, DefaultTTSModel)
	}
	if p.Voice != "longanhuan_v3.1" {
		t.Errorf("Voice = %q, want longanhuan_v3.1", p.Voice)
	}
	if p.Source != "built-in" {
		t.Errorf("Source = %q, want built-in", p.Source)
	}
	for _, want := range []string{"patient, rigorous System Design Tutor", "Excalidraw", "one focused question", "3–4 sentences"} {
		if !strings.Contains(p.SystemPrompt, want) {
			t.Errorf("system prompt missing %q:\n%s", want, p.SystemPrompt)
		}
	}
	if p.TTSModel != "qwen/qwen-audio-3.1-tts-flash" {
		t.Errorf("TTSModel = %q, want fast Flash default", p.TTSModel)
	}
	if p.PromptDrivenTTS() {
		t.Error("fast fixed-voice Flash TTS should not be treated as prompt-driven")
	}
	if got := p.EffectiveTemperature(); got != 0.4 {
		t.Errorf("EffectiveTemperature = %v, want 0.4", got)
	}
	if p.MaxTokens != 1200 {
		t.Errorf("MaxTokens = %d, want 1200", p.MaxTokens)
	}
	if p.ReasoningEffort != "none" {
		t.Errorf("ReasoningEffort = %q, want none", p.ReasoningEffort)
	}
	if p.ResponseLanguage != "English" {
		t.Errorf("ResponseLanguage = %q, want English", p.ResponseLanguage)
	}
	effective := p.EffectiveSystemPrompt()
	if !strings.HasPrefix(effective, p.SystemPrompt) {
		t.Errorf("effective prompt should start with the profile prompt:\n%s", effective)
	}
	if !strings.Contains(effective, "always reply in English") || !strings.Contains(effective, "transcription error") {
		t.Errorf("effective prompt missing reply-language rule:\n%s", effective)
	}
}

func TestResolveUserJSONOverridesBuiltin(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "system-design.json"), `{
		"name": "My Override",
		"description": "custom",
		"system_prompt": "Be brief.",
		"capture_screen": false
	}`)
	loader := NewLoader(dir)
	p, err := loader.Resolve("system-design")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if p.Name != "My Override" || p.CaptureScreen {
		t.Fatalf("user profile not used: %+v", p)
	}
	if p.Source != filepath.Join(dir, "system-design.json") {
		t.Errorf("Source = %q", p.Source)
	}
	// Defaults should be filled for omitted fields.
	if p.Model != DefaultModel || p.STTModel != DefaultSTTModel || p.TTSModel != DefaultTTSModel {
		t.Errorf("defaults not applied: %+v", p)
	}
	if p.Voice != DefaultVoice {
		t.Errorf("Voice = %q, want default", p.Voice)
	}
	if p.MaxTokens != DefaultMaxTokens {
		t.Errorf("MaxTokens = %d, want default", p.MaxTokens)
	}
	if p.EffectiveTemperature() != DefaultTemperature {
		t.Errorf("temperature = %v, want default", p.EffectiveTemperature())
	}
}

func TestResolveYAMLProfile(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "algorithms.yaml"), `name: Algorithms Coach
description: Practice algorithms out loud
system_prompt: |
  Ask one question at a time.
  Keep replies short.
model: qwen/qwen4-35b-a3b
stt_model: qwen/qwen-audio-3.1-asr-flash
tts_model: qwen/qwen-audio-3.1-tts-flash
voice: longanhuan_v3.1
capture_screen: false
reasoning_effort: low
max_tokens: 180
temperature: 0.2
tts_instructions: Speak warmly.
stt_language: en
response_language: Portuguese
`)
	loader := NewLoader(dir)
	p, err := loader.Resolve("algorithms")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if p.ID != "algorithms" || p.Name != "Algorithms Coach" {
		t.Errorf("unexpected identity: %+v", p)
	}
	if p.Model != "qwen/qwen4-35b-a3b" || p.STTModel != "qwen/qwen-audio-3.1-asr-flash" || p.TTSModel != "qwen/qwen-audio-3.1-tts-flash" {
		t.Errorf("models not loaded: %+v", p)
	}
	if p.CaptureScreen {
		t.Error("CaptureScreen = true, want false")
	}
	if p.PromptDrivenTTS() {
		t.Error("fixed-voice TTS model should not be prompt-driven")
	}
	if p.ReasoningEffort != "low" || p.MaxTokens != 180 || p.EffectiveTemperature() != 0.2 {
		t.Errorf("generation settings wrong: %+v", p)
	}
	if p.TTSInstructions != "Speak warmly." || p.STTLanguage != "en" {
		t.Errorf("optional settings wrong: %+v", p)
	}
	if p.ResponseLanguage != "Portuguese" {
		t.Errorf("ResponseLanguage = %q, want Portuguese", p.ResponseLanguage)
	}
	if effective := p.EffectiveSystemPrompt(); !strings.Contains(effective, "always reply in Portuguese") {
		t.Errorf("effective prompt missing Portuguese requirement:\n%s", effective)
	}
}

func TestEffectiveSystemPromptLanguageBehavior(t *testing.T) {
	base := Profile{SystemPrompt: "Be a tutor."}
	if got := base.EffectiveSystemPrompt(); got != "Be a tutor." {
		t.Errorf("without response_language, EffectiveSystemPrompt = %q", got)
	}
	auto := Profile{SystemPrompt: "Be a tutor.", ResponseLanguage: "auto"}
	auto.Normalize()
	if auto.ResponseLanguage != "" {
		t.Errorf("auto should normalize to empty, got %q", auto.ResponseLanguage)
	}
	if got := auto.EffectiveSystemPrompt(); got != "Be a tutor." {
		t.Errorf("auto language changed prompt: %q", got)
	}
	onlyRule := Profile{ResponseLanguage: "English"}
	if got := onlyRule.EffectiveSystemPrompt(); !strings.HasPrefix(got, "Language requirement: always reply in English") {
		t.Errorf("rule-only prompt = %q", got)
	}
}

func TestResolveDirectPathAndDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "my-tutor.yml")
	writeFile(t, path, `system_prompt: Tutor me.
capture_screen: true
tts_prompt_driven: true
`)
	loader := NewLoader(filepath.Join(dir, "unused"))
	p, err := loader.Resolve(path)
	if err != nil {
		t.Fatalf("Resolve path: %v", err)
	}
	if p.ID != "my-tutor" {
		t.Errorf("ID = %q, want my-tutor", p.ID)
	}
	if p.Name != "my-tutor" {
		t.Errorf("Name = %q, want fallback to ID", p.Name)
	}
	if p.Source != path {
		t.Errorf("Source = %q", p.Source)
	}
	if !p.PromptDrivenTTS() {
		t.Error("tts_prompt_driven override not honored")
	}
	// A comma-separated JSON-like YAML scalar is valid YAML; check name survives.
	if p.SystemPrompt != "Tutor me." {
		t.Errorf("SystemPrompt = %q", p.SystemPrompt)
	}
}

func TestResolveMissingAndInvalid(t *testing.T) {
	dir := t.TempDir()
	loader := NewLoader(dir)
	if _, err := loader.Resolve("nope"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected not found error, got %v", err)
	}
	writeFile(t, filepath.Join(dir, "no-prompt.json"), `{"name":"No Prompt"}`)
	if _, err := loader.Resolve("no-prompt"); err == nil || !strings.Contains(err.Error(), "system_prompt is required") {
		t.Fatalf("expected validation error, got %v", err)
	}
	writeFile(t, filepath.Join(dir, "bad-reasoning.json"), `{"system_prompt":"x","reasoning_effort":"turbo"}`)
	if _, err := loader.Resolve("bad-reasoning"); err == nil || !strings.Contains(err.Error(), "invalid reasoning_effort") {
		t.Fatalf("expected reasoning error, got %v", err)
	}
	if _, err := loader.Resolve(filepath.Join(dir, "missing.yaml")); err == nil {
		t.Fatal("expected error for missing direct path")
	}
}

func TestJSONBeatsYAMLInSameDir(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "dup.json"), `{"name":"From JSON","system_prompt":"json"}`)
	writeFile(t, filepath.Join(dir, "dup.yaml"), "name: From YAML\nsystem_prompt: yaml\n")
	loader := NewLoader(dir)
	p, err := loader.Resolve("dup")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if p.Name != "From JSON" {
		t.Errorf("Name = %q, want From JSON", p.Name)
	}
}

func TestListIncludesBuiltinAndUser(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "custom.yaml"), "name: Custom Coach\ndescription: custom desc\nsystem_prompt: x\n")
	writeFile(t, filepath.Join(dir, "broken.json"), `{not json`)
	loader := NewLoader(dir)
	list := loader.List()
	if len(list) != 4 {
		t.Fatalf("List len = %d, want 4: %+v", len(list), list)
	}
	if list[0].ID != DefaultID || list[0].Source != "built-in" {
		t.Errorf("first entry = %+v, want default builtin first", list[0])
	}
	if list[1].ID != "behavioral-interview" || list[1].Source != "built-in" {
		t.Errorf("second entry = %+v, want behavioral interview builtin", list[1])
	}
	if list[3].ID != "dsa" || list[3].Source != "built-in" {
		t.Errorf("fourth entry = %+v, want DSA builtin", list[3])
	}
	if list[2].ID != "custom" || list[2].Name != "Custom Coach" || list[2].Description != "custom desc" {
		t.Errorf("third entry = %+v", list[2])
	}
}

func TestBehavioralInterviewBuiltin(t *testing.T) {
	p, err := NewLoader(t.TempDir()).Resolve("behavioral-interview")
	if err != nil {
		t.Fatal(err)
	}
	if p.Source != "built-in" || !p.CaptureScreen || p.Name != "Behavioral Interview Tutor" {
		t.Fatalf("unexpected behavioral interview profile: %+v", p)
	}
}

func TestDSABuiltinCapturesScreen(t *testing.T) {
	p, err := NewLoader(t.TempDir()).Resolve("dsa")
	if err != nil {
		t.Fatal(err)
	}
	if p.Source != "built-in" || !p.CaptureScreen {
		t.Fatalf("unexpected DSA profile: %+v", p)
	}
}

func TestCustomProfileDefaultsToScreenCapture(t *testing.T) {
	for _, ext := range []string{"json", "yaml"} {
		t.Run(ext, func(t *testing.T) {
			dir := t.TempDir()
			content := `{"name":"Custom","system_prompt":"Tutor"}`
			if ext == "yaml" {
				content = "name: Custom\nsystem_prompt: Tutor\n"
			}
			writeFile(t, filepath.Join(dir, "custom."+ext), content)
			p, err := NewLoader(dir).Resolve("custom")
			if err != nil {
				t.Fatal(err)
			}
			if !p.CaptureScreen {
				t.Fatal("screen capture should default to on")
			}
		})
	}
}

func TestNormalizeReasoningEffort(t *testing.T) {
	cases := map[string]string{
		"":            "",
		"default":     "",
		"off":         "none",
		"Disabled":    "none",
		"false":       "none",
		"NONE":        "none",
		" LOW ":       "low",
		"minimal":     "minimal",
		"medium":      "medium",
		"high":        "high",
		"xhigh":       "xhigh",
		"max":         "max",
		"turbo-bogus": "turbo-bogus",
	}
	for in, want := range cases {
		if got := NormalizeReasoningEffort(in); got != want {
			t.Errorf("NormalizeReasoningEffort(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPromptDrivenDetection(t *testing.T) {
	tr, fa := true, false
	cases := []struct {
		name string
		p    Profile
		want bool
	}{
		{"next", Profile{TTSModel: PromptDrivenTTSModel}, true},
		{"next variant", Profile{TTSModel: PromptDrivenTTSModel + ":free"}, true},
		{"flash", Profile{TTSModel: "qwen/qwen-audio-3.1-tts-flash"}, false},
		{"override true", Profile{TTSModel: "custom/model", TTSPromptDriven: &tr}, true},
		{"override false", Profile{TTSModel: PromptDrivenTTSModel, TTSPromptDriven: &fa}, false},
	}
	for _, tc := range cases {
		if got := tc.p.PromptDrivenTTS(); got != tc.want {
			t.Errorf("%s: PromptDrivenTTS() = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
