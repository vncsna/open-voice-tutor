// Package tutor contains the profile-driven conversation engine. It records a
// spoken turn, optionally captures the screen, transcribes the audio, asks the
// configured vision LLM, speaks the reply, and saves a Markdown transcript on
// exit.
package tutor

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/vncsna/open-voice-tutor/internal/media"
	"github.com/vncsna/open-voice-tutor/internal/openrouter"
	"github.com/vncsna/open-voice-tutor/internal/profile"
)

const (
	// maxImageBytes mirrors the practical request limit for a screenshot
	// attached as a base64 data URI.
	maxImageBytes = 20 << 20
	// turnRuleWidth is the width of the separator framing each conversation turn.
	turnRuleWidth = 64
	// maxChatContinuations bounds automatic continuation calls when a model
	// reply is cut off by the output token limit (finish_reason == "length").
	maxChatContinuations = 3
)

const continuationPrompt = "Your previous reply was cut off by the output limit. Continue it from exactly where it stopped. Start by repeating the last few words of the previous reply, then continue seamlessly without repeating anything else. Do not add an introduction or mention the cutoff."

// AI is the subset of the OpenRouter client used by the engine.
type AI interface {
	Transcribe(ctx context.Context, in openrouter.TranscriptionRequest) (string, error)
	ChatCompletion(ctx context.Context, in openrouter.ChatRequest) (openrouter.ChatResult, error)
	Speak(ctx context.Context, in openrouter.SpeechRequest) ([]byte, error)
}

// Turn is one completed or attempted exchange. A user message is recorded as
// soon as it is transcribed, so an interrupted tutor reply is still preserved
// in the saved transcript.
type Turn struct {
	At              time.Time
	User            string
	Assistant       string
	ScreenRequested bool
	ScreenAttached  bool
	Err             string
}

// Event reports a change in the conversation or processing state.
type Event struct {
	Kind string
	Text string
}

// Options configures the engine. Client and Profile are required; everything
// else has a sensible default.
type Options struct {
	Profile  profile.Profile
	Client   AI
	Recorder media.Recorder
	Player   media.Player
	Capturer media.Capturer

	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer

	// Commands replaces line input when supplied. Each signal toggles recording.
	Commands <-chan struct{}
	// Observe receives events synchronously from the engine goroutine.
	Observe func(Event)

	// ScreenshotTool and ScreenshotTarget are only used for display; the
	// Capturer already carries the effective values.
	AudioBackend     string
	ScreenshotTool   string
	ScreenshotTarget string

	// TranscriptDir is where the timestamped Markdown transcript is written.
	// Empty means the current directory.
	TranscriptDir string

	// TempRoot is the parent for per-turn temporary files. Empty means the
	// operating system's default temp directory.
	TempRoot string

	// Now can be replaced in tests.
	Now func() time.Time
}

// Engine runs the push-to-talk loop.
type Engine struct {
	opts Options

	turns   []Turn
	history []openrouter.ChatMessage // text-only prior turns
	lines   <-chan string

	started   time.Time
	ended     time.Time
	savedPath string
}

// TranscriptPath returns the saved transcript path after Run completes.
func (e *Engine) TranscriptPath() string { return e.savedPath }

func (e *Engine) emit(kind, text string) {
	if e.opts.Observe != nil {
		e.opts.Observe(Event{Kind: kind, Text: text})
	}
}

