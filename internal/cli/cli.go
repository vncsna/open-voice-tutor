// Package cli implements the voice-tutor command line entry point.
package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/vncsna/open-voice-tutor/internal/envfile"
	"github.com/vncsna/open-voice-tutor/internal/media"
	"github.com/vncsna/open-voice-tutor/internal/openrouter"
	"github.com/vncsna/open-voice-tutor/internal/profile"
	"github.com/vncsna/open-voice-tutor/internal/tui"
	"github.com/vncsna/open-voice-tutor/internal/tutor"
	"github.com/vncsna/open-voice-tutor/internal/version"
)

// Version is the CLI version.
var Version = version.Version

const (
	defaultTimeout        = 120 * time.Second
	defaultTranscriptDir  = "."
	defaultScreenshotTool = media.ToolAuto
	defaultTarget         = media.TargetScreen
)

// Deps allows tests to inject terminal streams and environment variables.
// Getenv represents the process environment; .env values are layered below it.
type Deps struct {
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	Getenv func(string) string
}

// Run executes the CLI and returns the process exit code.
//
// Exit codes: 0 success (including Ctrl+C after saving the transcript),
// 1 runtime/configuration failure, 2 invalid command-line usage.
func Run(ctx context.Context, args []string, deps Deps) int {
	if deps.Stdin == nil {
		deps.Stdin = os.Stdin
	}
	if deps.Stdout == nil {
		deps.Stdout = os.Stdout
	}
	if deps.Stderr == nil {
		deps.Stderr = os.Stderr
	}
	if deps.Getenv == nil {
		deps.Getenv = os.Getenv
	}
	baseGetenv := deps.Getenv

	// Go's flag package prints usage to stderr on -h/--help. Help is a normal,
	// successful request, so print it to stdout instead.
	for _, arg := range args {
		if arg == "-h" || arg == "--help" || arg == "-help" {
			printUsage(deps.Stdout)
			return 0
		}
	}

	fs := flag.NewFlagSet("voice-tutor", flag.ContinueOnError)
	fs.SetOutput(deps.Stderr)
	fs.Usage = func() { printUsage(deps.Stderr) }

	var (
		cliFlag           = fs.Bool("cli", false, "use the text interface instead of the TUI")
		envFileFlag       = fs.String("env-file", "", "path to a .env file (default: .env in the current directory; env: VOICE_TUTOR_ENV_FILE)")
		profileFlag       = fs.String("profile", "", "profile ID or path to a .json/.yaml profile (default: system-design)")
		profileDirFlag    = fs.String("profile-dir", "", "directory containing user profiles (default: ~/.config/voice-tutor/profiles)")
		listProfiles      = fs.Bool("list-profiles", false, "list available built-in and user profiles")
		showProfile       = fs.Bool("show-profile", false, "print the effective profile as JSON and exit")
		modelFlag         = fs.String("model", "", "LLM model override (env: VOICE_TUTOR_MODEL)")
		sttModelFlag      = fs.String("stt-model", "", "speech-to-text model override (env: VOICE_TUTOR_STT_MODEL)")
		ttsModelFlag      = fs.String("tts-model", "", "text-to-speech model override (env: VOICE_TUTOR_TTS_MODEL)")
		voiceFlag         = fs.String("voice", "", "TTS voice ID or speaker/tone prompt override (env: VOICE_TUTOR_VOICE)")
		reasoningFlag     = fs.String("reasoning-effort", "", "reasoning effort: none, minimal, low, medium, high, xhigh, max, or default to omit (env: VOICE_TUTOR_REASONING_EFFORT)")
		sttLanguageFlag   = fs.String("stt-language", "", "optional ISO-639-1 language hint for transcription (env: VOICE_TUTOR_STT_LANGUAGE)")
		captureScreenFlag = fs.Bool("capture-screen", false, "force a screenshot on every turn")
		noCaptureFlag     = fs.Bool("no-capture-screen", false, "disable screenshots even if the profile enables them")
		toolFlag          = fs.String("screenshot-tool", "", "screenshot tool: auto, scrot, maim, grim, or portal (env: VOICE_TUTOR_SCREENSHOT_TOOL)")
		targetFlag        = fs.String("screenshot-target", "", "screenshot target: screen or active (env: VOICE_TUTOR_SCREENSHOT_TARGET)")
		transcriptDirFlag = fs.String("transcript-dir", "", "directory for timestamped Markdown transcripts (env: VOICE_TUTOR_TRANSCRIPT_DIR)")
		baseURLFlag       = fs.String("base-url", "", "OpenRouter API base URL (env: OPENROUTER_BASE_URL)")
		timeoutFlag       = fs.Duration("timeout", 0, "per-request OpenRouter timeout, e.g. 90s or 2m (env: VOICE_TUTOR_TIMEOUT)")
		versionFlag       = fs.Bool("version", false, "print version and exit")
	)

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(deps.Stderr, "error: unexpected argument %q\n\n", fs.Arg(0))
		printUsage(deps.Stderr)
		return 2
	}

	visited := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })

	if *versionFlag {
		fmt.Fprintf(deps.Stdout, "voice-tutor %s\n", Version)
		return 0
	}

	// Load .env values. Non-empty process environment variables take precedence
	// over file values, which take precedence over profile fields/defaults.
	envFilePath, envFileExplicit, err := resolveEnvFile(*envFileFlag, visited["env-file"], baseGetenv)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "error: %v\n", err)
		return 2
	}
	var fileEnv map[string]string
	if values, loadErr := envfile.Load(envFilePath); loadErr == nil {
		fileEnv = values
	} else if envFileExplicit || !errors.Is(loadErr, os.ErrNotExist) {
		fmt.Fprintf(deps.Stderr, "error: load env file: %v\n", loadErr)
		return 1
	}
	getenv := layeredGetenv(baseGetenv, fileEnv)

	profileDir := firstNonEmpty(*profileDirFlag, getenv("VOICE_TUTOR_PROFILE_DIR"), profile.DefaultDir())
	profileArg := firstNonEmpty(*profileFlag, getenv("VOICE_TUTOR_PROFILE"), profile.DefaultID)
	loader := profile.NewLoader(profileDir)

	if *listProfiles {
		printProfiles(deps.Stdout, loader)
		return 0
	}

	if *captureScreenFlag && *noCaptureFlag {
		fmt.Fprintln(deps.Stderr, "error: --capture-screen and --no-capture-screen cannot be used together")
		return 2
	}

	// Validate screenshot options before loading a profile so typos fail fast.
	toolRaw := firstNonEmpty(*toolFlag, getenv("VOICE_TUTOR_SCREENSHOT_TOOL"), defaultScreenshotTool)
	tool, err := media.NormalizeScreenshotTool(toolRaw)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "error: %v\n", err)
		return 2
	}
	targetRaw := firstNonEmpty(*targetFlag, getenv("VOICE_TUTOR_SCREENSHOT_TARGET"), defaultTarget)
	target, err := media.NormalizeScreenshotTarget(targetRaw)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "error: %v\n", err)
		return 2
	}

	p, err := loader.Resolve(profileArg)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "error: %v\n", err)
		return 1
	}

	configure := func(p *profile.Profile) error {
		// Overrides: flag > environment > profile > built-in default.
		if v := firstNonEmpty(*modelFlag, getenv("VOICE_TUTOR_MODEL"), getenv("OPENROUTER_MODEL")); v != "" {
			p.Model = strings.TrimSpace(v)
		}
		if v := firstNonEmpty(*sttModelFlag, getenv("VOICE_TUTOR_STT_MODEL")); v != "" {
			p.STTModel = strings.TrimSpace(v)
		}
		if v := firstNonEmpty(*ttsModelFlag, getenv("VOICE_TUTOR_TTS_MODEL")); v != "" {
			p.TTSModel = strings.TrimSpace(v)
		}
		if v := firstNonEmpty(*voiceFlag, getenv("VOICE_TUTOR_VOICE")); v != "" {
			p.Voice = strings.TrimSpace(v)
		}
		if v := firstNonEmpty(*reasoningFlag, getenv("VOICE_TUTOR_REASONING_EFFORT")); v != "" {
			p.ReasoningEffort = profile.NormalizeReasoningEffort(v)
		}
		if v := firstNonEmpty(*sttLanguageFlag, getenv("VOICE_TUTOR_STT_LANGUAGE")); v != "" {
			p.STTLanguage = strings.TrimSpace(v)
		}

		if visited["capture-screen"] {
			p.CaptureScreen = *captureScreenFlag
		} else if visited["no-capture-screen"] {
			p.CaptureScreen = !*noCaptureFlag
		} else if v := strings.TrimSpace(getenv("VOICE_TUTOR_CAPTURE_SCREEN")); v != "" {
			parsed, parseErr := parseBool(v)
			if parseErr != nil {
				return fmt.Errorf("invalid VOICE_TUTOR_CAPTURE_SCREEN %q (use true or false)", v)
			}
			p.CaptureScreen = parsed
		}

		// Re-validate after CLI/environment overrides.
		p.Normalize()
		return p.Validate()

	}
	if err := configure(&p); err != nil {
		fmt.Fprintf(deps.Stderr, "error: %v\n", err)
		return 2
	}

	transcriptDir := firstNonEmpty(*transcriptDirFlag, getenv("VOICE_TUTOR_TRANSCRIPT_DIR"), defaultTranscriptDir)
	baseURL := strings.TrimSpace(firstNonEmpty(*baseURLFlag, getenv("OPENROUTER_BASE_URL"), openrouter.DefaultBaseURL))
	if err := validateBaseURL(baseURL); err != nil {
		fmt.Fprintf(deps.Stderr, "error: %v\n", err)
		return 2
	}
	timeout, err := resolveTimeout(*timeoutFlag, visited["timeout"], getenv("VOICE_TUTOR_TIMEOUT"))
	if err != nil {
		fmt.Fprintf(deps.Stderr, "error: %v\n", err)
		return 2
	}

	if *showProfile {
		printEffectiveProfile(deps.Stdout, p, tool, target, transcriptDir, baseURL, timeout)
		return 0
	}

	apiKey := strings.TrimSpace(getenv("OPENROUTER_API_KEY"))
	if apiKey == "" {
		fmt.Fprintf(deps.Stderr, "error: OPENROUTER_API_KEY is not set. Export it or add it to %s (or pass --env-file PATH).\n", envFilePath)
		return 1
	}

	// Offer all available tutors on every interactive launch. A requested
	// profile is highlighted, including profiles supplied as direct paths.
	tutors := loader.List()
	found := false
	for _, item := range tutors {
		if item.ID == p.ID {
			found = true
			break
		}
	}
	if !found {
		tutors = append(tutors, profile.Summary{ID: p.ID, Name: p.DisplayName(), Description: p.Description, Source: p.Source})
	}
	var selected string
	if *cliFlag {
		reader := bufio.NewReader(deps.Stdin)
		selected, err = tui.SelectText(reader, deps.Stdout, tutors, p.ID)
		deps.Stdin = reader
	} else {
		selected, err = tui.Select(ctx, deps.Stdin, deps.Stdout, tutors, p.ID)
	}
	if err != nil {
		if errors.Is(err, tui.ErrSelectionCanceled) {
			return 0
		}
		fmt.Fprintf(deps.Stderr, "error: %v\n", err)
		return 1
	}
	if selected != p.ID {
		p, err = loader.Resolve(selected)
		if err != nil {
			fmt.Fprintf(deps.Stderr, "error: %v\n", err)
			return 1
		}
		if err := configure(&p); err != nil {
			fmt.Fprintf(deps.Stderr, "error: %v\n", err)
			return 2
		}
	}

	recorder, player, audioBackend, err := media.NewAudioBackend()
	if err != nil {
		fmt.Fprintf(deps.Stderr, "error: %v\n", err)
		return 1
	}
	client := openrouter.NewClient(apiKey, baseURL, timeout)
	opts := tutor.Options{
		Profile:          p,
		Client:           client,
		Recorder:         recorder,
		Player:           player,
		Capturer:         media.NewScreenshotCapturer(tool, target),
		Stdin:            deps.Stdin,
		Stdout:           deps.Stdout,
		Stderr:           deps.Stderr,
		AudioBackend:     audioBackend,
		ScreenshotTool:   tool,
		ScreenshotTarget: target,
		TranscriptDir:    transcriptDir,
	}
	if !*cliFlag {
		if err := tui.Run(ctx, opts); err != nil {
			fmt.Fprintf(deps.Stderr, "error: %v\n", err)
			return 1
		}
		return 0
	}
	engine, err := tutor.New(opts)
	if err != nil {
		fmt.Fprintf(deps.Stderr, "error: %v\n", err)
		return 1
	}
	if err := engine.Run(ctx); err != nil {
		fmt.Fprintf(deps.Stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// resolveEnvFile picks the .env path. A path from --env-file or
// VOICE_TUTOR_ENV_FILE is mandatory; the default ".env" is optional.
func resolveEnvFile(flagValue string, flagSet bool, baseGetenv func(string) string) (path string, explicit bool, err error) {
	if flagSet {
		path = strings.TrimSpace(flagValue)
		if path == "" {
			return "", true, errors.New("--env-file requires a non-empty path")
		}
		return path, true, nil
	}
	if v := strings.TrimSpace(baseGetenv("VOICE_TUTOR_ENV_FILE")); v != "" {
		return v, true, nil
	}
	return ".env", false, nil
}

// layeredGetenv returns a getter where non-empty process environment values
// win over .env file values. Empty/whitespace process values are treated as
// unset so a placeholder export does not mask a secret in .env.
func layeredGetenv(base func(string) string, file map[string]string) func(string) string {
	return func(key string) string {
		if v := base(key); strings.TrimSpace(v) != "" {
			return v
		}
		return file[key]
	}
}

func parseBool(v string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	default:
		return false, fmt.Errorf("invalid boolean %q", v)
	}
}

func resolveTimeout(flagValue time.Duration, flagSet bool, envValue string) (time.Duration, error) {
	envValue = strings.TrimSpace(envValue)
	if flagSet {
		if flagValue <= 0 {
			return 0, fmt.Errorf("invalid --timeout %s (use a positive duration such as 90s or 2m)", flagValue)
		}
		return flagValue, nil
	}
	if envValue != "" {
		d, err := time.ParseDuration(envValue)
		if err != nil || d <= 0 {
			return 0, fmt.Errorf("invalid VOICE_TUTOR_TIMEOUT %q (use a positive duration such as 90s or 2m)", envValue)
		}
		return d, nil
	}
	return defaultTimeout, nil
}

func validateBaseURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("invalid OpenRouter base URL %q (expected an http(s) URL such as https://openrouter.ai/api/v1)", raw)
	}
	return nil
}

