package tutor

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vncsna/open-voice-tutor/internal/media"
	"github.com/vncsna/open-voice-tutor/internal/openrouter"
	"github.com/vncsna/open-voice-tutor/internal/profile"
)

var fakePNG = append([]byte("\x89PNG\r\n\x1a\n"), []byte(strings.Repeat("fake-png-pixels", 4))...)

type fakeClient struct {
	mu sync.Mutex

	transcribeFn func(ctx context.Context, in openrouter.TranscriptionRequest) (string, error)
	chatFn       func(ctx context.Context, in openrouter.ChatRequest) (string, error)
	chatResultFn func(ctx context.Context, in openrouter.ChatRequest) (openrouter.ChatResult, error)
	speakFn      func(ctx context.Context, in openrouter.SpeechRequest) ([]byte, error)

	transcribeReqs []openrouter.TranscriptionRequest
	chatReqs       []openrouter.ChatRequest
	speakReqs      []openrouter.SpeechRequest
}

func (f *fakeClient) Transcribe(ctx context.Context, in openrouter.TranscriptionRequest) (string, error) {
	f.mu.Lock()
	f.transcribeReqs = append(f.transcribeReqs, in)
	f.mu.Unlock()
	if f.transcribeFn != nil {
		return f.transcribeFn(ctx, in)
	}
	return "default transcript", nil
}

func (f *fakeClient) ChatCompletion(ctx context.Context, in openrouter.ChatRequest) (openrouter.ChatResult, error) {
	f.mu.Lock()
	f.chatReqs = append(f.chatReqs, in)
	f.mu.Unlock()
	if f.chatResultFn != nil {
		return f.chatResultFn(ctx, in)
	}
	if f.chatFn != nil {
		text, err := f.chatFn(ctx, in)
		return openrouter.ChatResult{Text: text, FinishReason: "stop"}, err
	}
	return openrouter.ChatResult{Text: "default reply", FinishReason: "stop"}, nil
}

func (f *fakeClient) Speak(ctx context.Context, in openrouter.SpeechRequest) ([]byte, error) {
	f.mu.Lock()
	f.speakReqs = append(f.speakReqs, in)
	f.mu.Unlock()
	if f.speakFn != nil {
		return f.speakFn(ctx, in)
	}
	return []byte("fake-mp3-audio"), nil
}

type fakeRecorder struct {
	mu       sync.Mutex
	starts   int
	path     string
	startErr error
	stopErr  error
	write    func(path string)
}

func (f *fakeRecorder) Start(ctx context.Context, path string) error {
	f.mu.Lock()
	f.starts++
	f.path = path
	f.mu.Unlock()
	if f.startErr != nil {
		return f.startErr
	}
	if f.write != nil {
		f.write(path)
	}
	return nil
}

func (f *fakeRecorder) Stop() error {
	if f.stopErr != nil {
		return f.stopErr
	}
	return nil
}

func wavBytes() []byte {
	return append([]byte("RIFF\x00\x00\x00\x00WAVEfmt "), []byte(strings.Repeat("pcm!", 20))...)
}

func pngRecorder(path string) {
	_ = os.WriteFile(path, wavBytes(), 0o600)
}

type fakePlayer struct {
	played [][]byte
	paths  []string
	err    error
}

func (f *fakePlayer) Play(ctx context.Context, path string) error {
	data, _ := os.ReadFile(path)
	f.played = append(f.played, data)
	f.paths = append(f.paths, path)
	return f.err
}

type blockingPlayer struct {
	started  chan struct{}
	canceled chan struct{}
}

func (p *blockingPlayer) Play(ctx context.Context, path string) error {
	close(p.started)
	<-ctx.Done()
	close(p.canceled)
	return ctx.Err()
}

type fakeCapturer struct {
	calls   int
	paths   []string
	warning string
	err     error
	data    []byte
	onCap   func()
}

func (f *fakeCapturer) Capture(ctx context.Context, outputPath string) (media.CaptureResult, error) {
	f.calls++
	f.paths = append(f.paths, outputPath)
	if f.onCap != nil {
		f.onCap()
	}
	if f.err != nil {
		return media.CaptureResult{Warning: f.warning}, f.err
	}
	data := f.data
	if data == nil {
		data = fakePNG
	}
	if err := os.WriteFile(outputPath, data, 0o600); err != nil {
		return media.CaptureResult{}, err
	}
	return media.CaptureResult{Warning: f.warning}, nil
}

type testHarness struct {
	engine     *Engine
	client     *fakeClient
	recorder   *fakeRecorder
	player     *fakePlayer
	capturer   *fakeCapturer
	stdout     *bytes.Buffer
	stderr     *bytes.Buffer
	profile    profile.Profile
	tempRoot   string
	transcript string
}

func newHarness(t *testing.T, mutateProfile func(*profile.Profile), configure func(*Options)) *testHarness {
	t.Helper()
	base, err := profile.NewLoader(filepath.Join(t.TempDir(), "no-profiles")).Resolve("system-design")
	if err != nil {
		t.Fatalf("load builtin profile: %v", err)
	}
	if mutateProfile != nil {
		mutateProfile(&base)
	}
	client := &fakeClient{}
	recorder := &fakeRecorder{write: pngRecorder}
	player := &fakePlayer{}
	capturer := &fakeCapturer{}
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	tempRoot := t.TempDir()
	transcriptDir := t.TempDir()

	opts := Options{
		Profile:          base,
		Client:           client,
		Recorder:         recorder,
		Player:           player,
		Capturer:         capturer,
		Stdin:            strings.NewReader("\n\n"),
		Stdout:           stdout,
		Stderr:           stderr,
		ScreenshotTool:   "auto",
		ScreenshotTarget: "active",
		TranscriptDir:    transcriptDir,
		TempRoot:         tempRoot,
		Now:              newTestClock(time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)),
	}
	if configure != nil {
		configure(&opts)
	}
	eng, err := New(opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return &testHarness{
		engine: eng, client: client, recorder: recorder, player: player, capturer: capturer,
		stdout: stdout, stderr: stderr, profile: base, tempRoot: tempRoot, transcript: opts.TranscriptDir,
	}
}

