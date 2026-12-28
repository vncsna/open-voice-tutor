package tutor

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type wavChunk struct {
	id   string
	data []byte
}

func pcmBytes(samples []int16) []byte {
	var pcm bytes.Buffer
	for _, sample := range samples {
		_ = binary.Write(&pcm, binary.LittleEndian, sample)
	}
	return pcm.Bytes()
}

func pcmWAV(sampleRate int, samples []int16) []byte {
	return buildWAV(sampleRate, 1, 16, pcmBytes(samples), nil)
}

func buildWAV(sampleRate, channels, bits int, pcm []byte, chunksBeforeData []wavChunk) []byte {
	var body bytes.Buffer
	body.WriteString("WAVE")

	// fmt chunk
	body.WriteString("fmt ")
	_ = binary.Write(&body, binary.LittleEndian, uint32(16))
	_ = binary.Write(&body, binary.LittleEndian, uint16(1))
	_ = binary.Write(&body, binary.LittleEndian, uint16(channels))
	_ = binary.Write(&body, binary.LittleEndian, uint32(sampleRate))
	byteRate := sampleRate * channels * bits / 8
	_ = binary.Write(&body, binary.LittleEndian, uint32(byteRate))
	blockAlign := channels * bits / 8
	_ = binary.Write(&body, binary.LittleEndian, uint16(blockAlign))
	_ = binary.Write(&body, binary.LittleEndian, uint16(bits))

	for _, chunk := range chunksBeforeData {
		body.WriteString(chunk.id)
		_ = binary.Write(&body, binary.LittleEndian, uint32(len(chunk.data)))
		body.Write(chunk.data)
		if len(chunk.data)%2 == 1 {
			body.WriteByte(0)
		}
	}

	body.WriteString("data")
	_ = binary.Write(&body, binary.LittleEndian, uint32(len(pcm)))
	body.Write(pcm)
	if len(pcm)%2 == 1 {
		body.WriteByte(0)
	}

	var out bytes.Buffer
	out.WriteString("RIFF")
	_ = binary.Write(&out, binary.LittleEndian, uint32(body.Len()))
	out.Write(body.Bytes())
	return out.Bytes()
}

func toneSamples(sampleRate int, durationSeconds, amplitude float64) []int16 {
	count := int(float64(sampleRate) * durationSeconds)
	samples := make([]int16, count)
	for i := range samples {
		samples[i] = int16(amplitude * math.Sin(2*math.Pi*440*float64(i)/float64(sampleRate)))
	}
	return samples
}

func TestInspectWAVSilenceAndSpeech(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	cases := []struct {
		name   string
		path   string
		silent bool
	}{
		{"digital silence", write("silence.wav", pcmWAV(16000, make([]int16, 16000))), true},
		{"quiet noise", write("quiet.wav", pcmWAV(16000, toneSamples(16000, 1.0, 40))), true},
		{"speech level tone", write("speech.wav", pcmWAV(16000, toneSamples(16000, 1.0, 4000))), false},
		{"moderately quiet speech", write("soft.wav", pcmWAV(16000, toneSamples(16000, 0.5, 500))), false},
		{"loud but too short", write("short.wav", pcmWAV(16000, toneSamples(16000, 0.1, 4000))), true},
		{"extra odd chunk before data", write("chunked.wav", buildWAV(16000, 1, 16, pcmBytes(toneSamples(16000, 0.5, 4000)), []wavChunk{{"JUNK", []byte{1, 2, 3}}})), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stats, err := inspectWAV(tc.path)
			if err != nil {
				t.Fatalf("inspectWAV: %v", err)
			}
			if stats.isSilent() != tc.silent {
				t.Errorf("isSilent = %v, want %v (duration=%s rms=%.1f)", stats.isSilent(), tc.silent, stats.Duration, stats.RMS)
			}
			gotSilent, err := silentRecording(tc.path)
			if err != nil || gotSilent != tc.silent {
				t.Errorf("silentRecording = %v, %v; want %v, nil", gotSilent, err, tc.silent)
			}
		})
	}
}

func TestInspectWAVDurationAndRMS(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tone.wav")
	if err := os.WriteFile(path, pcmWAV(16000, toneSamples(16000, 2.0, 4000)), 0o600); err != nil {
		t.Fatal(err)
	}
	stats, err := inspectWAV(path)
	if err != nil {
		t.Fatalf("inspectWAV: %v", err)
	}
	if stats.Duration < 1990*time.Millisecond || stats.Duration > 2010*time.Millisecond { // 2s ± 10ms
		t.Errorf("Duration = %s, want ~2s", stats.Duration)
	}
	wantRMS := 4000 / math.Sqrt2
	if math.Abs(stats.RMS-wantRMS) > 50 {
		t.Errorf("RMS = %.1f, want ~%.1f", stats.RMS, wantRMS)
	}
}

func TestInspectWAVErrors(t *testing.T) {
	dir := t.TempDir()
	cases := map[string][]byte{
		"not a wav":      []byte("this is not audio at all"),
		"dummy header":   []byte("RIFF0000WAVEfmt "),
		"truncated data": append(pcmWAV(16000, []int16{1, 2, 3})[:20], 0, 0, 0, 0),
		"8 bit":          buildWAV(16000, 1, 8, []byte{1, 2, 3, 4}, nil),
		"zero channels":  buildWAV(16000, 0, 16, []byte{1, 2, 3, 4}, nil),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, name+".wav")
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := inspectWAV(path); err == nil {
				t.Error("expected inspectWAV error")
			}
			if silent, err := silentRecording(path); err == nil || silent {
				t.Errorf("silentRecording = %v, %v; want false, error", silent, err)
			}
		})
	}
	if _, err := inspectWAV(filepath.Join(dir, "missing.wav")); err == nil {
		t.Error("expected error for missing file")
	}
}
