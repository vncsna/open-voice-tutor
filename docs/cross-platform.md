# Native builds and releases

Voice Tutor keeps the same terminal interface on all platforms. Release builds
link PortAudio into the executable and decode speech replies in-process. Linux
screen capture still uses the desktop portal or the configured screenshot tool.

## Supported targets

| Target | Package |
| --- | --- |
| Windows x64 | `voice-tutor-windows-amd64.exe` |
| macOS Apple Silicon | `voice-tutor-macos-arm64.zip` |
| macOS Intel | `voice-tutor-macos-amd64.zip` |
| Linux x64 | `voice-tutor-linux-amd64` |

Windows 10 version 1903 and macOS 14 are the minimum target versions. Native
hardware validation is required before publishing a release. Linux uses the
system ALSA library and may need a desktop screenshot tool or portal for vision.

## Running a release

Download the package for your OS and architecture from the
[Releases page](https://github.com/vncsna/open-voice-tutor/releases). Extract
macOS archives and move `Voice Tutor.app` to a convenient location. Run the
bundled executable from Terminal, for example

```bash
"/Applications/Voice Tutor.app/Contents/MacOS/voice-tutor"
```

On Windows, open Windows Terminal in the download directory and run

```powershell
.\voice-tutor-windows-amd64.exe
```

On Linux, make the downloaded file executable before launching it.

```bash
chmod +x voice-tutor-linux-amd64
./voice-tutor-linux-amd64
```

Set `OPENROUTER_API_KEY` in the environment or put it in a `.env` file in
the working directory. You can also pass `--env-file PATH`. Audio and enabled
screenshots are sent to OpenRouter. Select a tutor, then use Space to record.

macOS may request microphone and Screen Recording access. Grant access in
System Settings when prompted and restart the app if required. Screen capture
uses the primary display by default. Active-window capture follows the
foreground application, which can be the terminal.

## Building locally

Build on the target OS with Go 1.23+, a C compiler, CMake, Git and pkg-config.
Linux also needs ALSA development headers. On Debian or Ubuntu install
`build-essential cmake pkg-config libasound2-dev`. macOS needs the Xcode
command-line tools. Windows needs Visual Studio C++ tools with a Windows SDK
and an x64 MSYS2 MinGW toolchain, CMake, Ninja and pkgconf.

On Linux and macOS, run

```bash
./scripts/build-release.sh
./scripts/test-native.sh
./scripts/check-release.sh
```

On Windows, first run `scripts/build-windows-bridge.ps1` in an x64 Visual
Studio Developer PowerShell. Then run the same shell scripts in an MSYS2
MINGW64 shell with Go on PATH. The Windows capture bridge is embedded in the
executable at build time.

The build script fetches the pinned PortAudio source into `.build`, builds
a static library and writes artifacts and license notices to `dist`. Set
`VERSION=1.2.3` to embed a release version. macOS output from this script is
an unsigned developer archive.

For local Linux development, `make run` retains the legacy parecord/mpv
backend. Install PortAudio development headers and pkg-config to build with
CGO, or use `make run CGO_ENABLED=0` for the legacy-only build. To try
PortAudio locally, set `VOICE_TUTOR_AUDIO_BACKEND=portaudio`. Release builds
use PortAudio by default; set the variable to `legacy` to use the Linux
fallback. Other platforms require a CGO-enabled build.

## Release workflow

The native build workflow tests Windows x64, macOS ARM64 and Intel, and Linux
x64. Tagged releases use tags such as `v1.2.3`. The macOS signing job needs
a self-hosted runner labeled `voice-tutor-signing` with a Developer ID
identity and a notarytool keychain profile already configured. Set the
`MAC_SIGN_IDENTITY` and `NOTARY_PROFILE` variables in the
`release-signing` environment. It signs, notarizes and staples both bundles
before publication.

Configure required reviewers for the `release-hardware-validation`
environment. Before approving publication, complete the hardware checks below.
The publish job uploads the signed macOS archives, native executables,
third-party notices and SHA-256 checksums.

## Hardware acceptance

On each target, run the packaged artifact on a clean machine and verify
microphone capture, stopping, transcription, spoken playback and transcript
saving. Check screen capture with permission granted and denied, device
disconnection, cancellation during a request, and terminal restoration on
quit. On Linux, test the supported X11 and Wayland capture paths. PortAudio
becomes the release default on Linux after this device validation.
