# Voice Tutor

Practice interviews out loud with an AI tutor on Linux. Choose a tutor at startup, speak into your microphone, and hear feedback. System Design Tutor can also review your visible diagram.

## Available tutors

| Tutor | Practice |
| --- | --- |
| System Design | Explain an Excalidraw diagram and answer questions about architecture and trade-offs. |
| Behavioral Interview | Practice stories, get STAR feedback, or run a mock interview. |
| DSA Tutor | Work through algorithm problems with hints, edge cases and complexity analysis. |

## Get started

Download the package for your platform from the
[Releases page](https://github.com/vncsna/open-voice-tutor/releases). Native
builds target Windows x64, macOS Apple Silicon and Intel, and Linux x64.

You need a microphone, audio output and an [OpenRouter API key](https://openrouter.ai/keys).
Set `OPENROUTER_API_KEY` in your environment or in a `.env` file in the
directory where you launch the app.

Run the downloaded executable from a terminal. On macOS, extract the archive
and run `Voice Tutor.app/Contents/MacOS/voice-tutor`. See
[platform setup](docs/cross-platform.md#running-a-release) for commands and
permission prompts.

### Build from source

You need Go 1.23+, a C compiler and PortAudio development files. For the full
native build prerequisites and release commands, see
[Native builds](docs/cross-platform.md#building-locally).

```bash
git clone https://github.com/vncsna/open-voice-tutor.git
cd open-voice-tutor
cp .env.example .env
# Edit .env and set OPENROUTER_API_KEY
make run
```

## Using the tutor

1. Select a tutor with **↑/↓**, then press **Enter**.
2. Press **Space** to record and **Space** again to stop. The tutor replies aloud; press **Space** while it is speaking to stop the audio.
3. Scroll with **↑/↓**. Press **Q** or **Ctrl+C** to save the session and exit.

For DSA practice, select DSA Tutor (profile ID `dsa`) and describe your problem and approach aloud. All tutors capture the screen by default. Use `make run ARGS="--no-capture-screen"` for voice-only practice.

For behavioral practice, say “Start a behavioral interview.” For system design, keep your diagram visible while explaining it. Audio and any enabled screenshots are sent to OpenRouter for processing. Sessions are saved locally as Markdown files in the current directory by default.

## Other commands

```bash
make run ARGS="--profile behavioral-interview"  # Highlight a tutor at startup
make run ARGS="--list-profiles"                   # List available tutors
make run ARGS="--cli"                             # Use the text interface
make install                                      # Install to ~/.local/bin
```

After building, you can also run `./voice-tutor` directly.

## Documentation

- [Native builds and releases](docs/cross-platform.md) covers platform setup and packaging.
- [Configuration and reference](docs/reference.md) covers profiles, model overrides, environment variables, screen capture and transcripts.
- [Troubleshooting](docs/reference.md#troubleshooting) covers common audio and API issues.
- [Development and testing](docs/reference.md#testing) covers the test commands and project structure.