func newTestClock(start time.Time) func() time.Time {
	cur := start
	return func() time.Time {
		t := cur
		cur = cur.Add(time.Second)
		return t
	}
}

func (h *testHarness) transcriptFiles(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(h.transcript, "*.md"))
	if err != nil {
		t.Fatalf("glob transcripts: %v", err)
	}
	return files
}

func (h *testHarness) readTranscript(t *testing.T) string {
	t.Helper()
	files := h.transcriptFiles(t)
	if len(files) != 1 {
		t.Fatalf("transcript files = %v, want exactly 1", files)
	}
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatalf("read transcript: %v", err)
	}
	return string(data)
}

func (h *testHarness) assertTempClean(t *testing.T) {
	t.Helper()
	entries, err := os.ReadDir(h.tempRoot)
	if err != nil {
		t.Fatalf("read temp root: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("temporary turn files were not cleaned up: %v", entries)
	}
}

func userParts(t *testing.T, msgs []openrouter.ChatMessage) (string, []openrouter.ContentPart) {
	t.Helper()
	if len(msgs) == 0 {
		t.Fatal("no messages")
	}
	last := msgs[len(msgs)-1]
	if last.Role != "user" {
		t.Fatalf("last role = %q", last.Role)
	}
	if text, ok := last.Content.(string); ok {
		return text, nil
	}
	parts, ok := last.Content.([]openrouter.ContentPart)
	if !ok {
		t.Fatalf("unexpected user content type %T", last.Content)
	}
	return "", parts
}

func TestRunSingleTurnWithScreenshot(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.client.transcribeFn = func(ctx context.Context, in openrouter.TranscriptionRequest) (string, error) {
		info, err := os.Stat(in.AudioPath)
		if err != nil || info.Size() <= 44 {
			t.Errorf("recording missing or empty at transcription time: %v, %v", info, err)
		}
		return "  We put a load balancer in front of the API.  ", nil
	}
	const reply = "How do you handle a failed health check?"
	h.client.chatFn = func(ctx context.Context, in openrouter.ChatRequest) (string, error) {
		return "  " + reply + "  ", nil
	}

	if err := h.engine.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}

	// STT request.
	if len(h.client.transcribeReqs) != 1 {
		t.Fatalf("transcribe calls = %d, want 1", len(h.client.transcribeReqs))
	}
	sttReq := h.client.transcribeReqs[0]
	if sttReq.Model != h.profile.STTModel {
		t.Errorf("STT model = %q, want %q", sttReq.Model, h.profile.STTModel)
	}
	if !strings.HasPrefix(sttReq.AudioPath, h.tempRoot) {
		t.Errorf("recording path %q not under temp root %q", sttReq.AudioPath, h.tempRoot)
	}

	// Chat request: system prompt + multiline user content with a base64 PNG.
	if len(h.client.chatReqs) != 1 {
		t.Fatalf("chat calls = %d, want 1", len(h.client.chatReqs))
	}
	chatReq := h.client.chatReqs[0]
	if chatReq.Model != h.profile.Model {
		t.Errorf("chat model = %q, want %q", chatReq.Model, h.profile.Model)
	}
	if chatReq.ReasoningEffort != "none" || chatReq.MaxTokens != 1200 {
		t.Errorf("chat generation settings: reasoning=%q max_tokens=%d", chatReq.ReasoningEffort, chatReq.MaxTokens)
	}
	if chatReq.Temperature == nil || *chatReq.Temperature != 0.4 {
		t.Errorf("temperature = %v", chatReq.Temperature)
	}
	if len(chatReq.Messages) != 2 {
		t.Fatalf("messages len = %d, want 2", len(chatReq.Messages))
	}
	if chatReq.Messages[0].Role != "system" || chatReq.Messages[0].Content != h.profile.EffectiveSystemPrompt() {
		t.Errorf("system message = %+v", chatReq.Messages[0])
	}
	if systemText, _ := chatReq.Messages[0].Content.(string); !strings.Contains(systemText, "always reply in English") {
		t.Errorf("system message missing reply-language requirement:\n%s", systemText)
	}
	text, parts := userParts(t, chatReq.Messages)
	if text != "" {
		t.Errorf("multimodal user content should be parts, got string %q", text)
	}
	if len(parts) != 2 || parts[0].Type != "text" || parts[0].Text != "We put a load balancer in front of the API." {
		t.Fatalf("text part = %+v", parts)
	}
	wantURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(fakePNG)
	if parts[1].Type != "image_url" || parts[1].ImageURL == nil || parts[1].ImageURL.URL != wantURL {
		t.Errorf("image part = %+v, want data URL (truncated): %.60s", parts[1], wantURL)
	}

	// Speech request and playback.
	if len(h.client.speakReqs) != 1 {
		t.Fatalf("speak calls = %d, want 1", len(h.client.speakReqs))
	}
	speechReq := h.client.speakReqs[0]
	if speechReq.Model != h.profile.TTSModel || speechReq.Text != reply || speechReq.Voice != h.profile.Voice || speechReq.PromptDriven {
		t.Errorf("speech request = %+v", speechReq)
	}
	if len(h.player.played) != 1 || string(h.player.played[0]) != "fake-mp3-audio" {
		t.Errorf("played audio = %q", h.player.played)
	}
	if strings.Contains(strings.Join(h.player.paths, " "), "reply.mp3") == false {
		t.Errorf("player paths = %v", h.player.paths)
	}
	if h.stderr.Len() != 0 {
		t.Errorf("unexpected stderr: %s", h.stderr.String())
	}
	out := h.stdout.String()
	for _, want := range []string{
		"Voice Tutor — System Design Tutor",
		"System Design Tutor",
		"Screen context: on (auto, target: active)",
		strings.Repeat("━", turnRuleWidth) + "\nTurn 1\n" + strings.Repeat("━", turnRuleWidth),
		"You: We put a load balancer in front of the API.",
		"Asking qwen/qwen3-vl-235b-a22b-instruct (screen attached)…",
		"Tutor: " + reply,
		"Speaking with qwen/qwen-audio-3.1-tts-flash…",
		"Playing audio (synthesized in ",
		strings.Repeat("─", turnRuleWidth),
		"Transcript saved to",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout missing %q:\n%s", want, out)
		}
	}

	// Temp files are gone, transcript exists with the active profile label.
	h.assertTempClean(t)
	files := h.transcriptFiles(t)
	if len(files) != 1 {
		t.Fatalf("transcript files = %v", files)
	}
	if got, want := filepath.Base(files[0]), "voice-tutor-system-design-20261226-120000.md"; got != want {
		t.Errorf("transcript filename = %q, want %q", got, want)
	}
	transcript := h.readTranscript(t)
	for _, want := range []string{
		"# Voice Tutor Transcript",
		"- **Profile:** System Design Tutor (`system-design`)",
		"- **LLM model:** `qwen/qwen3-vl-235b-a22b-instruct`",
		"- **STT model:** `openai/whisper-large-v3`",
		"- **TTS model:** `qwen/qwen-audio-3.1-tts-flash`",
		"- **Screen context:** enabled (auto, target: active)",
		"- **Turns:** 1",
		"## Turn 1 — 12:00:01",
		"**You:**\n\n> We put a load balancer in front of the API.",
		"**Tutor (screenshot attached):**\n\n> " + reply,
	} {
		if !strings.Contains(transcript, want) {
			t.Errorf("transcript missing %q:\n%s", want, transcript)
		}
	}
}