// New validates and fills options, then returns an engine.
func New(opts Options) (*Engine, error) {
	if opts.Client == nil {
		return nil, errors.New("tutor engine requires a client")
	}
	if opts.Recorder == nil {
		return nil, errors.New("tutor engine requires a recorder")
	}
	if opts.Player == nil {
		return nil, errors.New("tutor engine requires a player")
	}
	if opts.Capturer == nil {
		return nil, errors.New("tutor engine requires a screen capturer")
	}
	if opts.Stdin == nil {
		opts.Stdin = os.Stdin
	}
	if opts.Stdout == nil {
		opts.Stdout = os.Stdout
	}
	if opts.Stderr == nil {
		opts.Stderr = os.Stderr
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.ScreenshotTool == "" {
		opts.ScreenshotTool = media.ToolAuto
	}
	if opts.ScreenshotTarget == "" {
		opts.ScreenshotTarget = media.TargetScreen
	}
	if opts.TranscriptDir == "" {
		opts.TranscriptDir = "."
	}
	return &Engine{opts: opts}, nil
}

// Run executes the conversation loop until stdin reaches EOF or ctx is
// canceled (Ctrl+C). It always attempts to save the transcript before
// returning.
func (e *Engine) Run(ctx context.Context) error {
	e.started = e.opts.Now()
	e.printBanner()
	if e.opts.Commands == nil {
		e.lines = pumpLines(ctx, e.opts.Stdin)
	}

	for {
		if ctx.Err() != nil {
			break
		}
		e.emit("status", "ready")
		e.printf("Press Enter to speak (Ctrl+C to exit)… ")
		if _, ok := e.nextLine(ctx); !ok {
			e.printf("\n")
			break
		}
		// The terminal echoes the user's Enter; add a newline for piped input
		// and to visually separate the prompt from the recording notice.
		e.printf("\n")
		if ctx.Err() != nil {
			break
		}
		beforeTurns := len(e.turns)
		e.handleTurn(ctx)
		if len(e.turns) > beforeTurns {
			e.printTurnEnd()
		}
		if ctx.Err() != nil {
			break
		}
	}

	e.ended = e.opts.Now()
	path, err := e.SaveTranscript()
	if err != nil {
		return fmt.Errorf("save transcript: %w", err)
	}
	e.savedPath = path
	e.printf("\nTranscript saved to %s\n", path)
	return nil
}

func (e *Engine) printBanner() {
	p := e.opts.Profile
	if e.opts.AudioBackend != "" {
		e.printf("Audio backend: %s\n", e.opts.AudioBackend)
	}
	e.printf("Voice Tutor — %s\n", p.DisplayName())
	e.printf("Profile: %s | LLM: %s | STT: %s | TTS: %s\n", p.ID, p.Model, p.STTModel, p.TTSModel)
	if p.CaptureScreen {
		if notice := media.CapturePermissionNotice(); notice != "" {
			e.printf("%s\n", notice)
		}
		e.printf("Screen context: on (%s, target: %s)\n", e.opts.ScreenshotTool, e.opts.ScreenshotTarget)
	} else {
		e.printf("Screen context: off\n")
	}
	e.printf("Press Ctrl+C to finish and save the transcript.\n\n")
}

// printTurnStart frames the beginning of a new exchange so it is obvious where
// a new chat turn begins in a scrolling terminal.
func (e *Engine) printTurnStart(number int) {
	rule := strings.Repeat("━", turnRuleWidth)
	e.printf("\n%s\nTurn %d\n%s\n", rule, number, rule)
}

// printTurnEnd closes the visual frame after the reply has been spoken (or a
// reply attempt has failed).
func (e *Engine) printTurnEnd() {
	e.printf("%s\n\n", strings.Repeat("─", turnRuleWidth))
}

func (e *Engine) handleTurn(ctx context.Context) {
	turnDir, err := os.MkdirTemp(e.opts.TempRoot, "voice-tutor-*")
	if err != nil {
		e.warnf("could not create temp directory: %v", err)
		return
	}
	defer os.RemoveAll(turnDir)

	wavPath := filepath.Join(turnDir, "input.wav")
	if err := e.opts.Recorder.Start(ctx, wavPath); err != nil {
		e.warnf("could not start recording: %v", err)
		return
	}
	e.emit("status", "recording")
	e.printf("Recording… press Enter to stop.\n")

	// EOF while recording also stops it and lets the partial turn finish;
	// cancellation stops everything and exits after saving.
	_, ok := e.nextLine(ctx)
	stopErr := e.opts.Recorder.Stop()
	if ctx.Err() != nil {
		return
	}
	if stopErr != nil {
		e.warnf("recording failed: %v", stopErr)
		return
	}
	_ = ok // EOF is handled by the next loop iteration after this turn.
	if err := usableRecording(wavPath); err != nil {
		e.warnf("%v; turn ignored", err)
		return
	}
	// Skip silent recordings before paying for STT or a screenshot: Whisper
	// and friends sometimes hallucinate greetings in random languages when fed
	// silence. Only a confidently silent WAV is skipped; unparseable files are
	// still sent to STT.
	if silent, err := silentRecording(wavPath); err == nil && silent {
		e.emit("notice", "No speech detected; turn ignored.")
		e.printf("No speech detected; turn ignored.\n")
		return
	}

	e.emit("status", "transcribing")
	var image *openrouter.Image
	screenAttached := false
	if e.opts.Profile.CaptureScreen {
		shotPath := filepath.Join(turnDir, "screen.png")
		result, captureErr := e.opts.Capturer.Capture(ctx, shotPath)
		if result.Warning != "" {
			e.warnf("%s", result.Warning)
		}
		if captureErr != nil {
			if ctx.Err() != nil {
				return
			}
			e.warnf("screenshot unavailable (%v); continuing voice-only", captureErr)
		} else {
			data, mime, readErr := readImage(shotPath)
			_ = os.Remove(shotPath)
			if readErr != nil {
				e.warnf("screenshot unavailable (%v); continuing voice-only", readErr)
			} else {
				image = &openrouter.Image{Data: data, MIME: mime}
				screenAttached = true
			}
		}
	}

	e.printf("Transcribing with %s…\n", e.opts.Profile.STTModel)
	text, err := e.opts.Client.Transcribe(ctx, openrouter.TranscriptionRequest{
		Model:     e.opts.Profile.STTModel,
		AudioPath: wavPath,
		Language:  e.opts.Profile.STTLanguage,
		Prompt:    e.opts.Profile.STTPrompt,
	})
	_ = os.Remove(wavPath)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		e.errorf("transcription failed: %v", err)
		return
	}
	text = strings.TrimSpace(text)
	if text == "" {
		e.emit("notice", "No speech detected; turn ignored.")
		e.printf("No speech detected; turn ignored.\n")
		return
	}
	turn := Turn{
		At:              e.opts.Now(),
		User:            text,
		ScreenRequested: e.opts.Profile.CaptureScreen,
		ScreenAttached:  screenAttached,
	}
	e.turns = append(e.turns, turn)
	e.emit("user", text)
	turnIndex := len(e.turns) - 1
	e.printTurnStart(len(e.turns))
	e.printf("You: %s\n", text)

	messages := make([]openrouter.ChatMessage, 0, len(e.history)+2)
	messages = append(messages, openrouter.ChatMessage{Role: "system", Content: e.opts.Profile.EffectiveSystemPrompt()})
	messages = append(messages, e.history...)
	messages = append(messages, openrouter.NewUserMessage(text, image))

	e.emit("status", "thinking")
	if screenAttached {
		e.printf("Asking %s (screen attached)…\n", e.opts.Profile.Model)
	} else {
		e.printf("Asking %s…\n", e.opts.Profile.Model)
	}
	chatIn := openrouter.ChatRequest{
		Model:           e.opts.Profile.Model,
		Messages:        messages,
		ReasoningEffort: e.opts.Profile.ReasoningEffort,
		MaxTokens:       e.opts.Profile.MaxTokens,
		Temperature:     e.opts.Profile.Temperature,
	}
	result, err := e.opts.Client.ChatCompletion(ctx, chatIn)
	if err != nil {
		if ctx.Err() != nil {
			// The user message is already in e.turns and will be saved without
			// a reply, which preserves what was said before Ctrl+C.
			return
		}
		e.turns[turnIndex].Err = "tutor request failed"
		e.errorf("tutor request failed: %v", err)
		return
	}
	reply := strings.TrimSpace(result.Text)
	if reply == "" {
		e.turns[turnIndex].Err = "tutor returned an empty reply"
		e.errorf("tutor request failed: model returned an empty reply")
		return
	}
	e.turns[turnIndex].Assistant = reply

	// A reply that ends with finish_reason "length" was cut off at max_tokens.
	// Ask the model to continue from the cutoff and stitch the pieces together
	// so the user never receives a half-finished answer.
	truncated := strings.EqualFold(strings.TrimSpace(result.FinishReason), "length")
	continuations := 0
	for truncated && continuations < maxChatContinuations {
		continuations++
		e.emit("status", "continuing")
		e.printf("Reply hit the output limit; continuing…\n")
		continuationMessages := make([]openrouter.ChatMessage, 0, len(messages)+2)
		continuationMessages = append(continuationMessages, messages...)
		continuationMessages = append(continuationMessages,
			openrouter.ChatMessage{Role: "assistant", Content: reply},
			openrouter.ChatMessage{Role: "user", Content: continuationPrompt},
		)
		chatIn.Messages = continuationMessages
		next, contErr := e.opts.Client.ChatCompletion(ctx, chatIn)
		if contErr != nil {
			if ctx.Err() != nil {
				// Keep the partial reply already stored on the turn.
				return
			}
			e.warnf("could not continue truncated reply: %v", contErr)
			break
		}
		piece := strings.TrimSpace(next.Text)
		if piece == "" {
			e.warnf("model returned an empty continuation; reply may be truncated")
			break
		}
		reply = appendContinuation(reply, piece)
		e.turns[turnIndex].Assistant = reply
		truncated = strings.EqualFold(strings.TrimSpace(next.FinishReason), "length")
	}
	if truncated && continuations >= maxChatContinuations {
		e.warnf("reply may still be truncated after %d continuation attempts", continuations)
	}
	e.emit("assistant", reply)
	e.history = append(e.history,
		openrouter.ChatMessage{Role: "user", Content: text},
		openrouter.ChatMessage{Role: "assistant", Content: reply},
	)
	e.printf("Tutor: %s\n", reply)

	speechCtx, cancelSpeech := context.WithCancel(ctx)
	defer cancelSpeech()
	if e.opts.Commands != nil {
		// A command while speaking (Space in the dashboard) stops the spoken
		// reply instead of waiting for synthesis and playback to finish.
		stopWatch := make(chan struct{})
		watchDone := make(chan struct{})
		go func() {
			defer close(watchDone)
			select {
			case _, ok := <-e.opts.Commands:
				if ok {
					cancelSpeech()
				}
			case <-stopWatch:
			case <-ctx.Done():
			}
		}()
		defer func() {
			close(stopWatch)
			<-watchDone
		}()
	}
	e.emit("status", "speaking")
	e.printf("Speaking with %s…\n", e.opts.Profile.TTSModel)
	ttsStarted := time.Now()
	audio, err := e.opts.Client.Speak(speechCtx, openrouter.SpeechRequest{
		Model:        e.opts.Profile.TTSModel,
		Text:         reply,
		Voice:        e.opts.Profile.Voice,
		Instructions: e.opts.Profile.TTSInstructions,
		PromptDriven: e.opts.Profile.PromptDrivenTTS(),
	})
	if err != nil {
		if ctx.Err() != nil || speechCtx.Err() != nil {
			return
		}
		e.warnf("speech synthesis failed: %v", err)
		return
	}
	if speechCtx.Err() != nil {
		return
	}
	e.printf("Playing audio (synthesized in %s)…\n", time.Since(ttsStarted).Round(100*time.Millisecond))
	mp3Path := filepath.Join(turnDir, "reply.mp3")
	if err := os.WriteFile(mp3Path, audio, 0o600); err != nil {
		e.warnf("could not write reply audio: %v", err)
		return
	}
	playErr := e.opts.Player.Play(speechCtx, mp3Path)
	_ = os.Remove(mp3Path)
	if playErr != nil {
		if ctx.Err() != nil || speechCtx.Err() != nil {
			return
		}
		e.warnf("audio playback failed: %v", playErr)
	}
}

