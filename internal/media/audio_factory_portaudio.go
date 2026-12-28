//go:build cgo && (linux || windows || darwin)

package media

func newNativeAudio() (Recorder, Player, string, error) {
	return NewPortAudioRecorder(), PortAudioPlayer{}, "PortAudio", nil
}