func TestCommandModeEmitsProgressAndSaves(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	commands := make(chan struct{}, 2)
	commands <- struct{}{}
	commands <- struct{}{}
	var events []string
	ready := 0
	h := newHarness(t, nil, func(o *Options) {
		o.Commands = commands
		o.Observe = func(e Event) {
			if e.Kind == "status" {
				events = append(events, e.Text)
				if e.Text == "ready" {
					ready++
					if ready == 2 {
						cancel()
					}
				}
			} else {
				events = append(events, e.Kind)
			}
		}
	})
	if err := h.engine.Run(ctx); err != nil {
		t.Fatal(err)
	}
	want := []string{"ready", "recording", "transcribing", "user", "thinking", "assistant", "speaking", "ready"}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("events = %v, want %v", events, want)
	}
	if h.engine.TranscriptPath() == "" {
		t.Fatal("missing transcript path")
	}
}

func TestCommandStopsSpeakingPlayback(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	commands := make(chan struct{}, 4)
	commands <- struct{}{} // start recording
	commands <- struct{}{} // stop recording
	player := &blockingPlayer{started: make(chan struct{}), canceled: make(chan struct{})}
	ready := 0
	h := newHarness(t, nil, func(o *Options) {
		o.Commands = commands
		o.Player = player
		o.Observe = func(e Event) {
			if e.Kind == "status" && e.Text == "ready" {
				ready++
				if ready == 2 {
					cancel()
				}
			}
		}
	})
	done := make(chan error, 1)
	go func() { done <- h.engine.Run(ctx) }()

	select {
	case <-player.started:
	case <-time.After(2 * time.Second):
		t.Fatal("engine never started playback")
	}
	commands <- struct{}{} // stop speaking
	select {
	case <-player.canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("speaking playback was not stopped")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after stopping playback")
	}
	if h.stderr.Len() != 0 {
		t.Errorf("stopping playback should not report an error: %s", h.stderr.String())
	}
	if !strings.Contains(h.readTranscript(t), "> default reply") {
		t.Error("interrupted reply should still be saved")
	}
	h.assertTempClean(t)
}

func TestCommandStopsSpeechSynthesis(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	commands := make(chan struct{}, 4)
	commands <- struct{}{} // start recording
	commands <- struct{}{} // stop recording
	speakStarted := make(chan struct{})
	ready := 0
	h := newHarness(t, nil, func(o *Options) {
		o.Commands = commands
		o.Observe = func(e Event) {
			if e.Kind == "status" && e.Text == "ready" {
				ready++
				if ready == 2 {
					cancel()
				}
			}
		}
	})
	h.client.speakFn = func(ctx context.Context, in openrouter.SpeechRequest) ([]byte, error) {
		close(speakStarted)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	done := make(chan error, 1)
	go func() { done <- h.engine.Run(ctx) }()

	select {
	case <-speakStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("engine never started speech synthesis")
	}
	commands <- struct{}{} // stop speaking
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after stopping speech synthesis")
	}
	if len(h.player.played) != 0 {
		t.Error("stopped speech should not be played")
	}
	if h.stderr.Len() != 0 {
		t.Errorf("stopping speech should not report an error: %s", h.stderr.String())
	}
	if !strings.Contains(h.readTranscript(t), "> default reply") {
		t.Error("reply should still be saved when speech is stopped")
	}
	h.assertTempClean(t)
}

