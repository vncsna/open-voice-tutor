package tui

import (
	"bufio"
	"bytes"
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/vncsna/open-voice-tutor/internal/profile"
)

func TestSelectorNavigation(t *testing.T) {
	tutors := []profile.Summary{{ID: "system-design", Name: "System Design"}, {ID: "behavioral-interview", Name: "Behavioral"}}
	m := newSelector(tutors, "system-design")
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = next.(selector)
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(selector)
	if !m.chosen || m.index != 1 || cmd == nil {
		t.Fatal("expected second tutor to be selected")
	}
	if !strings.Contains(m.View(), "> Behavioral") {
		t.Fatal("selection should be visible")
	}
}

func TestSelectText(t *testing.T) {
	tutors := []profile.Summary{{ID: "system-design"}, {ID: "behavioral-interview"}}
	var out bytes.Buffer
	id, err := SelectText(bufio.NewReader(strings.NewReader("invalid\n2\n")), &out, tutors, "system-design")
	if err != nil || id != "behavioral-interview" {
		t.Fatalf("selection = %q, %v", id, err)
	}
	_, err = SelectText(bufio.NewReader(strings.NewReader("q\n")), &out, tutors, "")
	if !errors.Is(err, ErrSelectionCanceled) {
		t.Fatalf("cancel = %v", err)
	}
}
