//go:build linux

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vncsna/open-voice-tutor/internal/profile"
)

// clearTutorEnv isolates a CLI test from ambient voice-tutor/OpenRouter
// variables, then sets PATH, profile dir, and fake-tool logging.
func isolateEnv(t *testing.T) (binDir, logPath, profileDir string) {
	t.Setenv("VOICE_TUTOR_AUDIO_BACKEND", "legacy")
	t.Helper()
	for _, key := range []string{
		"OPENROUTER_API_KEY", "OPENROUTER_BASE_URL", "OPENROUTER_MODEL",
		"VOICE_TUTOR_ENV_FILE",
		"VOICE_TUTOR_PROFILE", "VOICE_TUTOR_PROFILE_DIR", "VOICE_TUTOR_MODEL",
		"VOICE_TUTOR_STT_MODEL", "VOICE_TUTOR_TTS_MODEL", "VOICE_TUTOR_VOICE",
		"VOICE_TUTOR_REASONING_EFFORT", "VOICE_TUTOR_STT_LANGUAGE",
		"VOICE_TUTOR_CAPTURE_SCREEN", "VOICE_TUTOR_SCREENSHOT_TOOL",
		"VOICE_TUTOR_SCREENSHOT_TARGET", "VOICE_TUTOR_TRANSCRIPT_DIR",
		"VOICE_TUTOR_TIMEOUT",
	} {
		t.Setenv(key, "")
	}
	binDir = t.TempDir()
	logPath = filepath.Join(t.TempDir(), "tools.log")
	profileDir = t.TempDir()
	t.Setenv("FAKE_LOG", logPath)
	t.Setenv("VOICE_TUTOR_PROFILE_DIR", profileDir)
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("XDG_SESSION_TYPE", "x11")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return binDir, logPath, profileDir
}

func writeTool(t *testing.T, dir, name, script string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
		t.Fatalf("write fake %s: %v", name, err)
	}
}

func installFakeParecord(t *testing.T, binDir string) {
	t.Helper()
	writeTool(t, binDir, "parecord", `#!/bin/sh
for last; do :; done
trap 'printf "fake-pcm-payload-0123456789-abcdefghijklmnopqrstuvwxyz" >> "$last"; exit 0' INT TERM
printf 'RIFF0000WAVEfmt ' > "$last"
echo "parecord $*" >> "$FAKE_LOG"
while :; do sleep 0.05; done
`)
}