func TestRunMultiTurnKeepsHistoryTextOnly(t *testing.T) {
	h := newHarness(t, nil, nil)
	inputs := []string{"First explanation", "Second explanation"}
	replies := []string{"First question?", "Second question?"}
	sttCall, chatCall := 0, 0
	h.client.transcribeFn = func(ctx context.Context, in openrouter.TranscriptionRequest) (string, error) {
		out := inputs[sttCall]
		sttCall++
		return out, nil
	}
	h.client.chatFn = func(ctx context.Context, in openrouter.ChatRequest) (string, error) {
		out := replies[chatCall]
		chatCall++
		return out, nil
	}

	opts := Options{Stdin: strings.NewReader("\n\n\n\n")}
	// Build a fresh harness sharing the configured fakes.
	h2 := newHarness(t, nil, func(o *Options) { o.Stdin = opts.Stdin })
	h2.client = h.client
	h2.engine.opts.Client = h.client
	h2.engine.opts.Stdout = h.stdout
	h2.engine.opts.Stderr = h.stderr
	// Use h2's transcript/temp roots for cleanup checks.
	if err := h2.engine.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if len(h.client.chatReqs) != 2 {
		t.Fatalf("chat calls = %d, want 2", len(h.client.chatReqs))
	}
	second := h.client.chatReqs[1].Messages
	if len(second) != 4 {
		t.Fatalf("second chat messages len = %d, want 4: %+v", len(second), second)
	}
	if second[0].Role != "system" || second[1].Role != "user" || second[1].Content != "First explanation" {
		t.Errorf("history user message = %+v", second[1])
	}
	if second[2].Role != "assistant" || second[2].Content != "First question?" {
		t.Errorf("history assistant message = %+v", second[2])
	}
	// Previous turn's screenshot must not be re-sent; only current turn has image parts.
	text, parts := userParts(t, second)
	if text != "" || len(parts) != 2 || parts[0].Text != "Second explanation" {
		t.Errorf("current user message = text %q parts %+v", text, parts)
	}
	for _, msg := range second[1:3] {
		if _, isString := msg.Content.(string); !isString {
			t.Errorf("history message carried non-text content: %#v", msg.Content)
		}
	}
	if len(h.client.speakReqs) != 2 || len(h2.player.played) != 2 {
		t.Errorf("speak=%d played=%d, want 2 each", len(h.client.speakReqs), len(h2.player.played))
	}
	h2.assertTempClean(t)
	transcript := h2.readTranscript(t)
	if !strings.Contains(transcript, "- **Turns:** 2") || !strings.Contains(transcript, "## Turn 2 —") {
		t.Errorf("transcript missing second turn:\n%s", transcript)
	}
	if strings.Count(transcript, "**Tutor (screenshot attached):**") != 2 {
		t.Errorf("expected two attached-screenshot labels:\n%s", transcript)
	}
}

func TestRunEmptyTranscriptIgnored(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.client.transcribeFn = func(ctx context.Context, in openrouter.TranscriptionRequest) (string, error) {
		return "   \n\t ", nil
	}
	if err := h.engine.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(h.client.chatReqs) != 0 || len(h.client.speakReqs) != 0 || len(h.player.played) != 0 {
		t.Errorf("LLM/TTS/player should not run for empty transcript: chat=%d speak=%d player=%d",
			len(h.client.chatReqs), len(h.client.speakReqs), len(h.player.played))
	}
	if !strings.Contains(h.stdout.String(), "No speech detected; turn ignored.") {
		t.Errorf("stdout = %s", h.stdout.String())
	}
	// Screenshot was captured right after speech, then discarded with the turn dir.
	if h.capturer.calls != 1 {
		t.Errorf("capturer calls = %d, want 1", h.capturer.calls)
	}
	h.assertTempClean(t)
	transcript := h.readTranscript(t)
	for _, want := range []string{
		"- **Profile:** System Design Tutor (`system-design`)",
		"- **Turns:** 0",
		"_No conversation recorded._",
	} {
		if !strings.Contains(transcript, want) {
			t.Errorf("transcript missing %q:\n%s", want, transcript)
		}
	}
	if strings.Contains(transcript, "No speech") {
		t.Errorf("ignored empty transcript should not be recorded:\n%s", transcript)
	}
}

func TestRunScreenshotFailureContinuesVoiceOnly(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.capturer.err = errors.New("scrot failed: cannot open display")
	h.capturer.warning = "falling back"
	h.client.transcribeFn = func(ctx context.Context, in openrouter.TranscriptionRequest) (string, error) {
		return "Voice only explanation", nil
	}
	if err := h.engine.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(h.client.chatReqs) != 1 {
		t.Fatalf("chat calls = %d, want 1", len(h.client.chatReqs))
	}
	text, parts := userParts(t, h.client.chatReqs[0].Messages)
	if text != "Voice only explanation" || parts != nil {
		t.Errorf("chat user content should be plain text, got text=%q parts=%+v", text, parts)
	}
	errOut := h.stderr.String()
	for _, want := range []string{"falling back", "continuing voice-only", "scrot failed"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr missing %q:\n%s", want, errOut)
		}
	}
	if len(h.client.speakReqs) != 1 || len(h.player.played) != 1 {
		t.Errorf("voice-only turn should still get a spoken reply")
	}
	transcript := h.readTranscript(t)
	if !strings.Contains(transcript, "**Tutor (voice only; screenshot unavailable):**") {
		t.Errorf("transcript missing voice-only label:\n%s", transcript)
	}
	if strings.Contains(transcript, "screenshot attached") {
		t.Errorf("transcript should not claim a screenshot:\n%s", transcript)
	}
	h.assertTempClean(t)
}

func TestRunScreenshotWarningStillAttaches(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.capturer.warning = "could not determine the active window on Wayland; capturing the full screen"
	if err := h.engine.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.Contains(h.stderr.String(), "capturing the full screen") {
		t.Errorf("stderr = %s", h.stderr.String())
	}
	_, parts := userParts(t, h.client.chatReqs[0].Messages)
	if len(parts) != 2 {
		t.Errorf("screenshot should still be attached: %+v", parts)
	}
	if !strings.Contains(h.readTranscript(t), "**Tutor (screenshot attached):**") {
		t.Errorf("transcript should show attached screenshot")
	}
}

func TestRunCaptureDisabledByProfile(t *testing.T) {
	h := newHarness(t, func(p *profile.Profile) { p.CaptureScreen = false }, nil)
	if err := h.engine.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if h.capturer.calls != 0 {
		t.Errorf("capturer calls = %d, want 0 when capture_screen is false", h.capturer.calls)
	}
	text, parts := userParts(t, h.client.chatReqs[0].Messages)
	if text != "default transcript" || parts != nil {
		t.Errorf("user content = text %q parts %+v", text, parts)
	}
	transcript := h.readTranscript(t)
	if !strings.Contains(transcript, "- **Screen context:** disabled") || !strings.Contains(transcript, "**Tutor:**") {
		t.Errorf("transcript:\n%s", transcript)
	}
}

