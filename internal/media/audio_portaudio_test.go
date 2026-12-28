//go:build cgo && (linux || windows || darwin)

package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestResampleAndDownmix(t *testing.T) {
	got := toMono([]int16{100, 300, 300, 500, 500, 700, 700, 900}, 32000, 2, 16000)
	if want := []int16{200, 600}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if got := resample([]int16{0, 100}, 2, 4); !reflect.DeepEqual(got, []int16{0, 50, 100, 100}) {
		t.Fatalf("interpolation: %v", got)
	}
	if got := toMono(nil, 0, 0, 16000); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestWriteRecordingWAV(t *testing.T) {
	path := filepath.Join(t.TempDir(), "input.wav")
	if err := writeRecording(path, []int16{10, 20, -30, 40}, 16000, 1); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(b[:4]) != "RIFF" || string(b[8:16]) != "WAVEfmt " || string(b[36:40]) != "data" {
		t.Fatalf("invalid header %v", b[:44])
	}
	if binary.LittleEndian.Uint32(b[24:28]) != 16000 || binary.LittleEndian.Uint16(b[22:24]) != 1 || binary.LittleEndian.Uint16(b[34:36]) != 16 || binary.LittleEndian.Uint32(b[40:44]) != 8 {
		t.Fatalf("invalid format %v", b[:44])
	}
}

func TestRecorderCanceledBeforeOpeningDevice(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := NewPortAudioRecorder()
	if err := r.Start(ctx, filepath.Join(t.TempDir(), "input.wav")); err == nil {
		t.Fatal("expected cancellation")
	}
	if err := r.Stop(); err == nil {
		t.Fatal("expected inactive recorder")
	}
}

// Synthetic MPEG-1 Layer III frames with empty audio data.
func TestDecodeSpeech(t *testing.T) {
	frame := make([]byte, 417)
	copy(frame, []byte{0xff, 0xfb, 0x90, 0x00})
	input := bytes.Repeat(frame, 4)
	pcm, rate, err := decodeSpeech(bytes.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	if rate != 44100 || len(pcm) == 0 || len(pcm)%2 != 0 {
		t.Fatalf("rate %d, samples %d", rate, len(pcm))
	}
	if _, _, err := decodeSpeech(bytes.NewReader([]byte("not an MP3"))); err == nil {
		t.Fatal("expected invalid MP3 error")
	}
}

func TestRecordSamplesStopAndFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "recorded.wav")
	stop := make(chan struct{})
	buf := []int16{100, -100}
	err := recordSamples(context.Background(), stop, path, buf, 16000, 1, func() error {
		close(stop)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) != 48 {
		t.Fatalf("recording size %d: %v", len(data), err)
	}
	failure := errors.New("device disconnected")
	err = recordSamples(context.Background(), make(chan struct{}), path, buf, 16000, 1, func() error { return failure })
	if !errors.Is(err, failure) {
		t.Fatalf("device failure: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err = recordSamples(ctx, make(chan struct{}), path, buf, 16000, 1, func() error { t.Fatal("read after cancellation"); return nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
}
