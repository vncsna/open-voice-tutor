// Package profile defines the data-driven tutoring personas used by
// voice-tutor. A profile controls the system prompt, models, voice, whether a
// screenshot is captured, and a few optional generation parameters.
package profile

import (
	"fmt"
	"strings"
)

const (
	// DefaultID is the profile used when --profile is not provided.
	DefaultID = "system-design"

	// DefaultModel is the default vision-capable LLM.
	DefaultModel = "qwen/qwen3-vl-235b-a22b-instruct"
	// DefaultSTTModel is the default speech-to-text model.
	DefaultSTTModel = "openai/whisper-large-v3"
	// DefaultTTSModel is the default text-to-speech model. The Flash model
	// responds in a few seconds, while TTS Next is prompt-driven but can take
	// 20-35+ seconds per reply and makes voice turns feel stalled.
	DefaultTTSModel = "qwen/qwen-audio-3.1-tts-flash"
	// DefaultVoice is used when a profile omits voice. For fixed-voice models
	// it is a voice identifier; for prompt-driven models it is a style prompt.
	DefaultVoice = "longanhuan_v3.1"

	// DefaultMaxTokens leaves enough headroom for a complete explanation or
	// code example. Brevity comes from the profile prompt, not a hard cut;
	// replies that still hit the limit are continued automatically.
	DefaultMaxTokens = 1200
	// DefaultTemperature is the default sampling temperature.
	DefaultTemperature = 0.4

	// PromptDrivenTTSModel is the Qwen TTS model that takes speaker and tone
	// directions inside the input text instead of a fixed voice identifier.
	PromptDrivenTTSModel = "qwen/qwen-audio-3.1-tts-next"
)

// Profile is a single tutoring persona. Fields are intentionally generic so
// the engine is not tied to any particular subject.
type Profile struct {
	// ID is the identifier used to look up the profile and name transcript
	// files. It is derived from the profile file name and is never read from
	// the file itself.
	ID string `json:"-" yaml:"-"`

	// Source describes where the profile came from (built-in or a file path).
	Source string `json:"-" yaml:"-"`

	Name        string `json:"name" yaml:"name"`
	Description string `json:"description" yaml:"description"`

	SystemPrompt string `json:"system_prompt" yaml:"system_prompt"`

	// ResponseLanguage, when set, is enforced as a language requirement in the
	// effective system prompt (for example "English"). Empty or "auto" leaves
	// the model to follow the student's language.
	ResponseLanguage string `json:"response_language,omitempty" yaml:"response_language,omitempty"`

	Model    string `json:"model" yaml:"model"`
	STTModel string `json:"stt_model" yaml:"stt_model"`
	TTSModel string `json:"tts_model" yaml:"tts_model"`

	// Voice is a provider voice identifier for fixed-voice TTS models or a
	// natural-language speaker/tone prompt for prompt-driven models such as
	// qwen/qwen-audio-3.1-tts-next.
	Voice string `json:"voice" yaml:"voice"`

	CaptureScreen bool `json:"capture_screen" yaml:"capture_screen"`

	// Optional generation/API controls.
	ReasoningEffort string   `json:"reasoning_effort,omitempty" yaml:"reasoning_effort,omitempty"`
	MaxTokens       int      `json:"max_tokens,omitempty" yaml:"max_tokens,omitempty"`
	Temperature     *float64 `json:"temperature,omitempty" yaml:"temperature,omitempty"`

	// TTSInstructions is sent as the delivery-instructions field for
	// fixed-voice models that support it. Prompt-driven models fold it into
	// the style prompt inside the input text.
	TTSInstructions string `json:"tts_instructions,omitempty" yaml:"tts_instructions,omitempty"`

	// TTSPromptDriven overrides automatic detection of prompt-driven TTS
	// models when set.
	TTSPromptDriven *bool `json:"tts_prompt_driven,omitempty" yaml:"tts_prompt_driven,omitempty"`

	// Optional speech-to-text hints passed to /audio/transcriptions.
	STTLanguage string `json:"stt_language,omitempty" yaml:"stt_language,omitempty"`
	STTPrompt   string `json:"stt_prompt,omitempty" yaml:"stt_prompt,omitempty"`
}