func printProfiles(w io.Writer, loader *profile.Loader) {
	list := loader.List()
	if len(list) == 0 {
		fmt.Fprintln(w, "No profiles found.")
		return
	}
	fmt.Fprintln(w, "Available profiles:")
	for _, s := range list {
		desc := s.Description
		if desc == "" {
			desc = "(no description)"
		}
		source := s.Source
		if source != "built-in" {
			source = "user: " + source
		}
		fmt.Fprintf(w, "  %-20s %s [%s]\n      %s\n", s.ID, s.Name, source, desc)
	}
}

func printEffectiveProfile(w io.Writer, p profile.Profile, tool, target, transcriptDir, baseURL string, timeout time.Duration) {
	out := struct {
		ID     string `json:"id"`
		Source string `json:"source"`
		profile.Profile
		Runtime struct {
			AudioBackend     string `json:"audio_backend"`
			CaptureBackend   string `json:"capture_backend"`
			ScreenshotTool   string `json:"screenshot_tool"`
			ScreenshotTarget string `json:"screenshot_target"`
			TranscriptDir    string `json:"transcript_dir"`
			BaseURL          string `json:"base_url"`
			Timeout          string `json:"timeout"`
		} `json:"runtime"`
	}{
		ID:      p.ID,
		Source:  p.Source,
		Profile: p,
	}
	out.Runtime.AudioBackend = media.AudioBackendName()
	out.Runtime.CaptureBackend = media.CaptureBackend()
	out.Runtime.ScreenshotTool = tool
	out.Runtime.ScreenshotTarget = target
	out.Runtime.TranscriptDir = transcriptDir
	out.Runtime.BaseURL = baseURL
	out.Runtime.Timeout = timeout.String()
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(out)
}

