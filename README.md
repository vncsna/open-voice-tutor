# Voice Tutor

Practice interviews out loud with an AI tutor on Linux. Choose a tutor at startup, speak into your microphone, and hear feedback. System Design Tutor can also review your visible diagram.

## Available tutors

| Tutor | Practice |
| --- | --- |
| System Design | Explain an Excalidraw diagram and answer questions about architecture and trade-offs. |
| Behavioral Interview | Practice stories, get STAR feedback, or run a mock interview. |

## Get started

You need Linux, [Go 1.23 or newer](https://go.dev/dl/) to build, a working microphone and audio output, and an [OpenRouter API key](https://openrouter.ai/keys).

Install the audio tools and Make for your distribution.

```bash
# Debian / Ubuntu
sudo apt install make pulseaudio-utils mpv

# Arch Linux
sudo pacman -S make libpulse mpv
```

For System Design screen capture, use `scrot` on X11 or `grim` on wlroots Wayland. GNOME and KDE Wayland use the desktop portal and may prompt for permission. See [screen capture setup](docs/reference.md#screen-capture-behavior) for details.

Clone the repository and configure your API key.

```bash
git clone https://github.com/vncsna/open-voice-tutor.git
cd open-voice-tutor
cp .env.example .env
```

Edit `.env` and set `OPENROUTER_API_KEY` to your key. Keep this file private. You can also export the variable in your shell.

Start the app.

```bash
make run
```

## Using the tutor

1. Select a tutor with **↑/↓**, then press **Enter**.
2. Press **Space** to record and **Space** again to stop. The tutor replies aloud.
3. Scroll with **↑/↓**. Press **Q** or **Ctrl+C** to save the session and exit.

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

- [Configuration and reference](docs/reference.md) covers profiles, model overrides, environment variables, screen capture and transcripts.
- [Troubleshooting](docs/reference.md#troubleshooting) covers common audio and API issues.
- [Development and testing](docs/reference.md#testing) covers the test commands and project structure.
