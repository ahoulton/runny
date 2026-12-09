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

// chooseScript presents the interactive menu and returns the selected script
// path and the arguments typed for it (Tab in the menu), with true; or false if
// the user exits.
func chooseScript(ui *uiIO, scripts, searchRoots []string, cfg core.Config) (string, []string, bool) {
	if !ui.interactive {
		script, ok := chooseScriptLine(ui, scripts, searchRoots)
		return script, nil, ok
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
		return "", nil, false
	}
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "Failed to initialise terminal: %v\n", err)
		exit(1)
	}
	return m.choice, m.choiceArgs, m.choice != ""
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
	choiceArgs   []string
	done         bool
	quit         <-chan struct{}

	// argsFor is the script whose arguments are being typed (after Tab);
	// empty when the script list is shown.
	argsFor   string
	argsInput string
	argsErr   error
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
	if filtered := m.filtered(); m.selected < len(filtered) {
		prev = filtered[m.selected]
	}
	m.scripts = next
	m.labels = scriptLabels(next, m.searchRoots)
	if prev == "" {
		return
	}
	if i := slices.Index(m.filtered(), prev); i >= 0 {
		m.selected = i
	}
}

func (m *menuModel) filtered() []string {
	return filterScripts(m.scripts, m.labels, m.query)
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

// clearQuery empties the search, keeping the highlighted script highlighted.
func (m *menuModel) clearQuery() {
	var prev string
	if filtered := m.filtered(); m.selected < len(filtered) {
		prev = filtered[m.selected]
	}
	m.query = ""
	m.selected = max(slices.Index(m.scripts, prev), 0)
}

// appendArgs adds typed or pasted text to the argument line. Control
// characters (such as the newlines of a multi-line paste) become spaces so
// words on separate lines stay separate arguments.
func (m *menuModel) appendArgs(s string) {
	m.argsInput += strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	m.argsErr = nil
}

// updateArgs handles a key press while arguments are being typed.
func (m *menuModel) updateArgs(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "enter":
		args, err := core.SplitArgs(m.argsInput)
		if err != nil {
			m.argsErr = err
			return nil
		}
		m.choice = m.argsFor
		m.choiceArgs = args
		m.done = true
		return tea.Quit
	case "esc":
		m.argsFor, m.argsInput, m.argsErr = "", "", nil
	case "ctrl+c":
		m.done = true
		return tea.Quit
	case "backspace":
		if m.argsInput != "" {
			_, size := utf8.DecodeLastRuneInString(m.argsInput)
			m.argsInput = m.argsInput[:len(m.argsInput)-size]
			m.argsErr = nil
		}
	case "tab":
	default:
		if msg.Text != "" {
			m.appendArgs(msg.Text)
		}
	}
	return nil
}

func (m *menuModel) maxVisible() int {
	return max(m.height-8, 5)
}

func (m *menuModel) clamp() {
	n := len(m.filtered())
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
		if m.argsFor != "" {
			m.appendArgs(msg.Content)
		} else {
			m.appendQuery(msg.Content)
		}
	case tea.KeyPressMsg:
		if m.argsFor != "" {
			return m, m.updateArgs(msg)
		}
		filtered := m.filtered()
		switch msg.String() {
		case "up":
			if len(filtered) > 0 {
				m.selected = (m.selected - 1 + len(filtered)) % len(filtered)
			}
		case "down":
			if len(filtered) > 0 {
				m.selected = (m.selected + 1) % len(filtered)
			}
		case "pgup":
			m.selected = max(m.selected-m.maxVisible(), 0)
		case "pgdown":
			m.selected = min(m.selected+m.maxVisible(), len(filtered)-1)
		case "home":
			m.selected = 0
		case "end":
			m.selected = len(filtered) - 1
		case "enter":
			if len(filtered) > 0 {
				m.choice = filtered[m.selected]
				m.done = true
				return m, tea.Quit
			}
		case "tab":
			if len(filtered) > 0 {
				m.argsFor = filtered[m.selected]
			}
		case "esc":
			if m.query != "" {
				m.clearQuery()
				break
			}
			m.done = true
			return m, tea.Quit
		case "ctrl+c":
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

	if m.argsFor != "" {
		lines := []string{
			"Type arguments for " + m.labelFor(m.argsFor) + ", Enter to run, Esc to go back.",
			"Arguments: " + m.argsInput,
		}
		if m.argsErr != nil {
			lines = append(lines, "", "Cannot run: "+m.argsErr.Error()+".")
		}
		return tea.NewView(strings.Join(lines, "\n"))
	}

	refresh := ", F5 to refresh"
	if m.autoRefresh {
		refresh = ""
	}
	escape := "Esc to exit"
	if m.query != "" {
		escape = "Esc to clear search"
	}
	header := "Use UP / DOWN to move, Enter to run, Tab to add arguments" + refresh + ", " + escape + "."
	searchLine := "Search: " + m.query
	if m.query == "" {
		searchLine = "Type to search..."
	}
	lines := []string{header, searchLine, "", "Choose a Python script to run:"}

	filtered := m.filtered()
	if len(filtered) == 0 {
		lines = append(lines, "  (No matching scripts found)")
		return tea.NewView(strings.Join(lines, "\n"))
	}

	if m.scrollOffset > 0 {
		lines = append(lines, "  ...")
	}
	visibleEnd := min(m.scrollOffset+m.maxVisible(), len(filtered))
	for i := m.scrollOffset; i < visibleEnd; i++ {
		rel := m.labelFor(filtered[i])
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

func (m *menuModel) labelFor(script string) string {
	if label, ok := m.labels[script]; ok {
		return label
	}
	return filepath.Base(script)
}

// scriptLabels maps each script to the label shown for it in the menu.
func scriptLabels(scripts, searchRoots []string) map[string]string {
	labels := make(map[string]string, len(scripts))
	for _, s := range scripts {
		labels[s] = core.GetRelPath(s, searchRoots)
	}
	return labels
}

// filterScripts returns scripts whose displayed label (the path relative to
// its search root, so folder names match too) contains the query,
// case-insensitively. Both sides use forward slashes, so on Windows typing
// tools/x matches tools\x.py. A script without a label matches on its
// filename.
func filterScripts(scripts []string, labels map[string]string, query string) []string {
	if query == "" {
		return scripts
	}

	lowerQuery := strings.ToLower(filepath.ToSlash(query))
	var result []string
	for _, s := range scripts {
		label, ok := labels[s]
		if !ok {
			label = filepath.Base(s)
		}
		if strings.Contains(strings.ToLower(filepath.ToSlash(label)), lowerQuery) {
			result = append(result, s)
		}
	}
	return result
}