func printUsage(w io.Writer) {
	fmt.Fprintf(w, `voice-tutor %s — profile-driven voice + vision AI tutor over OpenRouter

Usage:
  voice-tutor [flags]

The terminal dashboard opens by default. Use --cli for the text interface.

The default "system-design" profile uses Qwen vision for chat, Whisper for
speech-to-text, and Qwen-Audio TTS, with a screenshot attached on every turn.
Press Enter to start and stop recording; press Ctrl+C to exit and save the
conversation transcript as Markdown.

Flags:
  --cli                      Use the text interface
  --env-file PATH            .env file with OPENROUTER_API_KEY / config (default: .env)
  --profile NAME|PATH        Profile ID or path to a .json/.yaml file (default: %s)
  --profile-dir DIR          User profile directory (default: ~/.config/voice-tutor/profiles)
  --list-profiles            List built-in and user profiles
  --show-profile             Print the effective profile and settings as JSON
  --model MODEL              LLM override (default built-in: %s)
  --stt-model MODEL          STT override (default built-in: %s)
  --tts-model MODEL          TTS override (default built-in: %s)
  --voice TEXT               Voice ID or tone prompt override
  --reasoning-effort LEVEL   none, minimal, low, medium, high, xhigh, max, or default
  --stt-language CODE        Optional ISO-639-1 language hint for STT
  --capture-screen           Force screenshots on every turn
  --no-capture-screen        Disable screenshots even if the profile enables them
  --screenshot-tool TOOL     auto, scrot, maim, grim, or portal (default: auto)
  --screenshot-target TARGET screen or active (default: screen)
  --transcript-dir DIR       Where to write timestamped transcripts (default: .)
  --base-url URL             OpenRouter API base URL (default: %s)
  --timeout DURATION         Per-request timeout (default: %s)
  --version                  Print version and exit
  -h, --help                 Show this help

Environment (process env or .env; non-empty process env wins):
  OPENROUTER_API_KEY         Required. OpenRouter API key.
  OPENROUTER_BASE_URL        Alternative to --base-url.
  VOICE_TUTOR_ENV_FILE       Alternative .env path (missing explicit file is an error).
  VOICE_TUTOR_PROFILE        Alternative to --profile.
  VOICE_TUTOR_PROFILE_DIR    Alternative to --profile-dir.
  VOICE_TUTOR_MODEL          Alternative to --model (OPENROUTER_MODEL also accepted).
  VOICE_TUTOR_STT_MODEL      Alternative to --stt-model.
  VOICE_TUTOR_TTS_MODEL      Alternative to --tts-model.
  VOICE_TUTOR_VOICE          Alternative to --voice.
  VOICE_TUTOR_REASONING_EFFORT  Alternative to --reasoning-effort.
  VOICE_TUTOR_STT_LANGUAGE   Alternative to --stt-language.
  VOICE_TUTOR_CAPTURE_SCREEN true/false override for capture_screen.
  VOICE_TUTOR_SCREENSHOT_TOOL   Alternative to --screenshot-tool.
  VOICE_TUTOR_SCREENSHOT_TARGET Alternative to --screenshot-target.
  VOICE_TUTOR_TRANSCRIPT_DIR Alternative to --transcript-dir.
  VOICE_TUTOR_TIMEOUT        Alternative to --timeout (e.g. 90s, 2m).

Precedence: flags > process environment > .env file > profile > defaults.
Without --env-file/VOICE_TUTOR_ENV_FILE, a .env file in the current directory is
loaded if it exists; an explicitly named file must exist.

Examples:
  printf 'OPENROUTER_API_KEY=sk-or-...\n' > .env
  voice-tutor
  voice-tutor --env-file ~/.config/voice-tutor/.env
  export OPENROUTER_API_KEY=sk-or-...
  voice-tutor
  voice-tutor --model qwen/qwen4-35b-a3b --reasoning-effort low
  voice-tutor --stt-model qwen/qwen-audio-3.1-asr-flash
  voice-tutor --tts-model qwen/qwen-audio-3.1-tts-flash --voice longanhuan_v3.1
  voice-tutor --profile ./my-tutor.yaml --screenshot-tool portal --screenshot-target screen
`, Version, profile.DefaultID, profile.DefaultModel, profile.DefaultSTTModel, profile.DefaultTTSModel, openrouter.DefaultBaseURL, defaultTimeout)
}