// Normalize trims strings and fills defaults for omitted fields.
func (p *Profile) Normalize() {
	p.ID = strings.TrimSpace(p.ID)
	p.Name = strings.TrimSpace(p.Name)
	p.Description = strings.TrimSpace(p.Description)
	p.SystemPrompt = strings.TrimSpace(p.SystemPrompt)
	p.ResponseLanguage = strings.TrimSpace(p.ResponseLanguage)
	if strings.EqualFold(p.ResponseLanguage, "auto") {
		p.ResponseLanguage = ""
	}
	p.Model = strings.TrimSpace(p.Model)
	p.STTModel = strings.TrimSpace(p.STTModel)
	p.TTSModel = strings.TrimSpace(p.TTSModel)
	p.Voice = strings.TrimSpace(p.Voice)
	p.ReasoningEffort = NormalizeReasoningEffort(p.ReasoningEffort)
	p.TTSInstructions = strings.TrimSpace(p.TTSInstructions)
	p.STTLanguage = strings.TrimSpace(p.STTLanguage)
	p.STTPrompt = strings.TrimSpace(p.STTPrompt)

	if p.Model == "" {
		p.Model = DefaultModel
	}
	if p.STTModel == "" {
		p.STTModel = DefaultSTTModel
	}
	if p.TTSModel == "" {
		p.TTSModel = DefaultTTSModel
	}
	if p.Voice == "" {
		p.Voice = DefaultVoice
	}
	if p.MaxTokens == 0 {
		p.MaxTokens = DefaultMaxTokens
	}
	if p.Temperature == nil {
		t := DefaultTemperature
		p.Temperature = &t
	}
}

// Validate checks the profile after Normalize has been applied.
func (p Profile) Validate() error {
	if p.Name == "" {
		return fmt.Errorf("profile name is required")
	}
	if p.SystemPrompt == "" {
		return fmt.Errorf("system_prompt is required")
	}
	if p.Model == "" {
		return fmt.Errorf("model must not be empty")
	}
	if p.STTModel == "" {
		return fmt.Errorf("stt_model must not be empty")
	}
	if p.TTSModel == "" {
		return fmt.Errorf("tts_model must not be empty")
	}
	if p.MaxTokens < 0 {
		return fmt.Errorf("max_tokens must be positive")
	}
	if p.Temperature != nil && (*p.Temperature < 0 || *p.Temperature > 2) {
		return fmt.Errorf("temperature must be between 0 and 2")
	}
	if p.ReasoningEffort != "" && !ValidReasoningEffort(p.ReasoningEffort) {
		return fmt.Errorf("invalid reasoning_effort %q (use none, minimal, low, medium, high, xhigh, or max)", p.ReasoningEffort)
	}
	return nil
}

// DisplayName returns a printable name, falling back to the ID.
func (p Profile) DisplayName() string {
	if p.Name != "" {
		return p.Name
	}
	return p.ID
}

// EffectiveSystemPrompt returns the profile prompt with the reply-language
// requirement appended when ResponseLanguage is set. The rule is placed at the
// end so it remains salient even if the model is distracted by a surprising or
// mis-transcribed user message.
func (p Profile) EffectiveSystemPrompt() string {
	prompt := strings.TrimSpace(p.SystemPrompt)
	language := strings.TrimSpace(p.ResponseLanguage)
	if language == "" {
		return prompt
	}
	rule := fmt.Sprintf("Language requirement: always reply in %s, even if the transcript is in another language or looks like a transcription error, unless the student explicitly asks you to switch languages.", language)
	if prompt == "" {
		return rule
	}
	return prompt + "\n\n" + rule
}

// EffectiveTemperature returns the configured temperature or the default.
func (p Profile) EffectiveTemperature() float64 {
	if p.Temperature == nil {
		return DefaultTemperature
	}
	return *p.Temperature
}

// PromptDrivenTTS reports whether the voice field should be interpreted as a
// speaker/tone prompt embedded in the TTS input instead of a voice identifier.
func (p Profile) PromptDrivenTTS() bool {
	if p.TTSPromptDriven != nil {
		return *p.TTSPromptDriven
	}
	id := strings.ToLower(strings.TrimSpace(p.TTSModel))
	return id == PromptDrivenTTSModel || strings.HasPrefix(id, PromptDrivenTTSModel+":")
}

// NormalizeReasoningEffort canonicalizes aliases. "off", "disabled", and
// "false" become "none"; an empty value means "omit reasoning settings".
func NormalizeReasoningEffort(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	switch v {
	case "", "default":
		return ""
	case "off", "disabled", "false", "no", "none":
		return "none"
	default:
		return v
	}
}

// ValidReasoningEffort reports whether v is a reasoning effort value accepted
// by the OpenRouter chat completions API.
func ValidReasoningEffort(v string) bool {
	switch v {
	case "none", "minimal", "low", "medium", "high", "xhigh", "max":
		return true
	default:
		return false
	}
}