func TestRunScreenshotReadFailureContinuesVoiceOnly(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.capturer.data = []byte("this is definitely not an image file")
	if err := h.engine.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.Contains(h.stderr.String(), "not a recognized image") {
		t.Errorf("stderr = %s", h.stderr.String())
	}
	text, parts := userParts(t, h.client.chatReqs[0].Messages)
	if parts != nil || text == "" {
		t.Errorf("expected plain-text user message, got %q %+v", text, parts)
	}
	h.assertTempClean(t)
}

func TestRunTTSFailureStillRecordsReplyAndHistory(t *testing.T) {
	h := newHarness(t, nil, func(o *Options) { o.Stdin = strings.NewReader("\n\n\n\n") })
	speakCalls := 0
	h.client.speakFn = func(ctx context.Context, in openrouter.SpeechRequest) ([]byte, error) {
		speakCalls++
		if speakCalls == 1 {
			return nil, errors.New("tts upstream exploded")
		}
		return []byte("mp3"), nil
	}
	chatCalls := 0
	h.client.chatFn = func(ctx context.Context, in openrouter.ChatRequest) (string, error) {
		chatCalls++
		return "reply " + string(rune('0'+chatCalls)), nil
	}
	if err := h.engine.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(h.client.chatReqs) != 2 || len(h.player.played) != 1 {
		t.Fatalf("chat=%d played=%d, want 2 and 1", len(h.client.chatReqs), len(h.player.played))
	}
	// The first assistant reply must be in history even though its audio failed.
	if msgs := h.client.chatReqs[1].Messages; len(msgs) != 4 || msgs[2].Content != "reply 1" {
		t.Errorf("history after TTS failure = %+v", msgs)
	}
	if !strings.Contains(h.stderr.String(), "speech synthesis failed: tts upstream exploded") {
		t.Errorf("stderr = %s", h.stderr.String())
	}
	transcript := h.readTranscript(t)
	if !strings.Contains(transcript, "> reply 1") || !strings.Contains(transcript, "> reply 2") {
		t.Errorf("transcript should keep both replies:\n%s", transcript)
	}
	h.assertTempClean(t)
}

func TestRunLLMFailureRecordsUserButDoesNotPolluteHistory(t *testing.T) {
	h := newHarness(t, nil, func(o *Options) { o.Stdin = strings.NewReader("\n\n\n\n") })
	sttCalls := 0
	h.client.transcribeFn = func(ctx context.Context, in openrouter.TranscriptionRequest) (string, error) {
		sttCalls++
		if sttCalls == 1 {
			return "Stuck explanation", nil
		}
		return "Next explanation", nil
	}
	chatCalls := 0
	h.client.chatFn = func(ctx context.Context, in openrouter.ChatRequest) (string, error) {
		chatCalls++
		if chatCalls == 1 {
			return "", errors.New("OpenRouter server error (HTTP 500)")
		}
		return "Recovered reply", nil
	}
	if err := h.engine.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(h.client.chatReqs) != 2 {
		t.Fatalf("chat calls = %d, want 2", len(h.client.chatReqs))
	}
	if msgs := h.client.chatReqs[1].Messages; len(msgs) != 2 {
		t.Errorf("failed exchange leaked into history: %+v", msgs)
	}
	if len(h.client.speakReqs) != 1 || len(h.player.played) != 1 {
		t.Errorf("only the successful reply should be spoken")
	}
	if !strings.Contains(h.stderr.String(), "tutor request failed: OpenRouter server error") {
		t.Errorf("stderr = %s", h.stderr.String())
	}
	transcript := h.readTranscript(t)
	for _, want := range []string{
		"- **Turns:** 2",
		"> Stuck explanation",
		"_No reply recorded (tutor request failed)._",
		"## Turn 2 —",
		"> Recovered reply",
	} {
		if !strings.Contains(transcript, want) {
			t.Errorf("transcript missing %q:\n%s", want, transcript)
		}
	}
}

func TestRunRecorderStartFailureContinuesSession(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.recorder.startErr = errors.New("start parecord: executable file not found")
	if err := h.engine.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(h.client.transcribeReqs) != 0 || h.capturer.calls != 0 {
		t.Errorf("client/capturer called despite recorder failure")
	}
	if !strings.Contains(h.stderr.String(), "could not start recording") {
		t.Errorf("stderr = %s", h.stderr.String())
	}
	if !strings.Contains(h.readTranscript(t), "_No conversation recorded._") {
		t.Errorf("expected empty transcript to be saved")
	}
	h.assertTempClean(t)
}

func TestRunShortRecordingIgnored(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.recorder.write = func(path string) {
		_ = os.WriteFile(path, []byte("RIFF0000WAVEfmt "), 0o600) // header only, <= 44 bytes
	}
	if err := h.engine.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(h.client.transcribeReqs) != 0 || h.capturer.calls != 0 {
		t.Errorf("short recording should not be transcribed or captured")
	}
	if !strings.Contains(h.stderr.String(), "recording too short; turn ignored") {
		t.Errorf("stderr = %s", h.stderr.String())
	}
	h.assertTempClean(t)
}

func TestRunSilentRecordingIgnoredBeforeSTTAndScreenshot(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.recorder.write = func(path string) {
		// One second of digital silence: valid WAV, but no speech.
		_ = os.WriteFile(path, pcmWAV(16000, make([]int16, 16000)), 0o600)
	}
	if err := h.engine.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(h.client.transcribeReqs) != 0 || len(h.client.chatReqs) != 0 || len(h.client.speakReqs) != 0 {
		t.Errorf("silent recording should not reach STT/LLM/TTS: stt=%d chat=%d tts=%d",
			len(h.client.transcribeReqs), len(h.client.chatReqs), len(h.client.speakReqs))
	}
	if h.capturer.calls != 0 {
		t.Errorf("silent recording should not trigger a screenshot, capturer calls = %d", h.capturer.calls)
	}
	if !strings.Contains(h.stdout.String(), "No speech detected; turn ignored.") {
		t.Errorf("stdout = %s", h.stdout.String())
	}
	if h.stderr.Len() != 0 {
		t.Errorf("unexpected stderr: %s", h.stderr.String())
	}
	transcript := h.readTranscript(t)
	if !strings.Contains(transcript, "_No conversation recorded._") || strings.Contains(transcript, "silence") {
		t.Errorf("silent turn should not be recorded:\n%s", transcript)
	}
	h.assertTempClean(t)
}

