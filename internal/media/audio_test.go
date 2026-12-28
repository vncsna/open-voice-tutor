//go:build linux

package media

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fakeParecordScript() string {
	return `#!/bin/sh
for last; do :; done
trap 'printf "fake-pcm-payload-0123456789-abcdefghijklmnopqrstuvwxyz" >> "$last"; exit 0' INT TERM
printf 'RIFF0000WAVEfmt ' > "$last"
echo "parecord $*" >> "$FAKE_LOG"
while :; do sleep 0.05; done
`
}

func TestParecordRecorderStartStop(t *testing.T) {
	bin := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "tools.log")
	t.Setenv("FAKE_LOG", logPath)
	t.Setenv("PATH", prependPath(bin))
	writeExecutable(t, bin, "parecord", fakeParecordScript())

	out := filepath.Join(t.TempDir(), "input.wav")
	rec := NewParecordRecorder()
	if err := rec.Start(context.Background(), out); err != nil {
		t.Fatalf("Start: %v", err)
	}
	// Wait until the fake recorder has created the file.
	deadline := time.Now().Add(2 * time.Second)
	for {
		if info, err := os.Stat(out); err == nil && info.Size() > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("fake parecord never created the WAV file")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := rec.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) <= 44 || !strings.Contains(string(data), "fake-pcm-payload-0123456789") {
		t.Errorf("finalized WAV too small or missing payload: %q", data)
	}
	log := readLog(t, logPath)
	for _, want := range []string{
		"parecord --file-format=wav",
		"--format=s16le",
		"--rate=16000",
		"--channels=1",
		"--device=@DEFAULT_SOURCE@",
		out,
	} {
		requireContains(t, log, want)
	}
}

func TestParecordRecorderLifecycleErrors(t *testing.T) {
	rec := NewParecordRecorder()
	if err := rec.Stop(); err == nil {
		t.Error("Stop before Start should fail")
	}

	bin := t.TempDir()
	t.Setenv("FAKE_LOG", filepath.Join(t.TempDir(), "log"))
	t.Setenv("PATH", bin) // no parecord in PATH
	if err := rec.Start(context.Background(), filepath.Join(t.TempDir(), "x.wav")); err == nil || !strings.Contains(err.Error(), "parecord") {
		t.Errorf("Start without parecord error = %v", err)
	}
}

func TestParecordRecorderStopReportsExitFailure(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("FAKE_LOG", filepath.Join(t.TempDir(), "log"))
	t.Setenv("PATH", prependPath(bin))
	writeExecutable(t, bin, "parecord", `#!/bin/sh
echo "microphone disconnected" >&2
exit 7
`)
	rec := NewParecordRecorder()
	if err := rec.Start(context.Background(), filepath.Join(t.TempDir(), "x.wav")); err != nil {
		t.Fatalf("Start: %v", err)
	}
	// Give the process a moment to exit with status 7.
	time.Sleep(100 * time.Millisecond)
	err := rec.Stop()
	if err == nil || !strings.Contains(err.Error(), "microphone disconnected") {
		t.Fatalf("Stop error = %v", err)
	}
}

func TestMpvPlayer(t *testing.T) {
	bin := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "tools.log")
	t.Setenv("FAKE_LOG", logPath)
	t.Setenv("PATH", prependPath(bin))
	writeExecutable(t, bin, "mpv", `#!/bin/sh
echo "mpv $*" >> "$FAKE_LOG"
exit 0
`)
	path := filepath.Join(t.TempDir(), "reply.mp3")
	if err := os.WriteFile(path, []byte("mp3"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := (MpvPlayer{}).Play(context.Background(), path); err != nil {
		t.Fatalf("Play: %v", err)
	}
	requireContains(t, readLog(t, logPath), "mpv --no-video --really-quiet "+path)
}

func TestMpvPlayerFailure(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("FAKE_LOG", filepath.Join(t.TempDir(), "log"))
	t.Setenv("PATH", prependPath(bin))
	writeExecutable(t, bin, "mpv", `#!/bin/sh
echo "no audio device" >&2
exit 2
`)
	err := (MpvPlayer{}).Play(context.Background(), "/tmp/nope.mp3")
	if err == nil || !strings.Contains(err.Error(), "no audio device") {
		t.Fatalf("Play error = %v", err)
	}
}
