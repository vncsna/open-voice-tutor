//go:build cgo && (linux || windows || darwin)

package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"sync"

	pa "github.com/gordonklaus/portaudio"
	mp3 "github.com/hajimehoshi/go-mp3"
)

// PortAudio is initialized once per operation. Serialize operations because
// initialization, termination and device streams share process-wide state.
var audioGate sync.Mutex

type PortAudioRecorder struct {
	mu   sync.Mutex
	stop chan struct{}
	done chan error
}

func NewPortAudioRecorder() *PortAudioRecorder { return &PortAudioRecorder{} }

func (r *PortAudioRecorder) Start(ctx context.Context, path string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stop != nil {
		return errors.New("recording already active")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := ensureMicrophonePermission(ctx); err != nil {
		return err
	}
	if !audioGate.TryLock() {
		return errors.New("audio device is busy")
	}
	if err := pa.Initialize(); err != nil {
		audioGate.Unlock()
		return fmt.Errorf("initialize audio: %w", err)
	}
	stream, buf, rate, channels, err := openInput()
	if err != nil {
		_ = pa.Terminate()
		audioGate.Unlock()
		return fmt.Errorf("open microphone (check device and microphone permission): %w", err)
	}
	if err = stream.Start(); err != nil {
		_ = stream.Close()
		_ = pa.Terminate()
		audioGate.Unlock()
		return fmt.Errorf("start microphone: %w", err)
	}
	stop, done := make(chan struct{}), make(chan error, 1)
	r.stop, r.done = stop, done
	go func() {
		defer audioGate.Unlock()
		defer pa.Terminate()
		defer stream.Close()
		defer stream.Stop()
		done <- recordSamples(ctx, stop, path, buf, rate, channels, stream.Read)

	}()
	return nil
}

// recordSamples owns the capture buffer until the stream is stopped.
func recordSamples(ctx context.Context, stop <-chan struct{}, path string, buf []int16, rate, channels int, read func() error) error {
	var samples []int16
	for {
		select {
		case <-stop:
			return writeRecording(path, samples, rate, channels)
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if err := read(); err != nil && !errors.Is(err, pa.InputOverflowed) {
			return fmt.Errorf("read microphone: %w", err)
		}
		samples = append(samples, buf...)
		if len(samples) > rate*channels*600 {
			return errors.New("recording exceeded 10 minute limit")
		}
	}
}

func (r *PortAudioRecorder) Stop() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stop == nil {
		return errors.New("recorder is not running")
	}
	close(r.stop)
	err := <-r.done
	// The worker releases the device after closing the stream. Wait for cleanup.
	audioGate.Lock()
	audioGate.Unlock()
	r.stop, r.done = nil, nil
	return err
}

func openInput() (*pa.Stream, []int16, int, int, error) {
	dev, err := pa.DefaultInputDevice()
	if err != nil {
		return nil, nil, 0, 0, err
	}
	var last error
	for _, rate := range []int{16000, int(dev.DefaultSampleRate)} {
		if rate <= 0 {
			continue
		}
		for _, channels := range []int{1, 2} {
			if channels > dev.MaxInputChannels {
				continue
			}
			buf := make([]int16, 512*channels)
			p := pa.HighLatencyParameters(dev, nil)
			p.Input.Channels, p.SampleRate, p.FramesPerBuffer = channels, float64(rate), 512
			stream, err := pa.OpenStream(p, buf)
			if err == nil {
				return stream, buf, rate, channels, nil
			}
			last = err
		}
	}
	if last == nil {
		last = errors.New("no supported input channels")
	}
	return nil, nil, 0, 0, last
}

// toMono resamples interleaved signed PCM with linear interpolation.
func toMono(samples []int16, rate, channels, target int) []int16 {
	if rate <= 0 || channels <= 0 || target <= 0 {
		return nil
	}
	frames := len(samples) / channels
	if frames == 0 {
		return nil
	}
	mono := make([]int16, frames)
	for i := range mono {
		var sum int64
		for c := 0; c < channels; c++ {
			sum += int64(samples[i*channels+c])
		}
		mono[i] = int16(sum / int64(channels))
	}
	return resample(mono, rate, target)
}

func resample(samples []int16, from, to int) []int16 {
	if from <= 0 || to <= 0 || len(samples) == 0 {
		return nil
	}
	if from == to {
		return samples
	}
	out := make([]int16, int(int64(len(samples))*int64(to)/int64(from)))
	for i := range out {
		pos := float64(i) * float64(from) / float64(to)
		a := int(pos)
		b := a + 1
		if b >= len(samples) {
			b = len(samples) - 1
		}
		frac := pos - float64(a)
		out[i] = int16(math.Round(float64(samples[a])*(1-frac) + float64(samples[b])*frac))
	}
	return out
}

func writeRecording(path string, samples []int16, rate, channels int) error {
	pcm := toMono(samples, rate, channels, 16000)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	size := uint32(len(pcm) * 2)
	var h bytes.Buffer
	h.WriteString("RIFF")
	_ = binary.Write(&h, binary.LittleEndian, uint32(36)+size)
	h.WriteString("WAVEfmt ")
	_ = binary.Write(&h, binary.LittleEndian, uint32(16))
	for _, v := range []any{uint16(1), uint16(1), uint32(16000), uint32(32000), uint16(2), uint16(16)} {
		_ = binary.Write(&h, binary.LittleEndian, v)
	}
	h.WriteString("data")
	_ = binary.Write(&h, binary.LittleEndian, size)
	if _, err = f.Write(h.Bytes()); err != nil {
		return err
	}
	return binary.Write(f, binary.LittleEndian, pcm)
}

func decodeSpeech(r io.Reader) ([]int16, int, error) {
	decoder, err := mp3.NewDecoder(r)
	if err != nil {
		return nil, 0, fmt.Errorf("decode speech: %w", err)
	}
	const maxBytes = 128 << 20
	data, err := io.ReadAll(io.LimitReader(decoder, maxBytes+1))
	if err != nil {
		return nil, 0, fmt.Errorf("decode speech: %w", err)
	}
	if len(data) == 0 || len(data) > maxBytes || len(data)%4 != 0 {
		return nil, 0, errors.New("invalid or oversized decoded stereo PCM")
	}
	stereo := make([]int16, len(data)/2)
	for i := range stereo {
		stereo[i] = int16(binary.LittleEndian.Uint16(data[2*i:]))
	}
	return stereo, decoder.SampleRate(), nil
}

type PortAudioPlayer struct{}

func (PortAudioPlayer) Play(ctx context.Context, path string) error {
	if !audioGate.TryLock() {
		return errors.New("audio device is busy")
	}
	defer audioGate.Unlock()
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	stereo, rate, err := decodeSpeech(f)
	if err != nil {
		return err
	}

	if err = pa.Initialize(); err != nil {
		return fmt.Errorf("initialize audio: %w", err)
	}
	defer pa.Terminate()
	dev, err := pa.DefaultOutputDevice()
	if err != nil {
		return fmt.Errorf("find speaker: %w", err)
	}
	channels := 2
	if dev.MaxOutputChannels < 2 {
		channels = 1
	}
	if channels == 1 {
		stereo = toMono(stereo, rate, 2, rate)
	}
	buf := make([]int16, 512*channels)
	open := func() (*pa.Stream, error) {
		p := pa.HighLatencyParameters(nil, dev)
		p.Output.Channels, p.SampleRate, p.FramesPerBuffer = channels, float64(rate), 512
		return pa.OpenStream(p, buf)
	}
	stream, err := open()
	if err != nil {
		nativeRate := int(dev.DefaultSampleRate)
		if nativeRate <= 0 {
			return fmt.Errorf("open speaker: %w", err)
		}
		if channels == 1 {
			stereo = resample(stereo, rate, nativeRate)
		} else {
			left, right := make([]int16, len(stereo)/2), make([]int16, len(stereo)/2)
			for i := range left {
				left[i], right[i] = stereo[2*i], stereo[2*i+1]
			}
			left, right = resample(left, rate, nativeRate), resample(right, rate, nativeRate)
			stereo = make([]int16, len(left)*2)
			for i := range left {
				stereo[2*i], stereo[2*i+1] = left[i], right[i]
			}
		}
		rate = nativeRate
		stream, err = open()
	}
	if err != nil {
		return fmt.Errorf("open speaker: %w", err)
	}
	defer stream.Close()
	if err = stream.Start(); err != nil {
		return fmt.Errorf("start speaker: %w", err)
	}
	defer stream.Stop()
	for len(stereo) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		clear(buf)
		n := copy(buf, stereo)
		stereo = stereo[n:]
		if err := stream.Write(); err != nil && !errors.Is(err, pa.OutputUnderflowed) {
			return fmt.Errorf("play speech: %w", err)
		}
	}
	return nil
}