func TestRunRecorderStopFailureIgnored(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.recorder.stopErr = errors.New("parecord: exit status 1")
	if err := h.engine.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(h.client.transcribeReqs) != 0 || len(h.client.chatReqs) != 0 {
		t.Errorf("turn should be skipped when recording fails")
	}
	if !strings.Contains(h.stderr.String(), "recording failed: parecord: exit status 1") {
		t.Errorf("stderr = %s", h.stderr.String())
	}
	h.assertTempClean(t)
}

func TestRunPlaybackFailureContinues(t *testing.T) {
	h := newHarness(t, nil, func(o *Options) { o.Stdin = strings.NewReader("\n\n\n\n") })
	h.player.err = errors.New("mpv: no audio device")
	if err := h.engine.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(h.client.chatReqs) != 2 {
		t.Errorf("playback failures should not stop the session; chat calls = %d", len(h.client.chatReqs))
	}
	if !strings.Contains(h.stderr.String(), "audio playback failed: mpv: no audio device") {
		t.Errorf("stderr = %s", h.stderr.String())
	}
	if strings.Count(h.readTranscript(t), "**Tutor (screenshot attached):**") != 2 {
		t.Errorf("both turns should be recorded")
	}
}

func TestRunSTTFailureContinuesToNextTurn(t *testing.T) {
	h := newHarness(t, nil, func(o *Options) { o.Stdin = strings.NewReader("\n\n\n\n") })
	sttCalls := 0
	h.client.transcribeFn = func(ctx context.Context, in openrouter.TranscriptionRequest) (string, error) {
		sttCalls++
		if sttCalls == 1 {
			return "", errors.New("OpenRouter rate-limited the request (HTTP 429)")
		}
		return "Second try works", nil
	}
	if err := h.engine.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(h.client.chatReqs) != 1 || len(h.client.transcribeReqs) != 2 {
		t.Errorf("stt=%d chat=%d, want 2 and 1", len(h.client.transcribeReqs), len(h.client.chatReqs))
	}
	if !strings.Contains(h.stderr.String(), "transcription failed: OpenRouter rate-limited") {
		t.Errorf("stderr = %s", h.stderr.String())
	}
	transcript := h.readTranscript(t)
	if !strings.Contains(transcript, "- **Turns:** 1") || strings.Contains(transcript, "rate-limited") {
		t.Errorf("failed STT turn should not be in transcript:\n%s", transcript)
	}
}

type signalReader struct {
	r       io.Reader
	once    sync.Once
	started chan struct{}
}

func (s *signalReader) Read(p []byte) (int, error) {
	s.once.Do(func() { close(s.started) })
	return s.r.Read(p)
}

func TestRunContinuesTruncatedReply(t *testing.T) {
	h := newHarness(t, nil, nil)
	chatCalls := 0
	firstPart := "Wait — let's check if"
	secondPart := "check if the expected output matches, then [[0,5], [1,3], [2,4]] is also valid."
	fullReply := "Wait — let's check if the expected output matches, then [[0,5], [1,3], [2,4]] is also valid."
	h.client.chatResultFn = func(ctx context.Context, in openrouter.ChatRequest) (openrouter.ChatResult, error) {
		chatCalls++
		if chatCalls == 1 {
			return openrouter.ChatResult{Text: firstPart, FinishReason: "length"}, nil
		}
		return openrouter.ChatResult{Text: secondPart, FinishReason: "stop"}, nil
	}
	if err := h.engine.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(h.client.chatReqs) != 2 {
		t.Fatalf("chat calls = %d, want 2 (initial + continuation)", len(h.client.chatReqs))
	}
	second := h.client.chatReqs[1]
	if len(second.Messages) != 4 {
		t.Fatalf("continuation messages len = %d, want 4: %+v", len(second.Messages), second.Messages)
	}
	if second.Messages[2].Role != "assistant" || second.Messages[2].Content != firstPart {
		t.Errorf("continuation partial assistant = %+v", second.Messages[2])
	}
	if second.Messages[3].Role != "user" || second.Messages[3].Content != continuationPrompt {
		t.Errorf("continuation prompt = %+v", second.Messages[3])
	}
	if second.MaxTokens != 1200 || second.Model != h.profile.Model {
		t.Errorf("continuation should retain generation settings, got model=%q max_tokens=%d", second.Model, second.MaxTokens)
	}
	if len(h.client.speakReqs) != 1 || h.client.speakReqs[0].Text != fullReply {
		t.Errorf("TTS should speak the complete stitched reply, got %+v", h.client.speakReqs)
	}
	if !strings.Contains(h.stdout.String(), "Reply hit the output limit; continuing…") {
		t.Errorf("stdout missing continuation notice:\n%s", h.stdout.String())
	}
	if h.stderr.Len() != 0 {
		t.Errorf("unexpected stderr: %s", h.stderr.String())
	}
	transcript := h.readTranscript(t)
	for _, want := range []string{
		"- **Turns:** 1",
		"> " + fullReply,
	} {
		if !strings.Contains(transcript, want) {
			t.Errorf("transcript missing %q:\n%s", want, transcript)
		}
	}
}

