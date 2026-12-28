//go:build !linux || portaudio_default

package media

func defaultAudioBackend() string { return "portaudio" }
