package media

import (
	"fmt"
	"os"
	"runtime"
)

// AudioBackendName returns the configured backend before device initialization.
func AudioBackendName() string {
	if v := os.Getenv("VOICE_TUTOR_AUDIO_BACKEND"); v != "" {
		return v
	}
	return defaultAudioBackend()
}

func NewAudioBackend() (Recorder, Player, string, error) {
	backend := AudioBackendName()
	switch backend {
	case "legacy":
		if runtime.GOOS != "linux" {
			return nil, nil, "", fmt.Errorf("legacy audio is available only on Linux")
		}
		return NewParecordRecorder(), MpvPlayer{}, "parecord/mpv", nil
	case "portaudio":
		return newNativeAudio()
	default:
		return nil, nil, "", fmt.Errorf("unknown audio backend %q (use portaudio or legacy)", backend)
	}
}