func TestRunContinuesMultipleTimesUpToLimit(t *testing.T) {
	h := newHarness(t, nil, nil)
	parts := []string{"Part one.", "Part two.", "Part three.", "Part four."}
	chatCalls := 0
	h.client.chatResultFn = func(ctx context.Context, in openrouter.ChatRequest) (openrouter.ChatResult, error) {
		idx := chatCalls
		chatCalls++
		text := parts[idx]
		return openrouter.ChatResult{Text: text, FinishReason: "length"}, nil
	}
	if err := h.engine.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(h.client.chatReqs) != 1+maxChatContinuations {
		t.Fatalf("chat calls = %d, want %d", len(h.client.chatReqs), 1+maxChatContinuations)
	}
	wantReply := "Part one. Part two. Part three. Part four."
	if len(h.client.speakReqs) != 1 || h.client.speakReqs[0].Text != wantReply {
		t.Errorf("spoken reply = %+v, want %q", h.client.speakReqs, wantReply)
	}
	if !strings.Contains(h.stderr.String(), "reply may still be truncated after 3 continuation attempts") {
		t.Errorf("stderr missing final truncation warning: %s", h.stderr.String())
	}
	if !strings.Contains(h.readTranscript(t), "> "+wantReply) {
		t.Errorf("transcript missing assembled reply")
	}
}

func TestRunContinuationFailureKeepsPartialReply(t *testing.T) {
	h := newHarness(t, nil, nil)
	chatCalls := 0
	h.client.chatResultFn = func(ctx context.Context, in openrouter.ChatRequest) (openrouter.ChatResult, error) {
		chatCalls++
		if chatCalls == 1 {
			return openrouter.ChatResult{Text: "Partial answer", FinishReason: "length"}, nil
		}
		return openrouter.ChatResult{}, errors.New("continuation upstream failed")
	}
	if err := h.engine.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(h.client.chatReqs) != 2 {
		t.Fatalf("chat calls = %d, want 2", len(h.client.chatReqs))
	}
	if len(h.client.speakReqs) != 1 || h.client.speakReqs[0].Text != "Partial answer" {
		t.Errorf("partial reply should still be spoken, got %+v", h.client.speakReqs)
	}
	if !strings.Contains(h.stderr.String(), "could not continue truncated reply: continuation upstream failed") {
		t.Errorf("stderr = %s", h.stderr.String())
	}
	transcript := h.readTranscript(t)
	if !strings.Contains(transcript, "> Partial answer") || !strings.Contains(transcript, "- **Turns:** 1") {
		t.Errorf("transcript should preserve the partial reply:\n%s", transcript)
	}
}

func TestAppendContinuation(t *testing.T) {
	cases := []struct {
		name, existing, next, want string
	}{
		{"overlap words", "Because COUNT", "COUNT(c.post_id) counts likes.", "Because COUNT(c.post_id) counts likes."},
		{"overlap sentence", "Let's check if the expected output", "expected output is valid.", "Let's check if the expected output is valid."},
		{"word boundary fallback", "Wait — let's check if", "the expected output matches.", "Wait — let's check if the expected output matches."},
		{"parenthesis after word", "The result is", "(c.post_id)", "The result is (c.post_id)"},
		{"closing punctuation attached", "The result is (", "c.post_id)", "The result is (c.post_id)"},
		{"closing punctuation", "The value is 42", ". Next question.", "The value is 42. Next question."},
		{"empty existing", "", "continued", "continued"},
		{"empty next", "existing", "   ", "existing"},
		{"trims whitespace", "existing text   \n", "  continued text", "existing text continued text"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := appendContinuation(tc.existing, tc.next); got != tc.want {
				t.Errorf("appendContinuation(%q, %q) = %q, want %q", tc.existing, tc.next, got, tc.want)
			}
		})
	}
}

func TestRunContextCancelWhileWaitingSavesTranscript(t *testing.T) {
	h := newHarness(t, nil, nil)
	pr, pw := io.Pipe()
	defer pw.Close()
	sr := &signalReader{r: pr, started: make(chan struct{})}
	h.engine.opts.Stdin = sr
	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan error, 1)
	go func() { done <- h.engine.Run(ctx) }()
	select {
	case <-sr.started:
	case <-time.After(2 * time.Second):
		t.Fatal("engine never started reading stdin")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run after cancel: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return promptly after context cancellation")
	}
	_ = pw.Close()
	transcript := h.readTranscript(t)
	if !strings.Contains(transcript, "- **Turns:** 0") {
		t.Errorf("transcript should be saved on cancel:\n%s", transcript)
	}
}

func TestRunContextCancelDuringLLMPreservesUserTurn(t *testing.T) {
	h := newHarness(t, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	entered := make(chan struct{})
	h.client.chatFn = func(ctx context.Context, in openrouter.ChatRequest) (string, error) {
		close(entered)
		<-ctx.Done()
		return "", ctx.Err()
	}
	h.client.transcribeFn = func(ctx context.Context, in openrouter.TranscriptionRequest) (string, error) {
		return "My design has a single database.", nil
	}
	done := make(chan error, 1)
	go func() { done <- h.engine.Run(ctx) }()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("engine never reached the chat request")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run after cancel: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after canceling chat")
	}
	if len(h.client.speakReqs) != 0 || len(h.player.played) != 0 {
		t.Errorf("TTS/playback should not run after cancel")
	}
	if strings.Contains(h.stderr.String(), "tutor request failed") {
		t.Errorf("context cancellation should not be reported as a request error: %s", h.stderr.String())
	}
	transcript := h.readTranscript(t)
	for _, want := range []string{
		"- **Turns:** 1",
		"> My design has a single database.",
		"_No reply recorded._",
	} {
		if !strings.Contains(transcript, want) {
			t.Errorf("transcript missing %q:\n%s", want, transcript)
		}
	}
	h.assertTempClean(t)
}

