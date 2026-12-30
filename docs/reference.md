# Voice Tutor Reference

Detailed configuration, internals and troubleshooting. For native builds and packaging, see [Cross-platform builds](cross-platform.md). For setup and first use, see the [README](../README.md). Run the commands below from the repository root.

A modular, single-binary Go terminal app for voice + vision tutoring on Linux. You talk
through a problem, the tutor optionally looks at your screen, and it answers
out loud through [OpenRouter](https://openrouter.ai). The engine is generic and
profile-driven; the first built-in profile is **System Design Tutor**, designed
for reviewing an Excalidraw diagram in Chrome while you explain it.
The built-in **Behavioral Interview Tutor** practices spoken interview answers
and provides STAR-based feedback.

- **Push-to-talk:** press Space to record, Space again to stop (`parecord`,
  16 kHz mono WAV), hear the reply through `mpv`. Press Space while the reply
  is speaking to stop the audio.
- **Vision context:** when a profile has `capture_screen: true`, a screenshot
  is taken right after you stop speaking and attached to that turn as a base64
  image.
- **Qwen/open-source defaults:** Qwen3-VL for vision chat, Whisper Large V3 for
  speech-to-text, and the fast fixed-voice Qwen-Audio-3.1-TTS Flash for speech.
  Qwen-Audio-3.1-TTS Next (prompt-driven, higher latency) remains supported.
- **Readable turns:** each exchange is framed by `━━━` / `───` rules with a
  `Turn N` header, so new chats are easy to spot while scrolling.
- **Profiles in JSON or YAML:** change the prompt, models, voice, and screen
  capture behavior without touching the engine.
- **Resilient by default:** screenshot failures fall back to voice-only, empty
  transcripts are ignored, API errors are reported clearly and the session
  continues, and the full conversation is saved as a timestamped Markdown
  transcript on exit.
- **Secrets from the environment or `.env`:** `OPENROUTER_API_KEY` can come
  from the process environment or a local `.env` file (which is gitignored and
  never printed).
- **No CGO:** `CGO_ENABLED=0 go build` produces one static-friendly binary with
  the built-in profiles embedded.

## Requirements

- Linux with Go 1.23+ (only to build).
- `parecord` and `mpv` at runtime. `parecord` ships in `libpulse` on Arch
  (`sudo pacman -S libpulse mpv`) and in `pulseaudio-utils` on Debian/Ubuntu
  (`sudo apt install pulseaudio-utils mpv`). It also works with PipeWire's
  PulseAudio compatibility (`pipewire-pulse`).
- Screenshot support for vision profiles (auto-detected):
  - X11: `scrot` (preferred) or `maim` (uses `xdotool` for active-window
    capture).
  - Wayland GNOME/KDE: the XDG desktop portal (`xdg-desktop-portal` with the
    matching `-gnome`/`-kde` backend, already present on standard GNOME/KDE
    installs). GNOME asks for screenshot permission the first time; allow it
    once. No extra CLI tool is needed.
  - Wayland wlroots (Hyprland/Sway): `grim`. Active-window capture uses
    `hyprctl` on Hyprland or `swaymsg` on Sway when available, and otherwise
    falls back to full-screen capture with a warning.
- An OpenRouter API key, set as `OPENROUTER_API_KEY` in the process environment
  or in a local `.env` file (see [Secrets and `.env`](#secrets-and-env)).

## Build and install

```bash
# Single binary with embedded built-in profiles
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o voice-tutor .

# Optional: install on PATH
install -Dm755 voice-tutor ~/.local/bin/voice-tutor
```

Or use the Makefile: `make run` (build and start the dashboard), `make build`, `make install`,
`make test`. Extra arguments can be passed with `make run ARGS="--show-profile"`.

## Quick start

```bash
# Option A: keep the key in a local .env (gitignored)
cp .env.example .env
$EDITOR .env          # set OPENROUTER_API_KEY=sk-or-...
./voice-tutor

# Option B: export the key in your shell (overrides .env)
export OPENROUTER_API_KEY="sk-or-..."
./voice-tutor
```

1. Keep your Excalidraw diagram visible in Chrome. Full-screen capture is the
   default because the terminal may be the active window; arrange
   the terminal so it does not cover the diagram (see
   [Screen capture behavior](#screen-capture-behavior) for active-window mode).
2. Choose a tutor with **↑/↓** and press **Enter**. The default is System
   Design Tutor. `--profile NAME` highlights that tutor initially.
3. Press **Space** to start recording and explain your design.
4. Press **Space** again to stop. The tutor captures the screen, transcribes
   your speech, asks the vision model, and speaks the reply. Press **Space**
   while it is speaking to stop the audio and return to ready.
5. Repeat. Use **↑/↓** to scroll. Press **Q** or **Ctrl+C** to exit and save
   the transcript.

For the original text interface, use `./voice-tutor --cli` or
`make run ARGS="--cli"`. In text mode, choose a tutor by number, then press
Enter to start and stop recording.
Help, version and profile inspection commands print directly to the terminal.

### Behavioral interview practice

Run `make run ARGS="--profile behavioral-interview"` or
`./voice-tutor --profile behavioral-interview`. Screen capture is on by default.
Select Behavioral Interview Tutor, then press Space and say “Start a behavioral interview.” Answer each question aloud.
For an interview without immediate feedback, say “Run a mock interview and
give me feedback at the end.” You can also ask for coaching on a specific story.

Example text interface output:

```text
Voice Tutor — System Design Tutor
Profile: system-design | LLM: qwen/qwen3-vl-235b-a22b-instruct | STT: openai/whisper-large-v3 | TTS: qwen/qwen-audio-3.1-tts-flash
Screen context: on (auto, target: screen)
Press Ctrl+C to finish and save the transcript.

Press Enter to speak (Ctrl+C to exit)…
Recording… press Enter to stop.
Transcribing with openai/whisper-large-v3…

━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━
Turn 1
━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━
You: I put a load balancer in front of the API and a single Postgres database.
Asking qwen/qwen3-vl-235b-a22b-instruct (screen attached)…
Tutor: You have a clean read path through the API, but you have not shown how a write reaches Postgres or what happens when that database is unavailable. What is your plan for failover there?
Speaking with qwen/qwen-audio-3.1-tts-flash…
Playing audio (synthesized in 3.8s)…
────────────────────────────────────────────────────────────────

Press Enter to speak (Ctrl+C to exit)…
```

## How a turn works

The text interface uses Enter to start and stop recording; in the dashboard,
Space also stops a reply that is still speaking (or being synthesized).

1. Pressing Enter starts `parecord`:
   ```text
   parecord --file-format=wav --format=s16le --rate=16000 --channels=1 --device=@DEFAULT_SOURCE@ <tmp>/input.wav
   ```
2. Pressing Enter again sends `SIGINT` to `parecord` so it finalizes the WAV.
3. If `capture_screen` is enabled, the screenshot backend captures the full
   screen (default) or the active window immediately after you stop speaking:
   `scrot`/`maim` on X11, the XDG desktop portal on GNOME/KDE Wayland, or
   `grim` on wlroots Wayland.
4. STT sends the WAV as `multipart/form-data` to `POST /audio/transcriptions`
   using the profile's `stt_model`.
5. Confidently silent recordings (or clips shorter than 0.2 s) are ignored
   before screenshot/STT, which avoids paying for STT or triggering silence
   hallucinations such as random greetings in another language.
   Empty/whitespace transcripts are also reported and ignored: no LLM, TTS, or
   transcript entry is produced.
6. The user message is sent to `POST /chat/completions` with the profile's
   `model`. When a screenshot was captured, the user content is:
   ```json
   [
     {"type": "text", "text": "<your transcript>"},
     {"type": "image_url", "image_url": {"url": "data:image/png;base64,..."}}
   ]
   ```
   Earlier turns are replayed as text only, so old screenshots are not
   re-uploaded on every turn. If the response ends with
   `finish_reason: "length"`, the model hit `max_tokens`; the engine asks it to
   continue from the cutoff and stitches the pieces together (up to three
   continuations) before showing or speaking the reply.
7. TTS sends the reply to `POST /audio/speech` with `response_format: "mp3"`.
   The default `qwen/qwen-audio-3.1-tts-flash` with voice `longanhuan_v3.1`
   usually returns in a few seconds (TTS Next can take 20–35+ seconds per
   reply). The terminal shows the synthesis time, then
   `mpv --no-video --really-quiet <tmp>/reply.mp3` plays the audio. The turn's
   closing `───` rule appears only after playback finishes (or fails).
8. Every per-turn temporary file (WAV, screenshot, MP3) is removed before the
   next turn. The conversation so far is saved on exit.

## Defaults

The built-in [`profiles/system-design.json`](../profiles/system-design.json)
defines:

| Setting | Default |
| --- | --- |
| Profile ID | `system-design` |
| Name | System Design Tutor |
| `model` | `qwen/qwen3-vl-235b-a22b-instruct` |
| `stt_model` | `openai/whisper-large-v3` |
| `tts_model` | `qwen/qwen-audio-3.1-tts-flash` |
| `voice` | `longanhuan_v3.1` |
| `capture_screen` | `true` |
| `response_language` | `English` |
| `reasoning_effort` | `none` |
| `max_tokens` | `1200` |
| `temperature` | `0.4` |

The Behavioral Interview profile also uses `max_tokens: 1200`; DSA Tutor uses
`2000` to leave room for code and worked explanations. These are caps, not
targets: the prompts still ask for concise spoken replies, so the model stops
early when a short answer is enough. Custom profiles that omit `max_tokens`
default to `1200`.

`response_language: English` appends a rule to the effective system prompt so
the tutor always replies in English, even when the user transcript is in
another language or looks like a transcription error, unless you explicitly ask
to switch languages. Set `response_language` to `auto` (or omit it) in a custom
profile to let the model follow your language. STT language detection remains
automatic unless you set `stt_language` or pass `--stt-language` (for example
`--stt-language en` to stop Whisper from misdetecting short English speech).

The system prompt makes the tutor look at both your spoken explanation and the
Excalidraw screenshot, ask one focused question at a time, probe bottlenecks
and trade-offs, give targeted hints instead of immediate answers, and keep
spoken replies to 3–4 natural sentences. It also tells the model to continue
voice-only when no screenshot could be attached.

### Swapping models

Everything is overridable by flag or environment variable:

```bash
# Faster Qwen vision model with low reasoning effort
voice-tutor --model qwen/qwen4-35b-a3b --reasoning-effort low

# Another open-source vision option
voice-tutor --model qwen/qwen3.8-flash

# Qwen speech-to-text instead of Whisper
voice-tutor --stt-model qwen/qwen-audio-3.1-asr-flash

# Default fast fixed-voice Qwen TTS (shown here explicitly)
voice-tutor --tts-model qwen/qwen-audio-3.1-tts-flash --voice longanhuan_v3.1

# Prompt-driven Qwen TTS: more expressive, but much slower (20-35s+ per reply).
# For Next, --voice is a speaker/tone prompt folded into the input text.
voice-tutor --tts-model qwen/qwen-audio-3.1-tts-next \
  --voice "Patient, calm, encouraging tutor with clear articulation."

# Same overrides via environment
export VOICE_TUTOR_MODEL=qwen/qwen4-35b-a3b
export VOICE_TUTOR_STT_MODEL=qwen/qwen-audio-3.1-asr-flash
export VOICE_TUTOR_REASONING_EFFORT=low
```

The Qwen TTS model IDs below are valid OpenRouter IDs as of this writing; model
availability and catalogs can change, so use `--show-profile` and the
OpenRouter models page to confirm.

- **Fixed-voice TTS (default):** the built-in profiles use
  `qwen/qwen-audio-3.1-tts-flash` with `voice: longanhuan_v3.1`. For models such
  as Flash, Plus, or other providers' speech models, `voice` is sent as the
  voice identifier and `tts_instructions` (if set) is sent as `instructions`.
  Flash is the default because it responds in a few seconds; TTS Next was
  measured at 20–35+ seconds for a single short reply, which made voice turns
  feel stalled or silent.
- **Prompt-driven TTS:** `qwen/qwen-audio-3.1-tts-next` takes speaker and tone
  directions inside `input` and rejects a separate `voice` field. If you switch
  to it, set `voice` to a natural-language style prompt; the client folds it
  into `input` and omits `voice`/`instructions`. Set `"tts_prompt_driven"` to
  `true`/`false` in a profile to override automatic detection for a custom
  model ID.

Reasoning control:

- `--reasoning-effort none` (or `off`/`disabled`) sends
  `"reasoning": {"enabled": false}`.
- `--reasoning-effort minimal|low|medium|high|xhigh|max` sends
  `"reasoning": {"effort": "<level>"}`.
- `--reasoning-effort default` (or an empty/omitted value in a profile) sends
  no reasoning field.
- If a model returns HTTP 400 mentioning reasoning, the client retries that
  request once without the reasoning field rather than losing the turn.

## Flags and environment variables

Precedence is **flags > non-empty process environment > `.env` file > profile >
built-in defaults**. The default profile directory is
`$XDG_CONFIG_HOME/voice-tutor/profiles` (usually
`~/.config/voice-tutor/profiles`).

| Flag | Environment | Purpose |
| --- | --- | --- |
| `--env-file PATH` | `VOICE_TUTOR_ENV_FILE` | Path to a `.env` file. Default: `.env` in the current directory (loaded only if it exists). An explicitly named file must exist. |
| `--profile NAME\|PATH` | `VOICE_TUTOR_PROFILE` | Profile ID in the profile directory, or a direct `.json`/`.yaml`/`.yml` path. Default: `system-design`. |
| `--profile-dir DIR` | `VOICE_TUTOR_PROFILE_DIR` | User profile directory. |
| `--list-profiles` | — | List built-in and user profiles, then exit. |
| `--show-profile` | — | Print the effective profile plus runtime settings as JSON, then exit. Does not require an API key. |
| `--model MODEL` | `VOICE_TUTOR_MODEL` (or `OPENROUTER_MODEL`) | Vision LLM override. |
| `--stt-model MODEL` | `VOICE_TUTOR_STT_MODEL` | Speech-to-text model override. |
| `--tts-model MODEL` | `VOICE_TUTOR_TTS_MODEL` | Text-to-speech model override. |
| `--voice TEXT` | `VOICE_TUTOR_VOICE` | Voice ID or speaker/tone prompt override. |
| `--reasoning-effort LEVEL` | `VOICE_TUTOR_REASONING_EFFORT` | `none`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max`, or `default` to omit the field. |
| `--stt-language CODE` | `VOICE_TUTOR_STT_LANGUAGE` | Optional ISO-639-1 language hint for transcription. |
| `--capture-screen` | `VOICE_TUTOR_CAPTURE_SCREEN=true` | Force screenshots on every turn. |
| `--no-capture-screen` | `VOICE_TUTOR_CAPTURE_SCREEN=false` | Disable screenshots even if the profile enables them. |
| `--screenshot-tool TOOL` | `VOICE_TUTOR_SCREENSHOT_TOOL` | `auto` (default), `scrot`, `maim`, `grim`, or `portal`. |
| `--screenshot-target TARGET` | `VOICE_TUTOR_SCREENSHOT_TARGET` | `screen` (default) or `active`. |
| `--transcript-dir DIR` | `VOICE_TUTOR_TRANSCRIPT_DIR` | Directory for Markdown transcripts. Default: current directory. |
| `--base-url URL` | `OPENROUTER_BASE_URL` | OpenRouter API base URL. Default: `https://openrouter.ai/api/v1`. |
| `--timeout DURATION` | `VOICE_TUTOR_TIMEOUT` | Per-request HTTP timeout. Default: `2m`. |
| `--version` | — | Print version and exit. |
| `-h`, `--help` | — | Print usage and exit. |

`OPENROUTER_API_KEY` is required for normal runs and can come from the process
environment or `.env`. It is never written to logs, transcripts, or
`--show-profile` output. Runtime errors exit `1`; invalid flags/configuration
exit `2`.

## Secrets and `.env`

By default, voice-tutor looks for `.env` in the current working directory and
loads it if present. A missing default `.env` is silently ignored, so exporting
the key still works. To use a file elsewhere or make it mandatory:

```bash
voice-tutor --env-file ~/.config/voice-tutor/.env
# or
export VOICE_TUTOR_ENV_FILE=~/.config/voice-tutor/.env
voice-tutor
```

An `.env` file can set `OPENROUTER_API_KEY` and any other environment-backed
setting from the table above:

```dotenv
# .env (gitignored; see .env.example)
OPENROUTER_API_KEY=sk-or-v1-...
OPENROUTER_BASE_URL=https://openrouter.ai/api/v1
VOICE_TUTOR_MODEL=qwen/qwen4-35b-a3b
VOICE_TUTOR_REASONING_EFFORT=low
VOICE_TUTOR_TRANSCRIPT_DIR=./transcripts
```

Rules:

- **Precedence:** a non-empty process environment variable beats the `.env`
  value; flags beat both. For example, `VOICE_TUTOR_MODEL` in your shell wins
  over `VOICE_TUTOR_MODEL` in `.env`, while `--model` wins over both. Empty
  process values (for example `export OPENROUTER_API_KEY=`) are treated as
  unset so they do not mask a `.env` secret.
- **Syntax:** `KEY=VALUE`, optional `export KEY=VALUE`, blank lines, and `#`
  comments (full-line or inline after whitespace). Values may be unquoted,
  single-quoted (literal), or double-quoted with `\n`, `\r`, `\t`, `\"`, and
  `\\` escapes. `#` inside a value without preceding whitespace is preserved.
  No shell or `${VAR}` expansion is performed. Later duplicate keys win.
- **Errors:** a malformed `.env` or a missing explicitly named file stops the
  CLI with a clear error and line number; values are not echoed in errors.
- **Safety:** `.env` and `.env.*` are gitignored (`.env.example` is committed).
  Keep the file readable only by you (`chmod 600 .env`). The API key from
  `.env` is only sent as the `Authorization` header to OpenRouter; model names
  and other settings from `.env` are sent as normal request parameters.

## Profiles

A profile is a JSON or YAML file. The built-in System Design Tutor is embedded
in the binary from `profiles/system-design.json`. To create your own, drop a
file in `~/.config/voice-tutor/profiles/`:

```yaml
# ~/.config/voice-tutor/profiles/algorithms.yaml
name: Algorithms Coach
description: Practice algorithms out loud, one question at a time.
system_prompt: |
  Act as a patient algorithms tutor. Ask one focused question at a time and
  keep spoken replies to 3–4 sentences with no Markdown.
model: qwen/qwen4-35b-a3b
stt_model: qwen/qwen-audio-3.1-asr-flash
tts_model: qwen/qwen-audio-3.1-tts-flash
voice: longanhuan_v3.1
capture_screen: false
response_language: English
reasoning_effort: low
max_tokens: 1200
temperature: 0.4
tts_instructions: Speak warmly and clearly.
```

Run it with `voice-tutor --profile algorithms`, or load a file directly with
`voice-tutor --profile ./algorithms.yaml`.

**Resolution order**

1. If `--profile` is an existing file (or looks like a `.json`/`.yaml`/`.yml`
   path), load it directly. Its ID is the file name without the extension.
2. Look for `<name>.json`, then `<name>.yaml`, then `<name>.yml` in the profile
   directory (a user profile overrides a built-in with the same ID).
3. Fall back to the embedded built-in profiles.

**Profile fields**

| Field | Required | Description |
| --- | --- | --- |
| `name` | yes | Display name. Defaults to the file stem if omitted. |
| `description` | no | Shown by `--list-profiles` and in the transcript header. |
| `system_prompt` | yes | The tutor persona and behavior instructions. |
| `model` | no | Vision LLM. Defaults to `qwen/qwen3-vl-235b-a22b-instruct`. |
| `stt_model` | no | STT model. Defaults to `openai/whisper-large-v3`. |
| `tts_model` | no | TTS model. Defaults to the fast `qwen/qwen-audio-3.1-tts-flash`. |
| `voice` | no | Provider voice ID (default `longanhuan_v3.1`) or a speaker/tone prompt for prompt-driven models like TTS Next. |
| `capture_screen` | no | Attach a screenshot to each turn. Default `true`; set to `false` for voice-only practice. |
| `response_language` | no | Reply language enforced in the effective system prompt, e.g. `English`. Empty or `auto` disables the rule. |
| `reasoning_effort` | no | Empty, `none`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max`. |
| `max_tokens` | no | Reply token cap. Default `1200`; must be positive. If the model still hits the cap (`finish_reason: "length"`), the engine automatically continues the reply up to three times. |
| `temperature` | no | Sampling temperature from 0 to 2. Default `0.4`. |
| `tts_instructions` | no | Delivery instructions for fixed-voice TTS models, or extra style text for prompt-driven models. |
| `tts_prompt_driven` | no | Boolean override for prompt-driven TTS detection. Auto-detected for `qwen/qwen-audio-3.1-tts-next`. |
| `stt_language` | no | ISO-639-1 hint sent to `/audio/transcriptions`. |
| `stt_prompt` | no | Optional context prompt sent to `/audio/transcriptions` (provider support varies). |

A ready-to-copy YAML example with a fully Qwen setup lives at
[`examples/system-design-qwen.yaml`](../examples/system-design-qwen.yaml).
`--show-profile` prints the effective profile after defaults and overrides, so
it is the quickest way to check what will actually be sent.

## Screen capture behavior

- `capture_screen: false` (or `--no-capture-screen`) skips all screenshot work.
  Turns are plain text messages.
- `capture_screen: true` captures right after you stop speaking, before STT, so
  the image matches the moment you finished explaining.
- `--screenshot-tool auto` chooses based on the session and falls through to
  the next available backend if one fails:
  - X11: `scrot`, `maim`, `grim`.
  - Wayland GNOME/KDE: `portal` (XDG desktop portal). GNOME/KDE compositors
    reject grim's wlroots screen-capture protocol, and scrot/maim only see
    XWayland and produce blank images, so the portal is the only backend used
    there. On first use GNOME may show a one-time “Allow … to take
    screenshots?” permission dialog; accept it once.
  - Wayland wlroots (Hyprland/Sway): `grim`, then `portal`, `scrot`, `maim`.
  - `--screenshot-tool portal` forces the XDG portal path. The portal API takes
    a full-screen capture; when combined with `--screenshot-target active` it
    prints a warning and uses the full-screen image.
- `--screenshot-target screen` (default): captures the whole screen/desktop
  with the selected tool (`scrot -o <path>`, `maim <path>`, `grim <path>`, or
  the XDG desktop portal).
  Full screen is the default because the terminal may be the focused window.
  Capturing only the active window would usually
  capture the terminal instead of your Excalidraw Chrome window. Keep the
  terminal small, tiled, or on another monitor so Chrome stays visible.
- `--screenshot-target active` (or the aliases `window`/`focused`):
  - `scrot`: `scrot -u -o <path>` captures the focused window.
  - `maim`: `xdotool getactivewindow` then `maim -i <id> <path>`. Without
    `xdotool` it warns and captures the full screen.
  - `grim`: uses `hyprctl activewindow -j` on Hyprland or `swaymsg -t get_tree`
    on Sway to crop to the focused window. If neither is available, it warns
    and captures the full screen.
  - Use this when another window is deliberately kept focused while you send
    Enter (for example a transparent dropdown/overlay terminal or a separate
    input setup).
- Any failure (tool missing, command error, timeout, empty file, unreadable
  image) prints a warning, continues voice-only for that turn, and marks the
  transcript as `Tutor (voice only; screenshot unavailable)`. If capture
  succeeded but active-window detection fell back to full screen, the warning
  is printed and the screenshot is still attached.
- Screenshots are read, base64-encoded into the chat request, and the temporary
  image file is deleted immediately.

## Transcripts

The transcript is written on normal exit, including Q in the dashboard,
Ctrl+C, SIGTERM, or stdin EOF in text mode. It is saved even when no turn completed.

- Default location: current working directory; override with
  `--transcript-dir` or `VOICE_TUTOR_TRANSCRIPT_DIR`.
- Name: `voice-tutor-<profile-id>-YYYYMMDD-HHMMSS.md` (a `-2`, `-3`, … suffix is
  added rather than overwriting an existing file).
- Permissions: `0600`.
- Header: active profile display name and ID, description, start/end time,
  models, screen context, turn count.
- Body: each turn with timestamp, your transcript, whether a screenshot was
  attached, and the tutor's reply. Failed/interrupted turns keep your spoken
  text and note `_No reply recorded_` instead of dropping it.
- Ctrl+C during a request cancels the HTTP call, keeps whatever was already
  said, cleans up temp files, and saves the transcript.
- Transcripts can contain sensitive conversation content; they are local files
  and are not uploaded anywhere except as part of conversation history on the
  next turn.

## OpenRouter API details

Base URL defaults to `https://openrouter.ai/api/v1` and can be pointed at a
local mock with `--base-url` or `OPENROUTER_BASE_URL`. Requests send
`Authorization: Bearer <OPENROUTER_API_KEY>`, `X-Title: Voice Tutor`, and a
`voice-tutor/0.1.0` User-Agent.

- **STT:** `POST /audio/transcriptions` as multipart `file` (WAV), `model`,
  `response_format=json`, and optional `language`/`prompt`. The response's
  `text` is trimmed; an empty result is ignored by the engine.
- **LLM:** `POST /chat/completions` with `model`, `messages`, `max_tokens`,
  `temperature`, and optional `reasoning`. The current turn carries the base64
  PNG as an `image_url` part; prior turns are text-only history. String content
  and array-of-text-parts responses are both accepted. The client preserves
  `finish_reason`; when it is `"length"`, the engine sends a continuation
  request with the partial reply plus a continue-from-cutoff instruction and
  merges the overlap into one complete answer before displaying or speaking it.
- **TTS:** `POST /audio/speech` with `model`, `input`, `response_format: "mp3"`,
  and either a folded style prompt (prompt-driven models) or `voice` plus
  optional `instructions` (fixed-voice models). The raw audio bytes are written
  to a temporary `.mp3` and played by `mpv`.

Status handling is explicit: `401` API key, `402` insufficient credits, `404`
unknown model/endpoint, `429` rate limit, `5xx` server error, and `400` request
rejection all include OpenRouter's message (sanitized so the API key is never
echoed). The session maps each failure to a warning or error and continues to
the next turn where possible.

## Architecture

```text
main.go                   tiny main: signal context + CLI
cmd/voice-tutor/          equivalent cmd/ entry point (for standard Go layouts)
internal/cli/             flags, env/.env precedence, profile resolution, help
internal/envfile/         dependency-free .env parser/loader
internal/profile/         profile schema, defaults, JSON/YAML loader, embedded FS lookup
profiles/                 embedded built-in tutor profiles
internal/tutor/           profile-driven turn engine + Markdown transcript
internal/openrouter/      HTTP client for transcriptions, chat, speech
internal/media/           parecord recorder, mpv player, screenshot capturers
examples/                 copyable YAML profile example
```

The core engine (`internal/tutor`) knows nothing about System Design. It takes
a `profile.Profile`, an AI client, media interfaces, and terminal streams; the
System Design persona is data in `profiles/system-design.json`.

## Testing

```bash
go test ./...
go test -race ./...
go vet ./...
CGO_ENABLED=0 go build -o /tmp/voice-tutor .
```

The test suite covers profile resolution and YAML/JSON defaults, `.env`
parsing/precedence and default `.env` secret loading, the OpenRouter
request/response contract (multipart STT, vision chat with base64 data URI,
prompt-driven and fixed-voice TTS, reasoning controls, retries, HTTP error
mapping, redaction, timeouts), screenshot tool detection and fallback chains
with fake `scrot`/`maim`/`grim`/`xdotool`/`hyprctl`/`swaymsg` binaries plus
portal selection/response handling and the GNOME/Wayland fallback, turn
delimiters and TTS timing output, recorder/player argument contracts,
transcript rendering/collision handling, Ctrl+C/EOF behavior, and full CLI
runs against a local mock OpenRouter server with fake `parecord`/`scrot`/`mpv`
tools.

## Troubleshooting

- **`OPENROUTER_API_KEY is not set`:** put a key from
  <https://openrouter.ai/keys> in `.env` (see `.env.example`) or export
  `OPENROUTER_API_KEY`; use `--env-file PATH` if the file lives elsewhere. Use
  `--show-profile` without a key to check model/profile resolution first.
- **`.env` variable seems ignored:** a non-empty process environment variable
  with the same name takes precedence; unset it or pass the corresponding flag.
  Also confirm the file location: default is `./.env`, or pass `--env-file`.
- **`.env` parse error:** each error includes the file name and line number
  (for example `line 2: expected KEY=VALUE`); errors do not echo secret values.
- **`start parecord: executable file not found`:** install `libpulse` on Arch
  or `pulseaudio-utils` on Debian/Ubuntu, or make sure `parecord` is on `PATH`.
- **No sound / `mpv` not found:** install `mpv`; the reply is still printed and
  saved if playback fails. A `speech synthesis failed` warning means the TTS
  request failed; check the model/voice pair (see the Qwen TTS bullet below).
- **An answer is cut off mid-sentence or mid-code:** the model hit the
  profile's `max_tokens` cap. The old profiles capped replies at 300 tokens,
  which could cut a detailed explanation or solution; built-ins now use 1200
  (DSA 2000) and the engine continues any reply whose `finish_reason` is
  `"length"` up to three times, stitching the pieces together. If you copied a
  custom profile with a low `max_tokens`, raise it (for example to `1200`). A
  `reply may still be truncated after 3 continuation attempts` warning means
  even those extra segments were exhausted.
- **Speech starts very late / seems not to speak:** use the default
  `qwen/qwen-audio-3.1-tts-flash` + `longanhuan_v3.1`. TTS Next is
  prompt-driven and can take 20–35+ seconds before any audio starts; the
  `Speaking with …` / `Playing audio (synthesized in …)` lines show where time
  is spent. Check `--show-profile` if you previously overrode the TTS model or
  voice.
- **`grim failed: compositor doesn't support the screen capture protocol`:**
  you are on GNOME/KDE (or another non-wlroots compositor). Current auto mode
  selects the XDG desktop portal there instead of grim. Confirm
  `xdg-desktop-portal` and `xdg-desktop-portal-gnome`/`-kde` are running and
  installed, then run with `--screenshot-tool portal`; accept GNOME's
  one-time screenshot permission dialog. A `portal response 2` error means
  the request was refused, cancelled, or had no valid parent/permission;
  check GNOME Settings → Apps → Permissions for the terminal/application you
  launch voice-tutor from. If you explicitly forced `--screenshot-tool grim`,
  drop that override.
- **Other screenshot warning, voice-only turn:** install `scrot` (X11),
  `maim` + `xdotool` (X11), `grim` + `hyprctl`/`swaymsg` (wlroots Wayland), or
  enable `xdg-desktop-portal` (GNOME/KDE Wayland). On Wayland without
  `hyprctl`/`swaymsg`, grim active-window capture intentionally falls back to
  the full screen.
- **Tutor replies in the wrong language:** the built-in profile sets
  `response_language: English`, which appends an explicit language requirement
  to the system prompt. Check `--show-profile` to confirm it is present, or set
  `response_language` in your custom profile (`auto` removes the rule). If the
  `You:` transcript line itself is in the wrong language, pin STT with
  `--stt-language en` or `VOICE_TUTOR_STT_LANGUAGE=en`.
- **Tutor answers a greeting or something you did not say:** check the `You:`
  line printed after transcription. Whisper can hallucinate greetings in other
  languages on silent audio; voice-tutor now skips WAVs shorter than 0.2 s or
  below the silence threshold, and the English reply rule still applies.
- **`recording too short; turn ignored`:** the recording was empty or you
  stopped before any audio was captured. Press Space, speak, then press Space
  again. In text mode, use Enter.
- **Qwen TTS returns 400 about `voice`:** the default Flash model expects a
  voice ID such as `longanhuan_v3.1`; Next expects a style prompt inside
  `input` and rejects a `voice` field (handled automatically). For custom
  prompt-driven model IDs, set `tts_prompt_driven` appropriately.
- **Model rejects `reasoning`:** the client retries once without it
  automatically; alternatively pass `--reasoning-effort default` to omit the
  field entirely (use `--show-profile` to confirm the effective value).
- **Profile not found:** run `voice-tutor --list-profiles`; user files must be
  `<id>.json`, `<id>.yaml`, or `<id>.yml` under the profile directory, or pass
  an explicit path to `--profile`.