// appendContinuation joins a continued reply to the text already shown. The
// continuation prompt asks the model to repeat the last few words to establish
// an overlap; if it does, that overlap is removed. Otherwise a space is added
// unless punctuation makes direct concatenation correct.
func appendContinuation(existing, next string) string {
	existing = strings.TrimRight(existing, " \t\r\n")
	next = strings.TrimSpace(next)
	if existing == "" {
		return next
	}
	if next == "" {
		return existing
	}
	maxOverlap := len(existing)
	if len(next) < maxOverlap {
		maxOverlap = len(next)
	}
	if maxOverlap > 160 {
		maxOverlap = 160
	}
	for n := maxOverlap; n >= 4; n-- {
		if existing[len(existing)-n:] == next[:n] {
			return existing + next[n:]
		}
	}
	last, first := existing[len(existing)-1], next[0]
	if strings.ContainsRune(".,;:!?)]}", rune(first)) || strings.ContainsRune("([{`", rune(last)) {
		return existing + next
	}
	return existing + " " + next
}

func usableRecording(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return errors.New("no recording was produced")
		}
		return fmt.Errorf("recording unavailable: %w", err)
	}
	// A WAV header alone is 44 bytes and means no audio was captured.
	if info.Size() <= 44 {
		return errors.New("recording too short")
	}
	return nil
}