func TestRunContextCancelDuringRecording(t *testing.T) {
	h := newHarness(t, nil, nil)
	// Use a pipe so the second read (waiting for stop) blocks in the engine.
	pr, pw := io.Pipe()
	defer pw.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	h.engine.opts.Stdin = pr
	go func() { done <- h.engine.Run(ctx) }()

	if _, err := pw.Write([]byte("\n")); err != nil {
		t.Fatalf("write start newline: %v", err)
	}
	// Wait until the recorder has started.
	deadline := time.Now().Add(2 * time.Second)
	for {
		h.recorder.mu.Lock()
		starts := h.recorder.starts
		h.recorder.mu.Unlock()
		if starts == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("recorder was never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run after cancel during recording: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after cancel during recording")
	}
	if len(h.client.transcribeReqs) != 0 {
		t.Errorf("canceled recording should not be transcribed")
	}
	h.assertTempClean(t)
	if !strings.Contains(h.readTranscript(t), "- **Turns:** 0") {
		t.Errorf("transcript should be saved")
	}
}

func TestRunEOFWhileRecordingProcessesPartialTurn(t *testing.T) {
	h := newHarness(t, nil, func(o *Options) { o.Stdin = strings.NewReader("\n") })
	h.client.transcribeFn = func(ctx context.Context, in openrouter.TranscriptionRequest) (string, error) {
		return "Partial turn at EOF", nil
	}
	if err := h.engine.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(h.client.transcribeReqs) != 1 || len(h.client.chatReqs) != 1 {
		t.Fatalf("stt=%d chat=%d, want 1 each", len(h.client.transcribeReqs), len(h.client.chatReqs))
	}
	if !strings.Contains(h.readTranscript(t), "> Partial turn at EOF") {
		t.Errorf("partial turn missing from transcript")
	}
}

func TestRunImmediateEOF(t *testing.T) {
	h := newHarness(t, nil, func(o *Options) { o.Stdin = strings.NewReader("") })
	if err := h.engine.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(h.recorder.paths()) != 0 {
		t.Errorf("recorder should not start on immediate EOF")
	}
	if !strings.Contains(h.readTranscript(t), "_No conversation recorded._") {
		t.Errorf("empty transcript missing")
	}
}

func (f *fakeRecorder) paths() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.path == "" {
		return nil
	}
	return []string{f.path}
}

func TestNewValidatesDependencies(t *testing.T) {
	base := []struct {
		name string
		mod  func(*Options)
	}{
		{"client", func(o *Options) { o.Client = nil }},
		{"recorder", func(o *Options) { o.Recorder = nil }},
		{"player", func(o *Options) { o.Player = nil }},
		{"capturer", func(o *Options) { o.Capturer = nil }},
	}
	for _, tc := range base {
		t.Run(tc.name, func(t *testing.T) {
			opts := Options{Client: &fakeClient{}, Recorder: &fakeRecorder{}, Player: &fakePlayer{}, Capturer: &fakeCapturer{}}
			tc.mod(&opts)
			if _, err := New(opts); err == nil {
				t.Errorf("expected error when %s is nil", tc.name)
			}
		})
	}
}

func TestRenderTranscriptAndSaveCollision(t *testing.T) {
	dir := t.TempDir()
	start := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	e := &Engine{
		opts: Options{
			Profile: profile.Profile{
				ID: "my/profile", Name: "My Tutor", Description: "Line one\nline two",
				Model: "m", STTModel: "s", TTSModel: "t", CaptureScreen: true, SystemPrompt: "x",
			},
			TranscriptDir:    dir,
			ScreenshotTool:   "grim",
			ScreenshotTarget: "screen",
		},
		started: start,
		ended:   start.Add(90 * time.Second),
		turns: []Turn{
			{At: start.Add(10 * time.Second), User: "First line\n\nSecond line", Assistant: "Reply one\nReply two", ScreenRequested: true, ScreenAttached: true},
			{At: start.Add(20 * time.Second), User: "No shot", Assistant: "", ScreenRequested: true, Err: "tutor request failed"},
			{At: start.Add(30 * time.Second), User: "Third", Assistant: "Voice only reply", ScreenRequested: true},
			{At: start.Add(40 * time.Second), User: "No capture", Assistant: "Plain reply", ScreenRequested: false},
		},
	}
	md := e.RenderTranscript()
	for _, want := range []string{
		"- **Profile:** My Tutor (`my/profile`)",
		"- **Description:** Line one line two",
		"- **Started:** 2026-12-26 12:00:00 UTC",
		"- **Ended:** 2026-12-26 12:01:30 UTC",
		"- **Screen context:** enabled (grim, target: screen)",
		"- **Turns:** 4",
		"## Turn 1 — 12:00:10",
		"> First line\n>\n> Second line",
		"**Tutor (screenshot attached):**\n\n> Reply one\n> Reply two",
		"> No shot\n\n**Tutor (voice only; screenshot unavailable):**\n\n_No reply recorded (tutor request failed)._",
		"**Tutor (voice only; screenshot unavailable):**\n\n> Voice only reply",
		"**Tutor:**\n\n> Plain reply",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("transcript missing %q:\n%s", want, md)
		}
	}

	p1, err := e.SaveTranscript()
	if err != nil {
		t.Fatalf("SaveTranscript: %v", err)
	}
	p2, err := e.SaveTranscript()
	if err != nil {
		t.Fatalf("SaveTranscript second: %v", err)
	}
	if filepath.Base(p1) != "voice-tutor-my-profile-20261226-120000.md" {
		t.Errorf("first filename = %q", filepath.Base(p1))
	}
	if filepath.Base(p2) != "voice-tutor-my-profile-20261226-120000-2.md" {
		t.Errorf("second filename = %q", filepath.Base(p2))
	}
	for _, p := range []string{p1, p2} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); runtime.GOOS != "windows" && perm != 0o600 {
			t.Errorf("transcript permissions = %o, want 600", perm)
		}
	}
}

func TestRenderEmptyTranscriptUsesFallbackName(t *testing.T) {
	e := &Engine{opts: Options{Profile: profile.Profile{ID: "", SystemPrompt: "x"}}, started: time.Now(), ended: time.Now()}
	md := e.RenderTranscript()
	if !strings.Contains(md, "_No conversation recorded._") {
		t.Errorf("empty transcript = %s", md)
	}
	if got := sanitizeForFilename("///"); got != "profile" {
		t.Errorf("sanitizeForFilename fallback = %q", got)
	}
}
