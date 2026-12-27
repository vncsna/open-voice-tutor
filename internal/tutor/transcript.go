package tutor

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// SaveTranscript writes the full conversation to a timestamped Markdown file in
// TranscriptDir and returns its path. If a file with the same timestamp
// already exists, a numeric suffix is added rather than overwriting it.
func (e *Engine) SaveTranscript() (string, error) {
	dir := e.opts.TranscriptDir
	if dir == "" {
		dir = "."
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create transcript directory: %w", err)
	}
	if e.ended.IsZero() {
		e.ended = e.opts.Now()
	}

	base := fmt.Sprintf("voice-tutor-%s-%s", sanitizeForFilename(e.opts.Profile.ID), e.started.Format("20060102-150405"))
	path := filepath.Join(dir, base+".md")
	for i := 2; ; i++ {
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			break
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("check transcript path: %w", err)
		}
		path = filepath.Join(dir, fmt.Sprintf("%s-%d.md", base, i))
	}

	if err := os.WriteFile(path, []byte(e.RenderTranscript()), 0o600); err != nil {
		return "", fmt.Errorf("write transcript: %w", err)
	}
	return path, nil
}

// RenderTranscript builds the Markdown transcript for the current session.
func (e *Engine) RenderTranscript() string {
	p := e.opts.Profile
	var b strings.Builder

	b.WriteString("# Voice Tutor Transcript\n\n")
	fmt.Fprintf(&b, "- **Profile:** %s (`%s`)\n", p.DisplayName(), p.ID)
	if p.Description != "" {
		fmt.Fprintf(&b, "- **Description:** %s\n", strings.Join(strings.Fields(p.Description), " "))
	}
	fmt.Fprintf(&b, "- **Started:** %s\n", formatTimestamp(e.started))
	fmt.Fprintf(&b, "- **Ended:** %s\n", formatTimestamp(e.ended))
	fmt.Fprintf(&b, "- **LLM model:** `%s`\n", p.Model)
	fmt.Fprintf(&b, "- **STT model:** `%s`\n", p.STTModel)
	fmt.Fprintf(&b, "- **TTS model:** `%s`\n", p.TTSModel)
	if p.CaptureScreen {
		fmt.Fprintf(&b, "- **Screen context:** enabled (%s, target: %s)\n", e.opts.ScreenshotTool, e.opts.ScreenshotTarget)
	} else {
		b.WriteString("- **Screen context:** disabled\n")
	}
	fmt.Fprintf(&b, "- **Turns:** %d\n", len(e.turns))
	b.WriteString("\n---\n")

	if len(e.turns) == 0 {
		b.WriteString("\n_No conversation recorded._\n")
		return b.String()
	}

	for i, turn := range e.turns {
		fmt.Fprintf(&b, "\n## Turn %d — %s\n\n", i+1, formatClock(turn.At))
		b.WriteString("**You:**\n\n")
		b.WriteString(blockquote(turn.User))
		b.WriteString("\n\n")

		label := "Tutor"
		switch {
		case turn.ScreenAttached:
			label = "Tutor (screenshot attached)"
		case turn.ScreenRequested:
			label = "Tutor (voice only; screenshot unavailable)"
		}
		fmt.Fprintf(&b, "**%s:**\n\n", label)
		if strings.TrimSpace(turn.Assistant) == "" {
			if turn.Err != "" {
				fmt.Fprintf(&b, "_No reply recorded (%s)._\n", turn.Err)
			} else {
				b.WriteString("_No reply recorded._\n")
			}
			continue
		}
		b.WriteString(blockquote(turn.Assistant))
		b.WriteString("\n")
	}
	return b.String()
}

func formatTimestamp(t time.Time) string {
	if t.IsZero() {
		return "unknown"
	}
	return t.Format("2006-01-02 15:04:05 MST")
}

func formatClock(t time.Time) string {
	if t.IsZero() {
		return "unknown"
	}
	return t.Format("15:04:05")
}

func blockquote(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(strings.TrimSpace(text), "\n")
	for i, line := range lines {
		if line == "" {
			lines[i] = ">"
		} else {
			lines[i] = "> " + line
		}
	}
	return strings.Join(lines, "\n")
}

func sanitizeForFilename(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "profile"
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "profile"
	}
	return out
}
