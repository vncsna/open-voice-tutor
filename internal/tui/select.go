package tui

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/vncsna/open-voice-tutor/internal/profile"
)

// ErrSelectionCanceled indicates that no tutor was chosen.
var ErrSelectionCanceled = errors.New("tutor selection canceled")

type selector struct {
	tutors        []profile.Summary
	index         int
	chosen        bool
	width, height int
}

func newSelector(tutors []profile.Summary, preferred string) selector {
	m := selector{tutors: tutors, width: 80, height: 24}
	for i, p := range tutors {
		if p.ID == preferred {
			m.index = i
			break
		}
	}
	return m
}

func (m selector) Init() tea.Cmd { return nil }

func (m selector) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if size, ok := msg.(tea.WindowSizeMsg); ok {
		m.width, m.height = size.Width, size.Height
	}
	if key, ok := msg.(tea.KeyMsg); ok {
		switch key.String() {
		case "up", "k":
			if m.index > 0 {
				m.index--
			}
		case "down", "j":
			if m.index+1 < len(m.tutors) {
				m.index++
			}
		case "enter":
			if len(m.tutors) > 0 {
				m.chosen = true
				return m, tea.Quit
			}
		case "q", "Q", "ctrl+c", "esc":
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m selector) View() string {
	var b strings.Builder
	b.WriteString("Voice Tutor\n\nChoose a tutor\n\n")
	// Keep the highlighted tutor visible in smaller terminals.
	rows := m.height - 7
	if rows < 1 {
		rows = 1
	}
	start := 0
	if m.index >= rows {
		start = m.index - rows + 1
	}
	end := start + rows
	if end > len(m.tutors) {
		end = len(m.tutors)
	}
	for i := start; i < end; i++ {
		p := m.tutors[i]
		marker := "  "
		if i == m.index {
			marker = "> "
		}
		fmt.Fprintf(&b, "%s%s (%s)\n", marker, cleanText(p.Name), cleanText(p.ID))
	}
	if m.index < len(m.tutors) && m.tutors[m.index].Description != "" {
		fmt.Fprintf(&b, "\n%s", strings.ReplaceAll(cleanText(m.tutors[m.index].Description), "\n", " "))
	}
	b.WriteString("\n↑↓ / j k move   Enter select   Q quit")
	return b.String()
}

// Select opens the tutor picker. The preferred profile is initially highlighted.
func Select(ctx context.Context, in io.Reader, out io.Writer, tutors []profile.Summary, preferred string) (string, error) {
	if len(tutors) == 0 {
		return "", ErrSelectionCanceled
	}
	if out == nil {
		out = os.Stdout
	}
	p := tea.NewProgram(newSelector(tutors, preferred), tea.WithContext(ctx),
		tea.WithoutSignalHandler(), tea.WithAltScreen(), tea.WithInput(in), tea.WithOutput(out))
	final, err := p.Run()
	if ctx.Err() != nil {
		return "", ErrSelectionCanceled
	}
	if err != nil {
		return "", err
	}
	m := final.(selector)
	if !m.chosen {
		return "", ErrSelectionCanceled
	}
	return m.tutors[m.index].ID, nil
}

// SelectText provides the same picker for the line-based interface.
func SelectText(in *bufio.Reader, out io.Writer, tutors []profile.Summary, preferred string) (string, error) {
	if len(tutors) == 0 {
		return "", ErrSelectionCanceled
	}
	m := newSelector(tutors, preferred)
	fmt.Fprintln(out, "Choose a tutor")
	for i, p := range tutors {
		fmt.Fprintf(out, "  %d. %s (%s)\n", i+1, cleanText(p.Name), cleanText(p.ID))
	}
	for {
		fmt.Fprintf(out, "Tutor number [%d] (q to quit): ", m.index+1)
		line, err := in.ReadString('\n')
		if err != nil && len(line) == 0 {
			if errors.Is(err, io.EOF) {
				return "", ErrSelectionCanceled
			}
			return "", err
		}
		switch value := strings.TrimSpace(line); strings.ToLower(value) {
		case "":
			return tutors[m.index].ID, nil
		case "q":
			return "", ErrSelectionCanceled
		default:
			n, parseErr := strconv.Atoi(value)
			if parseErr == nil && n >= 1 && n <= len(tutors) {
				return tutors[n-1].ID, nil
			}
			fmt.Fprintln(out, "Please choose a listed number.")
		}
	}
}
