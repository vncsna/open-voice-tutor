package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/vncsna/open-voice-tutor/internal/tutor"
)

func TestControlsAndEvents(t *testing.T) {
	commands := make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := model{width: 30, height: 9, status: "ready", commands: commands, cancel: cancel}
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeySpace})
	m = next.(model)
	if !m.pending || len(commands) != 1 {
		t.Fatal("space should request recording")
	}
	<-commands
	next, _ = m.Update(tutor.Event{Kind: "status", Text: "recording"})
	m = next.(model)
	if m.pending || m.status != "recording" {
		t.Fatal("recording status not applied")
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeySpace})
	m = next.(model)
	if len(commands) != 1 {
		t.Fatal("space should request stop")
	}
	next, _ = m.Update(tutor.Event{Kind: "user", Text: strings.Repeat("hello ", 25)})
	m = next.(model)
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyUp})
	m = next.(model)
	if m.offset == 0 {
		t.Fatal("conversation should scroll")
	}
	next, _ = m.Update(tutor.Event{Kind: "error", Text: "\x1b[31mfailed\x1b[0m"})
	m = next.(model)
	if m.offset != 0 || !strings.Contains(m.View(), "Error: failed") {
		t.Fatal("error should be visible")
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if !next.(model).closing || ctx.Err() == nil {
		t.Fatal("quit should cancel engine")
	}
}

func TestNoRecordingWhileProcessing(t *testing.T) {
	commands := make(chan struct{}, 1)
	m := model{status: "thinking", commands: commands}
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeySpace})
	if len(commands) != 0 {
		t.Fatal("unexpected recording request")
	}
}

func TestSpaceStopsSpeaking(t *testing.T) {
	commands := make(chan struct{}, 1)
	m := model{width: 80, height: 9, status: "speaking", commands: commands}
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeySpace})
	m = next.(model)
	if len(commands) != 1 || !m.pending {
		t.Fatal("space during speaking should request stop")
	}
	<-commands
	next, _ = m.Update(tutor.Event{Kind: "status", Text: "ready"})
	m = next.(model)
	if m.pending || m.status != "ready" {
		t.Fatal("ready status should clear the pending stop")
	}
}
