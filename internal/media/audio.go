// Package media wraps the Linux audio and screenshot tools used by the voice
// tutor: parecord for recording, mpv for playback, and scrot/maim/grim for
// screenshots.
package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Recorder is push-to-talk recording. Start begins writing to path; Stop ends
// the recording and makes sure the file is finalized.
type Recorder interface {
	Start(ctx context.Context, path string) error
	Stop() error
}

// Player plays a local audio file.
type Player interface {
	Play(ctx context.Context, path string) error
}

// CaptureResult carries a non-fatal notice from a screenshot capture, such as
// falling back from active-window capture to full-screen capture.
type CaptureResult struct {
	Warning string
}

// Capturer grabs a screenshot and writes it to outputPath.
type Capturer interface {
	Capture(ctx context.Context, outputPath string) (CaptureResult, error)
}

// ParecordRecorder records 16 kHz mono 16-bit WAV through parecord.
type ParecordRecorder struct {
	mu          sync.Mutex
	cmd         *exec.Cmd
	done        chan error
	stderr      bytes.Buffer
	stopTimeout time.Duration
}

// NewParecordRecorder creates a recorder backed by the parecord binary.
func NewParecordRecorder() *ParecordRecorder {
	return &ParecordRecorder{stopTimeout: 5 * time.Second}
}

// Start launches parecord with the output filename as its final argument.
func (r *ParecordRecorder) Start(ctx context.Context, path string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cmd != nil {
		return errors.New("recorder is already running")
	}

	cmd := exec.CommandContext(ctx, "parecord",
		"--file-format=wav",
		"--format=s16le",
		"--rate=16000",
		"--channels=1",
		"--device=@DEFAULT_SOURCE@",
		path,
	)
	r.stderr.Reset()
	cmd.Stderr = &r.stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start parecord: %w", err)
	}
	r.cmd = cmd
	done := make(chan error, 1)
	r.done = done
	go func() {
		done <- cmd.Wait()
	}()
	return nil
}

// Stop interrupts parecord so it finalizes the WAV header, waiting up to a few
// seconds before killing the process.
func (r *ParecordRecorder) Stop() error {
	r.mu.Lock()
	cmd, done := r.cmd, r.done
	r.mu.Unlock()
	if cmd == nil || done == nil {
		return errors.New("recorder is not running")
	}

	// If the process already exited (for example the context was canceled),
	// collect its result instead of signaling a finished process.
	select {
	case err := <-done:
		r.finish()
		return r.exitError(err)
	default:
	}

	_ = cmd.Process.Signal(os.Interrupt)

	timer := time.NewTimer(r.stopTimeout)
	defer timer.Stop()
	select {
	case err := <-done:
		r.finish()
		return r.exitError(err)
	case <-timer.C:
		_ = cmd.Process.Kill()
		err := <-done
		r.finish()
		return fmt.Errorf("parecord did not stop in time: %v%s", err, r.stderrSuffix())
	}
}

func (r *ParecordRecorder) finish() {
	r.mu.Lock()
	r.cmd = nil
	r.done = nil
	r.mu.Unlock()
}

func (r *ParecordRecorder) exitError(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("parecord: %w%s", err, r.stderrSuffix())
}

func (r *ParecordRecorder) stderrSuffix() string {
	// The wait goroutine has completed whenever Stop reads from done, so the
	// bytes.Buffer is no longer being written to.
	msg := strings.TrimSpace(r.stderr.String())
	if msg == "" {
		return ""
	}
	return ": " + msg
}

// MpvPlayer plays audio files through mpv with video disabled.
type MpvPlayer struct{}

// Play runs mpv --no-video --really-quiet <path>.
func (MpvPlayer) Play(ctx context.Context, path string) error {
	cmd := exec.CommandContext(ctx, "mpv", "--no-video", "--really-quiet", path)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return fmt.Errorf("mpv: %w: %s", err, msg)
		}
		return fmt.Errorf("mpv: %w", err)
	}
	return nil
}
