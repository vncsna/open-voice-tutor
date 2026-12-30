// Package tui provides the interactive terminal dashboard.
package tui

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/vncsna/open-voice-tutor/internal/media"
	"github.com/vncsna/open-voice-tutor/internal/tutor"
)

type result struct {
	err error
}

type model struct {
	name, profile         string
	screen                bool
	audio                 string
	captureBackend        string
	status                string
	entries               []string
	width, height, offset int
	pending, closing      bool
	commands              chan<- struct{}
	events                <-chan any
	results               <-chan result
	cancel                context.CancelFunc
	result                result
}

// Run owns the terminal until the engine has stopped and saved its transcript.
func Run(ctx context.Context, opts tutor.Options) error {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	commands := make(chan struct{}, 1)
	events := make(chan any, 128)
	results := make(chan result, 1)
	output := opts.Stdout
	if output == nil {
		output = os.Stdout
	}
	opts.Commands = commands
	opts.Stdout, opts.Stderr = io.Discard, io.Discard
	opts.Observe = func(e tutor.Event) {
		select {
		case events <- e:
		case <-runCtx.Done():
		}
	}
	engine, err := tutor.New(opts)
	if err != nil {
		return err
	}
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		err := engine.Run(runCtx)
		results <- result{err: err}
	}()
	m := model{name: opts.Profile.DisplayName(), profile: opts.Profile.ID,
		screen: opts.Profile.CaptureScreen, audio: opts.AudioBackend, captureBackend: media.CaptureBackend(), status: "starting", width: 80, height: 24,
		commands: commands, events: events, results: results, cancel: cancel}
	// The application context handles OS signals so the engine can save
	// before the terminal exits.
	if m.screen {
		if notice := media.CapturePermissionNotice(); notice != "" {
			m.entries = append(m.entries, "Info: "+notice)
		}
	}
	p := tea.NewProgram(m, tea.WithoutSignalHandler(), tea.WithAltScreen(), tea.WithInput(opts.Stdin), tea.WithOutput(output))
	final, uiErr := p.Run()
	cancel()
	<-finished
	if path := engine.TranscriptPath(); path != "" {
		fmt.Fprintf(output, "Transcript saved to %s\n", path)
	}
	if uiErr != nil {
		return uiErr
	}
	if final, ok := final.(model); ok {
		return final.result.err
	}
	return nil
}

func waitEvent(events <-chan any, results <-chan result) tea.Cmd {
	return func() tea.Msg {
		select {
		case e := <-events:
			return e
		case r := <-results:
			return r
		}
	}
}

func (m model) Init() tea.Cmd { return waitEvent(m.events, m.results) }

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = v.Width, v.Height
		if m.offset > m.maxOffset() {
			m.offset = m.maxOffset()
		}
	case result:
		m.result = v
		return m, tea.Quit
	case tutor.Event:
		switch v.Kind {
		case "status":
			if !m.closing {
				m.status = v.Text
			}
			m.pending = false
		case "user", "assistant", "warning", "error", "notice":
			label := map[string]string{"user": "You", "assistant": "Tutor", "warning": "Warning", "error": "Error", "notice": "Info"}[v.Kind]
			m.entries = append(m.entries, label+": "+cleanText(v.Text))
			m.offset = 0
		}
		return m, waitEvent(m.events, m.results)
	case tea.KeyMsg:
		switch v.String() {
		case "q", "Q", "ctrl+c":
			m.closing = true
			m.status = "saving"
			m.cancel()
		case " ", "space":
			if !m.closing && !m.pending && (m.status == "ready" || m.status == "recording" || m.status == "speaking") {
				select {
				case m.commands <- struct{}{}:
					m.pending = true
				default:
				}
			}
		case "up":
			m.offset++
			if max := m.maxOffset(); m.offset > max {
				m.offset = max
			}
		case "down":
			if m.offset > 0 {
				m.offset--
			}
		}
	}
	return m, nil
}

// Terminal escape sequences and control characters from model output are
// removed before rendering them in the dashboard.
func cleanText(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' {
			return r
		}
		if r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, ansi.Strip(s))
}

func (m model) lines() []string {
	width := m.width - 2
	if width < 1 {
		width = 1
	}
	var lines []string
	for i, entry := range m.entries {
		if i > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, strings.Split(ansi.Wrap(entry, width, " "), "\n")...)
	}
	return lines
}

func (m model) maxOffset() int {
	rows := m.height - 5
	if rows < 1 {
		rows = 1
	}
	n := len(m.lines()) - rows
	if n < 0 {
		return 0
	}
	return n
}

func (m model) View() string {
	width := m.width
	if width < 1 {
		width = 1
	}
	style := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("39"))
	header := cleanText(m.name) + "  |  " + cleanText(m.profile)
	screen := "off"
	if m.screen {
		screen = "on"
	}
	header = ansi.Truncate(header, width, "")
	rows := m.height - 5
	if rows < 1 {
		rows = 1
	}
	lines := m.lines()
	end := len(lines) - m.offset
	if end < 0 {
		end = 0
	}
	start := end - rows
	if start < 0 {
		start = 0
	}
	body := append([]string(nil), lines[start:end]...)
	if len(body) == 0 {
		body = append(body, "Press Space to start talking.")
	}
	for len(body) < rows {
		body = append(body, "")
	}
	return style.Render(header) + "\n" +
		ansi.Truncate("Screen capture: "+screen+" ("+m.captureBackend+")  |  Audio: "+m.audio, width, "") + "\n" +
		strings.Join(body, "\n") + "\n" +
		ansi.Truncate("Status: "+m.status, width, "") + "\n" +
		ansi.Truncate("Space record/stop (stops speech)  ↑↓ scroll  Q quit", width, "")
}
