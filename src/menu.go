package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"runny/src/core"
)

// chooseScript presents the interactive menu and returns the selected script path.
// Returns the selected path and true, or empty string and false if the user exits.
func chooseScript(ui *uiIO, scripts, searchRoots []string, cfg core.Config) (string, bool) {
	if !ui.interactive {
		return chooseScriptLine(ui, scripts, searchRoots)
	}

	ui.setTitle("Runny")
	quit := make(chan struct{})
	m := &menuModel{
		searchRoots: searchRoots,
		cfg:         cfg,
		autoRefresh: cfg.AutoRefresh != nil && *cfg.AutoRefresh,
		quit:        quit,
	}
	m.setScripts(scripts)
	_, err := tea.NewProgram(m, tea.WithInput(ui.in), tea.WithOutput(ui.out)).Run()
	close(quit)
	if errors.Is(err, tea.ErrInterrupted) {
		return "", false
	}
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "Failed to initialise terminal: %v\n", err)
		exit(1)
	}
	return m.choice, m.choice != ""
}

type scriptsScannedMsg []string

// scanAfter rescans 2 seconds after the previous scan finished, so scans never
// run back to back. Once quit is closed (the menu has exited) the pending scan
// is skipped so it does not compete with the script for disk.
func scanAfter(roots []string, cfg core.Config, quit <-chan struct{}) tea.Cmd {
	return func() tea.Msg {
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		select {
		case <-quit:
			return nil
		case <-timer.C:
		}
		return scriptsScannedMsg(core.FindAllScripts(roots, cfg))
	}
}

type menuModel struct {
	scripts      []string
	labels       map[string]string // display label per script, rebuilt when the list changes
	searchRoots  []string
	cfg          core.Config
	autoRefresh  bool
	query        string
	selected     int
	scrollOffset int
	height       int
	choice       string
	done         bool
	quit         <-chan struct{}
}

func (m *menuModel) Init() tea.Cmd {
	if m.autoRefresh {
		return scanAfter(m.searchRoots, m.cfg, m.quit)
	}
	return nil
}

// setScripts replaces the script list, keeping the selected path selected,
// and rebuilds the display labels so View does not stat files on every render.
func (m *menuModel) setScripts(next []string) {
	var prev string
	if filtered := filterScripts(m.scripts, m.query); m.selected < len(filtered) {
		prev = filtered[m.selected]
	}
	m.scripts = next
	m.labels = make(map[string]string, len(next))
	for _, s := range next {
		m.labels[s] = core.GetRelPath(s, m.searchRoots)
	}
	if prev == "" {
		return
	}
	if i := slices.Index(filterScripts(next, m.query), prev); i >= 0 {
		m.selected = i
	}
}

func (m *menuModel) appendQuery(s string) {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	if s == "" {
		return
	}
	m.query += s
	m.selected = 0
	m.scrollOffset = 0
}

func (m *menuModel) maxVisible() int {
	return max(m.height-8, 5)
}

func (m *menuModel) clamp() {
	n := len(filterScripts(m.scripts, m.query))
	m.selected = max(min(m.selected, n-1), 0)

	maxVisible := m.maxVisible()
	if m.selected < m.scrollOffset {
		m.scrollOffset = m.selected
	}
	if m.selected >= m.scrollOffset+maxVisible {
		m.scrollOffset = m.selected - maxVisible + 1
	}
	m.scrollOffset = min(m.scrollOffset, max(n-maxVisible, 0))
}

func (m *menuModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.height = msg.Height
	case scriptsScannedMsg:
		if !slices.Equal(m.scripts, msg) {
			m.setScripts(msg)
		}
		cmd = scanAfter(m.searchRoots, m.cfg, m.quit)
	case tea.PasteMsg:
		m.appendQuery(msg.Content)
	case tea.KeyPressMsg:
		filtered := filterScripts(m.scripts, m.query)
		switch msg.String() {
		case "up":
			if len(filtered) > 0 {
				m.selected = (m.selected - 1 + len(filtered)) % len(filtered)
			}
		case "down":
			if len(filtered) > 0 {
				m.selected = (m.selected + 1) % len(filtered)
			}
		case "enter":
			if len(filtered) > 0 {
				m.choice = filtered[m.selected]
				m.done = true
				return m, tea.Quit
			}
		case "esc", "ctrl+c":
			m.done = true
			return m, tea.Quit
		case "backspace":
			if m.query != "" {
				_, size := utf8.DecodeLastRuneInString(m.query)
				m.query = m.query[:len(m.query)-size]
				m.selected = 0
				m.scrollOffset = 0
			}
		case "f5":
			if !m.autoRefresh {
				m.setScripts(core.FindAllScripts(m.searchRoots, m.cfg))
			}
		default:
			if msg.Text != "" {
				m.appendQuery(msg.Text)
			}
		}
	}
	m.clamp()
	return m, cmd
}

func (m *menuModel) View() tea.View {
	// An empty final frame erases the inline menu before the script starts.
	if m.done {
		return tea.NewView("")
	}

	header := "Use UP / DOWN to move, Enter to run, F5 to refresh, Esc to exit."
	if m.autoRefresh {
		header = "Use UP / DOWN to move, Enter to run, Esc to exit."
	}
	searchLine := "Search: " + m.query
	if m.query == "" {
		searchLine = "Type to search..."
	}
	lines := []string{header, searchLine, "", "Choose a Python script to run:"}

	filtered := filterScripts(m.scripts, m.query)
	if len(filtered) == 0 {
		lines = append(lines, "  (No matching scripts found)")
		return tea.NewView(strings.Join(lines, "\n"))
	}

	if m.scrollOffset > 0 {
		lines = append(lines, "  ...")
	}
	visibleEnd := min(m.scrollOffset+m.maxVisible(), len(filtered))
	for i := m.scrollOffset; i < visibleEnd; i++ {
		rel := m.labels[filtered[i]]
		if i == m.selected {
			lines = append(lines, "\x1b[1;32m> "+rel+"\x1b[0m")
		} else {
			lines = append(lines, "  "+rel)
		}
	}
	if visibleEnd < len(filtered) {
		lines = append(lines, "  ...")
	}
	return tea.NewView(strings.Join(lines, "\n"))
}

// filterScripts returns scripts whose filename contains the query (case-insensitive).
func filterScripts(scripts []string, query string) []string {
	if query == "" {
		return scripts
	}

	lowerQuery := strings.ToLower(query)
	var result []string
	for _, s := range scripts {
		filename := filepath.Base(s)
		if strings.Contains(strings.ToLower(filename), lowerQuery) {
			result = append(result, s)
		}
	}
	return result
}