// delayedStopStdin returns a reader that sends the start-of-recording Enter
// immediately and the stop Enter only once parecord is running with its signal
// handler installed. This avoids signaling a fake process before its shell
// script has started.
func delayedStopStdin(t *testing.T, logPath string) io.Reader {
	t.Helper()
	pr, pw := io.Pipe()
	go func() {
		defer pw.Close()
		// Accept the highlighted tutor, then start recording.
		if _, err := io.WriteString(pw, "\n\n"); err != nil {
			return
		}
		deadline := time.Now().Add(3 * time.Second)
		for {
			if data, _ := os.ReadFile(logPath); bytes.Contains(data, []byte("parecord")) {
				break
			}
			if time.Now().After(deadline) {
				pw.CloseWithError(fmt.Errorf("fake parecord never started"))
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		_, _ = io.WriteString(pw, "\n")
	}()
	return pr
}

func installFakeScrot(t *testing.T, binDir string) {
	t.Helper()
	writeTool(t, binDir, "scrot", `#!/bin/sh
echo "scrot $*" >> "$FAKE_LOG"
for last; do :; done
printf '\211PNG\r\n\032\nFAKEPNGDATA-0123456789' > "$last"
`)
}

func installFakeMpv(t *testing.T, binDir string) {
	t.Helper()
	writeTool(t, binDir, "mpv", `#!/bin/sh
echo "mpv $*" >> "$FAKE_LOG"
exit 0
`)
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return ""
		}
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

type mockOpenRouter struct {
	mu sync.Mutex

	server *httptest.Server
	reply  string

	sttCalls  int
	chatCalls int
	ttsCalls  int

	sttForm    map[string]string
	sttAudio   []byte
	chatBody   map[string]any
	speechBody map[string]any

	authHeaders []string
}

func newMockOpenRouter(t *testing.T) *mockOpenRouter {
	t.Helper()
	m := &mockOpenRouter{reply: "What happens when a cache key expires?"}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/audio/transcriptions", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		m.sttCalls++
		m.authHeaders = append(m.authHeaders, r.Header.Get("Authorization"))
		m.mu.Unlock()
		mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mediaType != "multipart/form-data" {
			http.Error(w, "expected multipart", http.StatusBadRequest)
			return
		}
		form := map[string]string{}
		var audio []byte
		mr := multipart.NewReader(r.Body, params["boundary"])
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			data, _ := io.ReadAll(part)
			if part.FormName() == "file" {
				audio = data
			} else {
				form[part.FormName()] = string(data)
			}
		}
		m.mu.Lock()
		m.sttForm = form
		m.sttAudio = audio
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"text":"We need a cache in front of the database."}`)
	})
	mux.HandleFunc("/api/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		m.mu.Lock()
		m.chatCalls++
		m.authHeaders = append(m.authHeaders, r.Header.Get("Authorization"))
		m.chatBody = body
		reply := m.reply
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"finish_reason": "stop",
				"message":       map[string]any{"role": "assistant", "content": reply},
			}},
		})
	})
	mux.HandleFunc("/api/v1/audio/speech", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		m.mu.Lock()
		m.ttsCalls++
		m.authHeaders = append(m.authHeaders, r.Header.Get("Authorization"))
		m.speechBody = body
		m.mu.Unlock()
		w.Header().Set("Content-Type", "audio/mpeg")
		io.WriteString(w, "ID3fake-mp3-audio")
	})
	m.server = httptest.NewServer(mux)
	t.Cleanup(m.server.Close)
	return m
}

func TestRunEndToEndWithFakeToolsAndMockServer(t *testing.T) {
	binDir, logPath, _ := isolateEnv(t)
	installFakeParecord(t, binDir)
	installFakeScrot(t, binDir)
	installFakeMpv(t, binDir)

	mock := newMockOpenRouter(t)
	transcriptDir := t.TempDir()
	t.Setenv("OPENROUTER_API_KEY", "test-key")
	t.Setenv("OPENROUTER_BASE_URL", mock.server.URL+"/api/v1")
	t.Setenv("VOICE_TUTOR_TRANSCRIPT_DIR", transcriptDir)

	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"--cli"}, Deps{
		Stdin: delayedStopStdin(t, logPath), Stdout: &stdout, Stderr: &stderr, Getenv: os.Getenv,
	})
	if code != 0 {
		t.Fatalf("exit code = %d, stdout:\n%s\nstderr:\n%s", code, stdout.String(), stderr.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("unexpected stderr:\n%s", stderr.String())
	}

	if mock.sttCalls != 1 || mock.chatCalls != 1 || mock.ttsCalls != 1 {
		t.Fatalf("calls stt=%d chat=%d tts=%d, want 1 each", mock.sttCalls, mock.chatCalls, mock.ttsCalls)
	}
	for _, got := range mock.authHeaders {
		if got != "Bearer test-key" {
			t.Errorf("Authorization = %q, want Bearer test-key", got)
		}
	}
	if mock.sttForm["model"] != "openai/whisper-large-v3" || mock.sttForm["response_format"] != "json" {
		t.Errorf("STT form = %v", mock.sttForm)
	}
	if len(mock.sttAudio) <= 44 || !bytes.HasPrefix(mock.sttAudio, []byte("RIFF")) {
		t.Errorf("uploaded audio is not a non-empty WAV: %d bytes", len(mock.sttAudio))
	}

	// Chat payload: default Qwen vision model, system prompt, base64 image.
	if mock.chatBody["model"] != "qwen/qwen3-vl-235b-a22b-instruct" {
		t.Errorf("chat model = %v", mock.chatBody["model"])
	}
	reasoning, ok := mock.chatBody["reasoning"].(map[string]any)
	if !ok || reasoning["enabled"] != false {
		t.Errorf("chat reasoning = %#v, want enabled false", mock.chatBody["reasoning"])
	}
	if mock.chatBody["max_tokens"].(float64) != 1200 || mock.chatBody["temperature"].(float64) != 0.4 {
		t.Errorf("chat generation settings: max_tokens=%v temperature=%v", mock.chatBody["max_tokens"], mock.chatBody["temperature"])
	}
	messages := mock.chatBody["messages"].([]any)
	if len(messages) != 2 {
		t.Fatalf("chat messages len = %d, want 2", len(messages))
	}
	system := messages[0].(map[string]any)
	systemText, _ := system["content"].(string)
	if system["role"] != "system" || !strings.Contains(systemText, "System Design Tutor") {
		t.Errorf("system message = %#v", system)
	}
	if !strings.Contains(systemText, "always reply in English") {
		t.Errorf("system message missing reply-language requirement:\n%s", systemText)
	}
	user := messages[1].(map[string]any)
	parts := user["content"].([]any)
	if len(parts) != 2 {
		t.Fatalf("user content parts = %#v, want text + image_url", parts)
	}
	if text := parts[0].(map[string]any)["text"]; text != "We need a cache in front of the database." {
		t.Errorf("user text = %v", text)
	}
	imageURL := parts[1].(map[string]any)["image_url"].(map[string]any)["url"].(string)
	if !strings.HasPrefix(imageURL, "data:image/png;base64,") {
		t.Errorf("image URL does not start with PNG data URI: %.60s", imageURL)
	}

	// Speech payload: the fast fixed-voice Qwen Flash model gets the reply text
	// and its voice ID.
	if mock.speechBody["model"] != "qwen/qwen-audio-3.1-tts-flash" || mock.speechBody["response_format"] != "mp3" {
		t.Errorf("speech body = %#v", mock.speechBody)
	}
	if mock.speechBody["voice"] != "longanhuan_v3.1" {
		t.Errorf("speech voice = %v, want longanhuan_v3.1", mock.speechBody["voice"])
	}
	if mock.speechBody["input"] != mock.reply {
		t.Errorf("speech input = %q, want plain reply %q", mock.speechBody["input"], mock.reply)
	}

	// External tools were called as required. The default target is the full
	// screen, so scrot must not be asked for the focused terminal window.
	toolLog := readFile(t, logPath)
	for _, want := range []string{
		"parecord --file-format=wav --format=s16le --rate=16000 --channels=1 --device=@DEFAULT_SOURCE@",
		"scrot -o",
		"mpv --no-video --really-quiet",
	} {
		if !strings.Contains(toolLog, want) {
			t.Errorf("tool log missing %q:\n%s", want, toolLog)
		}
	}
	if strings.Contains(toolLog, "scrot -u -o") {
		t.Errorf("default screen capture must not use scrot -u:\n%s", toolLog)
	}

	// UI output and saved transcript.
	out := stdout.String()
	for _, want := range []string{
		"Voice Tutor — System Design Tutor",
		"You: We need a cache in front of the database.",
		"Tutor: " + mock.reply,
		"Transcript saved to",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout missing %q:\n%s", want, out)
		}
	}
	files, err := filepath.Glob(filepath.Join(transcriptDir, "voice-tutor-system-design-*.md"))
	if err != nil || len(files) != 1 {
		t.Fatalf("transcript files = %v, err=%v", files, err)
	}
	transcript := readFile(t, files[0])
	for _, want := range []string{
		"- **Profile:** System Design Tutor (`system-design`)",
		"> We need a cache in front of the database.",
		"**Tutor (screenshot attached):**",
		"> " + mock.reply,
		"- **Turns:** 1",
	} {
		if !strings.Contains(transcript, want) {
			t.Errorf("transcript missing %q:\n%s", want, transcript)
		}
	}
}

func TestRunMissingAPIKey(t *testing.T) {
	isolateEnv(t)
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), nil, Deps{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Getenv: os.Getenv})
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "OPENROUTER_API_KEY is not set") {
		t.Errorf("stderr = %s", stderr.String())
	}
}

func TestCLIInfoFlagsNeedNoKey(t *testing.T) {
	isolateEnv(t)
	t.Setenv("OPENROUTER_API_KEY", "")

	cases := []struct {
		name string
		args []string
		want []string
	}{
		{"version", []string{"--version"}, []string{"voice-tutor 0.1.0"}},
		{"help", []string{"--help"}, []string{"Usage:", "--profile", "OPENROUTER_API_KEY", "Example"}},
		{"list", []string{"--list-profiles"}, []string{"system-design", "System Design Tutor", "built-in"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := Run(context.Background(), tc.args, Deps{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Getenv: os.Getenv})
			if code != 0 {
				t.Fatalf("exit code = %d, stdout=%s stderr=%s", code, stdout.String(), stderr.String())
			}
			for _, want := range tc.want {
				if !strings.Contains(stdout.String(), want) {
					t.Errorf("stdout missing %q:\n%s", want, stdout.String())
				}
			}
		})
	}
}

func TestShowProfileDefaultsAndPrecedence(t *testing.T) {
	_, _, profileDir := isolateEnv(t)
	t.Setenv("OPENROUTER_API_KEY", "")

	show := func(t *testing.T, args []string) map[string]any {
		t.Helper()
		var stdout, stderr bytes.Buffer
		code := Run(context.Background(), append([]string{"--show-profile"}, args...), Deps{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Getenv: os.Getenv})
		if code != 0 {
			t.Fatalf("exit code = %d, stderr=%s", code, stderr.String())
		}
		var out map[string]any
		if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
			t.Fatalf("show-profile output is not JSON: %v\n%s", err, stdout.String())
		}
		return out
	}

	base := show(t, nil)
	if base["id"] != "system-design" || base["source"] != "built-in" {
		t.Errorf("identity = %v / %v", base["id"], base["source"])
	}
	if base["model"] != "qwen/qwen3-vl-235b-a22b-instruct" || base["stt_model"] != "openai/whisper-large-v3" || base["tts_model"] != "qwen/qwen-audio-3.1-tts-flash" {
		t.Errorf("models = %v / %v / %v", base["model"], base["stt_model"], base["tts_model"])
	}
	if base["capture_screen"] != true || base["reasoning_effort"] != "none" {
		t.Errorf("capture/reasoning = %v / %v", base["capture_screen"], base["reasoning_effort"])
	}
	runtime := base["runtime"].(map[string]any)
	if runtime["screenshot_tool"] != "auto" || runtime["screenshot_target"] != "screen" || runtime["timeout"] != "2m0s" {
		t.Errorf("runtime = %#v", runtime)
	}

	// Environment overrides profile.
	t.Setenv("VOICE_TUTOR_MODEL", "env/model")
	t.Setenv("VOICE_TUTOR_REASONING_EFFORT", "low")
	envOut := show(t, nil)
	if envOut["model"] != "env/model" || envOut["reasoning_effort"] != "low" {
		t.Errorf("env override failed: model=%v reasoning=%v", envOut["model"], envOut["reasoning_effort"])
	}

	// Flags beat environment.
	flagOut := show(t, []string{
		"--model", "flag/model",
		"--stt-model", "flag/stt",
		"--tts-model", "flag/tts",
		"--voice", "Flag voice prompt",
		"--reasoning-effort", "OFF",
		"--no-capture-screen",
		"--screenshot-tool", "grim",
		"--screenshot-target", "fullscreen",
		"--timeout", "45s",
		"--stt-language", "pt",
	})
	if flagOut["model"] != "flag/model" || flagOut["stt_model"] != "flag/stt" || flagOut["tts_model"] != "flag/tts" {
		t.Errorf("flag model overrides failed: %v %v %v", flagOut["model"], flagOut["stt_model"], flagOut["tts_model"])
	}
	if flagOut["voice"] != "Flag voice prompt" || flagOut["reasoning_effort"] != "none" || flagOut["capture_screen"] != false || flagOut["stt_language"] != "pt" {
		t.Errorf("flag overrides failed: voice=%v reasoning=%v capture=%v lang=%v", flagOut["voice"], flagOut["reasoning_effort"], flagOut["capture_screen"], flagOut["stt_language"])
	}
	rt := flagOut["runtime"].(map[string]any)
	if rt["screenshot_tool"] != "grim" || rt["screenshot_target"] != "screen" || rt["timeout"] != "45s" {
		t.Errorf("flag runtime overrides failed: %#v", rt)
	}
	// "default" clears the reasoning field even when the profile/env set one.
	if cleared := show(t, []string{"--reasoning-effort", "default"}); cleared["reasoning_effort"] != nil {
		t.Errorf("reasoning_effort should be omitted, got %v", cleared["reasoning_effort"])
	}

	// Alternative OPENROUTER_MODEL env is accepted.
	t.Setenv("VOICE_TUTOR_MODEL", "")
	t.Setenv("OPENROUTER_MODEL", "alt/model")
	if got := show(t, nil)["model"]; got != "alt/model" {
		t.Errorf("OPENROUTER_MODEL env = %v, want alt/model", got)
	}

	// YAML profile by direct path plus capture flag. Clear the model env
	// overrides from the earlier assertions so the YAML model is visible.
	t.Setenv("VOICE_TUTOR_MODEL", "")
	t.Setenv("OPENROUTER_MODEL", "")
	yamlPath := filepath.Join(t.TempDir(), "coach.yaml")
	if err := os.WriteFile(yamlPath, []byte("name: Coach\ndescription: YAML coach\nsystem_prompt: Ask one question.\ncapture_screen: false\nmodel: yaml/model\nreasoning_effort: high\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	yamlOut := show(t, []string{"--profile", yamlPath, "--capture-screen"})
	if yamlOut["id"] != "coach" || yamlOut["name"] != "Coach" || yamlOut["model"] != "yaml/model" {
		t.Errorf("YAML profile output = %#v", yamlOut)
	}
	if yamlOut["capture_screen"] != true {
		t.Errorf("--capture-screen should override YAML false")
	}
	// Give the profile dir variable a use so the helper's return is checked.
	if profileDir == "" {
		t.Fatal("empty profile dir")
	}
}

func TestCLIValidationErrors(t *testing.T) {
	isolateEnv(t)
	t.Setenv("OPENROUTER_API_KEY", "test-key")
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"bad tool", []string{"--screenshot-tool", "flameshot"}, "invalid screenshot tool"},
		{"bad target", []string{"--screenshot-target", "monitor-2"}, "invalid screenshot target"},
		{"conflicting screen", []string{"--capture-screen", "--no-capture-screen"}, "cannot be used together"},
		{"unexpected arg", []string{"extra"}, "unexpected argument"},
		{"bad base url", []string{"--base-url", "notaurl"}, "invalid OpenRouter base URL"},
		{"bad timeout flag", []string{"--timeout", "-1s"}, "invalid --timeout"},
		{"bad reasoning", []string{"--reasoning-effort", "turbo"}, "invalid reasoning_effort"},
		{"unknown flag", []string{"--nope"}, "flag provided but not defined"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := Run(context.Background(), tc.args, Deps{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Getenv: os.Getenv})
			if code != 2 {
				t.Errorf("exit code = %d, want 2; stderr=%s", code, stderr.String())
			}
			if !strings.Contains(stderr.String(), tc.want) {
				t.Errorf("stderr missing %q:\n%s", tc.want, stderr.String())
			}
		})
	}

	// Invalid environment values.
	for _, tc := range []struct {
		key, val, want string
	}{
		{"VOICE_TUTOR_TIMEOUT", "soon", "invalid VOICE_TUTOR_TIMEOUT"},
		{"VOICE_TUTOR_CAPTURE_SCREEN", "maybe", "invalid VOICE_TUTOR_CAPTURE_SCREEN"},
		{"VOICE_TUTOR_SCREENSHOT_TOOL", "nope", "invalid screenshot tool"},
	} {
		t.Run("env "+tc.key, func(t *testing.T) {
			t.Setenv(tc.key, tc.val)
			var stdout, stderr bytes.Buffer
			code := Run(context.Background(), nil, Deps{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Getenv: os.Getenv})
			if code != 2 || !strings.Contains(stderr.String(), tc.want) {
				t.Errorf("code=%d stderr=%s, want code 2 and %q", code, stderr.String(), tc.want)
			}
		})
	}
}

func TestRunUsesYAMLProfileAndWritesTranscript(t *testing.T) {
	binDir, logPath, _ := isolateEnv(t)
	installFakeParecord(t, binDir)
	installFakeScrot(t, binDir)
	installFakeMpv(t, binDir)

	mock := newMockOpenRouter(t)
	mock.reply = "Nice start. What is your read path when Redis is down?"
	t.Setenv("OPENROUTER_API_KEY", "test-key")
	t.Setenv("OPENROUTER_BASE_URL", mock.server.URL+"/api/v1")

	profileDir := t.TempDir()
	t.Setenv("VOICE_TUTOR_PROFILE_DIR", profileDir)
	profilePath := filepath.Join(profileDir, "algorithms.yaml")
	if err := os.WriteFile(profilePath, []byte(`name: Algorithms Coach
description: Practice algorithms out loud
system_prompt: Be a patient algorithms tutor. Ask one question at a time.
model: qwen/qwen4-35b-a3b
stt_model: qwen/qwen-audio-3.1-asr-flash
tts_model: qwen/qwen-audio-3.1-tts-flash
voice: longanhuan_v3.1
capture_screen: false
reasoning_effort: low
tts_instructions: Speak warmly.
`), 0o600); err != nil {
		t.Fatal(err)
	}

	transcriptDir := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{
		"--cli",
		"--profile", "algorithms",
		"--transcript-dir", transcriptDir,
		"--capture-screen",
		"--screenshot-tool", "scrot",
		"--screenshot-target", "screen",
	}, Deps{Stdin: delayedStopStdin(t, logPath), Stdout: &stdout, Stderr: &stderr, Getenv: os.Getenv})
	if code != 0 {
		t.Fatalf("exit code = %d\nstdout:\n%s\nstderr:\n%s", code, stdout.String(), stderr.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("unexpected stderr: %s", stderr.String())
	}

	// The YAML profile's model settings are used, the flag capture override
	// forced screenshots, and fixed-voice TTS got voice + instructions.
	if mock.chatBody["model"] != "qwen/qwen4-35b-a3b" {
		t.Errorf("chat model = %v", mock.chatBody["model"])
	}
	if mock.sttForm["model"] != "qwen/qwen-audio-3.1-asr-flash" {
		t.Errorf("STT model = %v", mock.sttForm["model"])
	}
	reasoning := mock.chatBody["reasoning"].(map[string]any)
	if reasoning["effort"] != "low" {
		t.Errorf("reasoning = %#v, want effort low", reasoning)
	}
	if mock.speechBody["model"] != "qwen/qwen-audio-3.1-tts-flash" || mock.speechBody["voice"] != "longanhuan_v3.1" || mock.speechBody["instructions"] != "Speak warmly." {
		t.Errorf("speech body = %#v", mock.speechBody)
	}
	if mock.speechBody["input"] != mock.reply {
		t.Errorf("fixed-voice input should be plain reply, got %v", mock.speechBody["input"])
	}
	toolLog := readFile(t, logPath)
	for _, want := range []string{"scrot -o", "mpv --no-video --really-quiet"} {
		if !strings.Contains(toolLog, want) {
			t.Errorf("tool log missing %q:\n%s", want, toolLog)
		}
	}
	if strings.Contains(toolLog, "scrot -u -o") {
		t.Errorf("screen target must not use -u:\n%s", toolLog)
	}

	files, _ := filepath.Glob(filepath.Join(transcriptDir, "voice-tutor-algorithms-*.md"))
	if len(files) != 1 {
		t.Fatalf("transcript files = %v", files)
	}
	transcript := readFile(t, files[0])
	for _, want := range []string{
		"- **Profile:** Algorithms Coach (`algorithms`)",
		"- **LLM model:** `qwen/qwen4-35b-a3b`",
		"- **STT model:** `qwen/qwen-audio-3.1-asr-flash`",
		"- **TTS model:** `qwen/qwen-audio-3.1-tts-flash`",
		"- **Screen context:** enabled (scrot, target: screen)",
		"**Tutor (screenshot attached):**",
		"> " + mock.reply,
	} {
		if !strings.Contains(transcript, want) {
			t.Errorf("transcript missing %q:\n%s", want, transcript)
		}
	}
}

func TestRunNoCaptureFlagContinuesVoiceOnlyOnServerError(t *testing.T) {
	binDir, logPath, _ := isolateEnv(t)
	installFakeParecord(t, binDir)
	installFakeMpv(t, binDir)
	// Deliberately no screenshot tool installed: --no-capture-screen must avoid
	// any screenshot attempt.

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/audio/transcriptions":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"text":"Voice only turn"}`)
		case "/api/v1/chat/completions":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"choices":[{"message":{"content":"Reply without screen"}}]}`)
		case "/api/v1/audio/speech":
			// Simulate a TTS failure; the turn should still be recorded.
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"error":{"message":"slow down"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv("OPENROUTER_API_KEY", "test-key")
	t.Setenv("OPENROUTER_BASE_URL", srv.URL+"/api/v1")

	transcriptDir := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"--cli", "--no-capture-screen", "--transcript-dir", transcriptDir}, Deps{
		Stdin: delayedStopStdin(t, logPath), Stdout: &stdout, Stderr: &stderr, Getenv: os.Getenv,
	})
	if code != 0 {
		t.Fatalf("exit code = %d, stdout:\n%s\nstderr:\n%s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "speech synthesis failed: OpenRouter rate-limited the request (HTTP 429): slow down") {
		t.Errorf("stderr missing TTS warning:\n%s", stderr.String())
	}
	if strings.Contains(readFile(t, logPath), "scrot") {
		t.Errorf("screenshot tool should not run when capture is disabled")
	}
	files, _ := filepath.Glob(filepath.Join(transcriptDir, "voice-tutor-system-design-*.md"))
	if len(files) != 1 {
		t.Fatalf("transcript files = %v", files)
	}
	transcript := readFile(t, files[0])
	for _, want := range []string{
		"- **Screen context:** disabled",
		"**Tutor:**",
		"> Reply without screen",
	} {
		if !strings.Contains(transcript, want) {
			t.Errorf("transcript missing %q:\n%s", want, transcript)
		}
	}
}

func chdirForTest(t *testing.T, dir string) {
	t.Helper()
	old, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("chdir %s: %v", dir, err)
	}
	t.Cleanup(func() { _ = os.Chdir(old) })
}

func TestRunReadsSecretAndConfigFromDefaultDotEnv(t *testing.T) {
	binDir, logPath, _ := isolateEnv(t)
	installFakeParecord(t, binDir)
	installFakeScrot(t, binDir)
	installFakeMpv(t, binDir)

	mock := newMockOpenRouter(t)
	mock.reply = "What is your cache invalidation strategy?"
	transcriptDir := filepath.Join(t.TempDir(), "transcripts")
	profileDir := t.TempDir()
	workDir := t.TempDir()

	dotEnv := "# local development secret\n" +
		"OPENROUTER_API_KEY='dotenv-secret-key'\n" +
		"OPENROUTER_BASE_URL=" + mock.server.URL + "/api/v1\n" +
		"VOICE_TUTOR_PROFILE_DIR='" + profileDir + "'\n" +
		"VOICE_TUTOR_TRANSCRIPT_DIR='" + transcriptDir + "'\n" +
		"export VOICE_TUTOR_MODEL=qwen/qwen4-35b-a3b # fast model\n" +
		"VOICE_TUTOR_REASONING_EFFORT=low\n"
	if err := os.WriteFile(filepath.Join(workDir, ".env"), []byte(dotEnv), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	chdirForTest(t, workDir)

	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"--cli"}, Deps{
		Stdin: delayedStopStdin(t, logPath), Stdout: &stdout, Stderr: &stderr, Getenv: os.Getenv,
	})
	if code != 0 {
		t.Fatalf("exit code = %d\nstdout:\n%s\nstderr:\n%s", code, stdout.String(), stderr.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("unexpected stderr: %s", stderr.String())
	}
	if mock.sttCalls != 1 || mock.chatCalls != 1 || mock.ttsCalls != 1 {
		t.Fatalf("calls stt=%d chat=%d tts=%d, want 1 each", mock.sttCalls, mock.chatCalls, mock.ttsCalls)
	}
	if len(mock.authHeaders) != 3 {
		t.Fatalf("auth headers = %v", mock.authHeaders)
	}
	for _, got := range mock.authHeaders {
		if got != "Bearer dotenv-secret-key" {
			t.Errorf("Authorization = %q, want value from .env", got)
		}
	}
	if mock.chatBody["model"] != "qwen/qwen4-35b-a3b" {
		t.Errorf("chat model = %v, want .env override", mock.chatBody["model"])
	}
	if reasoning := mock.chatBody["reasoning"].(map[string]any); reasoning["effort"] != "low" {
		t.Errorf("reasoning = %#v, want .env effort low", reasoning)
	}
	files, _ := filepath.Glob(filepath.Join(transcriptDir, "voice-tutor-system-design-*.md"))
	if len(files) != 1 {
		t.Fatalf("transcript files in .env transcript dir = %v", files)
	}
	// The secret from .env must never leak into terminal output or transcript.
	transcript := readFile(t, files[0])
	for name, text := range map[string]string{"stdout": stdout.String(), "stderr": stderr.String(), "transcript": transcript} {
		if strings.Contains(text, "dotenv-secret-key") {
			t.Errorf("%s leaked the API key", name)
		}
	}

	// A non-empty process environment variable beats the .env value.
	t.Setenv("OPENROUTER_API_KEY", "process-secret-key")
	before := len(mock.authHeaders)
	if err := os.WriteFile(logPath, nil, 0o644); err != nil {
		t.Fatalf("reset fake tool log: %v", err)
	}
	stdout.Reset()
	stderr.Reset()
	code = Run(context.Background(), []string{"--cli"}, Deps{
		Stdin: delayedStopStdin(t, logPath), Stdout: &stdout, Stderr: &stderr, Getenv: os.Getenv,
	})
	if code != 0 {
		t.Fatalf("second run exit = %d, stderr=%s", code, stderr.String())
	}
	after := mock.authHeaders[before:]
	if len(after) != 3 {
		t.Fatalf("second run auth headers = %v", after)
	}
	for _, got := range after {
		if got != "Bearer process-secret-key" {
			t.Errorf("process env should override .env key, got Authorization %q", got)
		}
	}
}

func TestEnvFilePrecedenceAndInfoFlags(t *testing.T) {
	isolateEnv(t)
	workDir := t.TempDir()
	envPath := filepath.Join(workDir, "custom.env")
	content := "OPENROUTER_API_KEY=file-secret-must-not-print\n" +
		"VOICE_TUTOR_MODEL=dotenv/model\n" +
		"VOICE_TUTOR_STT_MODEL=dotenv/stt\n"
	if err := os.WriteFile(envPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	show := func(t *testing.T, args []string) (map[string]any, string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		code := Run(context.Background(), append([]string{"--show-profile", "--env-file", envPath}, args...), Deps{
			Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Getenv: os.Getenv,
		})
		if code != 0 {
			t.Fatalf("exit code = %d, stderr=%s", code, stderr.String())
		}
		if strings.Contains(stdout.String(), "file-secret-must-not-print") || strings.Contains(stderr.String(), "file-secret-must-not-print") {
			t.Fatalf("--show-profile leaked the .env secret")
		}
		var out map[string]any
		if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
			t.Fatalf("invalid JSON: %v\n%s", err, stdout.String())
		}
		return out, stdout.String()
	}

	// --env-file values apply to the effective profile.
	fromFile, _ := show(t, nil)
	if fromFile["model"] != "dotenv/model" || fromFile["stt_model"] != "dotenv/stt" {
		t.Errorf("env file values not applied: model=%v stt=%v", fromFile["model"], fromFile["stt_model"])
	}

	// Process env beats the .env file, and flags beat both.
	t.Setenv("VOICE_TUTOR_MODEL", "process/model")
	fromProcess, _ := show(t, nil)
	if fromProcess["model"] != "process/model" || fromProcess["stt_model"] != "dotenv/stt" {
		t.Errorf("process env precedence failed: model=%v stt=%v", fromProcess["model"], fromProcess["stt_model"])
	}
	fromFlag, _ := show(t, []string{"--model", "flag/model"})
	if fromFlag["model"] != "flag/model" {
		t.Errorf("flag precedence failed: model=%v", fromFlag["model"])
	}

	// VOICE_TUTOR_ENV_FILE works without --env-file, and --env-file wins over it.
	t.Setenv("VOICE_TUTOR_MODEL", "")
	t.Setenv("VOICE_TUTOR_ENV_FILE", envPath)
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"--show-profile"}, Deps{
		Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Getenv: os.Getenv,
	})
	if code != 0 {
		t.Fatalf("VOICE_TUTOR_ENV_FILE run failed: %d %s", code, stderr.String())
	}
	var viaEnv map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &viaEnv); err != nil {
		t.Fatal(err)
	}
	if viaEnv["model"] != "dotenv/model" {
		t.Errorf("VOICE_TUTOR_ENV_FILE model = %v", viaEnv["model"])
	}

	otherPath := filepath.Join(workDir, "other.env")
	if err := os.WriteFile(otherPath, []byte("VOICE_TUTOR_MODEL=other/model\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	code = Run(context.Background(), []string{"--show-profile", "--env-file", otherPath}, Deps{
		Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Getenv: os.Getenv,
	})
	if code != 0 {
		t.Fatalf("flag env file run failed: %d %s", code, stderr.String())
	}
	var viaFlag map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &viaFlag); err != nil {
		t.Fatal(err)
	}
	if viaFlag["model"] != "other/model" {
		t.Errorf("--env-file should beat VOICE_TUTOR_ENV_FILE: model = %v", viaFlag["model"])
	}
}

func TestEnvFileErrors(t *testing.T) {
	isolateEnv(t)
	dir := t.TempDir()
	badPath := filepath.Join(dir, "bad.env")
	if err := os.WriteFile(badPath, []byte("OPENROUTER_API_KEY=never-print-this-secret\nNOT A VALID LINE\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		args []string
		env  map[string]string
		code int
		want string
	}{
		{"explicit missing flag", []string{"--show-profile", "--env-file", filepath.Join(dir, "missing.env")}, nil, 1, "load env file"},
		{"explicit missing env", []string{"--show-profile"}, map[string]string{"VOICE_TUTOR_ENV_FILE": filepath.Join(dir, "missing.env")}, 1, "load env file"},
		{"empty flag", []string{"--show-profile", "--env-file", ""}, nil, 2, "--env-file requires a non-empty path"},
		{"malformed file", []string{"--show-profile", "--env-file", badPath}, nil, 1, "line 2: expected KEY=VALUE"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			var stdout, stderr bytes.Buffer
			code := Run(context.Background(), tc.args, Deps{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Getenv: os.Getenv})
			if code != tc.code {
				t.Errorf("exit code = %d, want %d; stderr=%s", code, tc.code, stderr.String())
			}
			if !strings.Contains(stderr.String(), tc.want) {
				t.Errorf("stderr missing %q:\n%s", tc.want, stderr.String())
			}
			if strings.Contains(stdout.String()+stderr.String(), "never-print-this-secret") {
				t.Errorf("env file error leaked a secret")
			}
		})
	}
}

func TestPrintProfilesFormatsUserProfiles(t *testing.T) {
	var buf bytes.Buffer
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "custom.yaml"), []byte("name: Custom\ndescription: My custom profile\nsystem_prompt: hi\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	printProfiles(&buf, profile.NewLoader(dir))
	out := buf.String()
	for _, want := range []string{"system-design", "built-in", "custom", "Custom", "user:", "My custom profile"} {
		if !strings.Contains(out, want) {
			t.Errorf("list output missing %q:\n%s", want, out)
		}
	}
}
