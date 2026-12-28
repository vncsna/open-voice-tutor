package tutor

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"time"
)

const (
	// minSpeechRMS is about -50 dBFS for signed 16-bit PCM. Typical speech is
	// far louder; muted microphones and digital silence sit well below this.
	minSpeechRMS = 100.0
	// Recordings shorter than this are treated as accidental double taps.
	minSpeechDuration = 200 * time.Millisecond
)

type wavStats struct {
	Duration time.Duration
	RMS      float64
}

func (s wavStats) isSilent() bool {
	return s.Duration < minSpeechDuration || s.RMS < minSpeechRMS
}

// silentRecording reports whether path is a valid 16-bit PCM WAV whose level
// and duration are too low to contain speech. Non-WAV or unsupported files
// return an error; callers should treat that as "not confidently silent" and
// let STT decide.
func silentRecording(path string) (bool, error) {
	stats, err := inspectWAV(path)
	if err != nil {
		return false, err
	}
	return stats.isSilent(), nil
}

// inspectWAV parses a RIFF/WAVE file and computes duration and RMS over its
// PCM data. It supports the 16-bit PCM files produced by parecord and handles
// extra chunks (for example LIST metadata) and odd-byte chunk padding.
func inspectWAV(path string) (wavStats, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return wavStats{}, err
	}
	if len(data) < 12 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return wavStats{}, errors.New("not a RIFF/WAVE file")
	}

	var (
		haveFmt     bool
		audioFormat uint16
		channels    int
		sampleRate  int
		bits        int
		pcm         []byte
		haveData    bool
	)
	offset := 12
	for offset+8 <= len(data) {
		id := string(data[offset : offset+4])
		size := int(binary.LittleEndian.Uint32(data[offset+4 : offset+8]))
		offset += 8
		if size < 0 || size > len(data)-offset {
			return wavStats{}, fmt.Errorf("truncated WAV chunk %q", id)
		}
		chunk := data[offset : offset+size]
		switch id {
		case "fmt ":
			if len(chunk) < 16 {
				return wavStats{}, errors.New("invalid WAV fmt chunk")
			}
			audioFormat = binary.LittleEndian.Uint16(chunk[0:2])
			channels = int(binary.LittleEndian.Uint16(chunk[2:4]))
			sampleRate = int(binary.LittleEndian.Uint32(chunk[4:8]))
			bits = int(binary.LittleEndian.Uint16(chunk[14:16]))
			haveFmt = true
		case "data":
			pcm = chunk
			haveData = true
		}
		offset += size
		if size%2 == 1 && offset < len(data) {
			offset++ // RIFF chunks are word-aligned.
		}
	}
	if !haveFmt || !haveData {
		return wavStats{}, errors.New("WAV is missing fmt or data chunk")
	}
	if audioFormat != 1 || bits != 16 || channels <= 0 || sampleRate <= 0 {
		return wavStats{}, fmt.Errorf("unsupported WAV format (format=%d, bits=%d, channels=%d, rate=%d)", audioFormat, bits, channels, sampleRate)
	}

	sampleCount := len(pcm) / 2
	if sampleCount == 0 {
		return wavStats{}, nil
	}
	var sumSquares float64
	for i := 0; i+1 < len(pcm); i += 2 {
		sample := float64(int16(binary.LittleEndian.Uint16(pcm[i : i+2])))
		sumSquares += sample * sample
	}
	frames := sampleCount / channels
	return wavStats{
		Duration: time.Duration(float64(frames) / float64(sampleRate) * float64(time.Second)),
		RMS:      math.Sqrt(sumSquares / float64(sampleCount)),
	}, nil
}