func readImage(path string) ([]byte, string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, "", err
	}
	if info.Size() == 0 {
		return nil, "", errors.New("screenshot file is empty")
	}
	if info.Size() > maxImageBytes {
		return nil, "", fmt.Errorf("screenshot is too large (%d bytes, limit %d MB)", info.Size(), maxImageBytes>>20)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}
	mime := http.DetectContentType(data)
	if !strings.HasPrefix(mime, "image/") {
		return nil, "", fmt.Errorf("screenshot is not a recognized image (detected %s)", mime)
	}
	return data, mime, nil
}

// pumpLines reads newline-delimited lines from r in the background so a
// blocked stdin read never prevents Ctrl+C from saving the transcript.
func pumpLines(ctx context.Context, r io.Reader) <-chan string {
	ch := make(chan string, 8)
	go func() {
		defer close(ch)
		reader := bufio.NewReader(r)
		for {
			line, err := reader.ReadString('\n')
			line = strings.TrimRight(line, "\r\n")
			if err == nil || line != "" {
				select {
				case ch <- line:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	return ch
}

func (e *Engine) nextLine(ctx context.Context) (string, bool) {
	if e.opts.Commands != nil {
		select {
		case <-ctx.Done():
			return "", false
		case _, ok := <-e.opts.Commands:
			return "", ok
		}
	}
	select {
	case <-ctx.Done():
		return "", false
	case line, ok := <-e.lines:
		return line, ok
	}
}

func (e *Engine) printf(format string, args ...any) {
	fmt.Fprintf(e.opts.Stdout, format, args...)
}

func (e *Engine) warnf(format string, args ...any) {
	e.emit("warning", fmt.Sprintf(format, args...))
	fmt.Fprintf(e.opts.Stderr, "warning: "+format+"\n", args...)
}

func (e *Engine) errorf(format string, args ...any) {
	e.emit("error", fmt.Sprintf(format, args...))
	fmt.Fprintf(e.opts.Stderr, "error: "+format+"\n", args...)
}
