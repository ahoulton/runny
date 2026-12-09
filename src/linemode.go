package main

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"runny/src/core"
	"runny/src/input"
)

type lineResult struct {
	line string
	err  error
}

// lineReader owns every stdin read in line mode. A read that is still in
// flight when Ctrl+C interrupts a prompt is kept in pending and consumed by the
// next call, so no stray reader competes with the next script for stdin.
type lineReader struct {
	in      io.Reader
	pending <-chan lineResult
}

func (l *lineReader) start() {
	if l.pending != nil {
		return
	}
	ch := make(chan lineResult, 1)
	go func() {
		line, err := core.ReadLine(l.in)
		ch <- lineResult{line, err}
	}()
	l.pending = ch
}

func (l *lineReader) readLine() (string, error) {
	l.start()
	res := <-l.pending
	l.pending = nil
	return res.line, res.err
}

func (l *lineReader) prompt(cancel <-chan struct{}) input.Action {
	for {
		l.start()
		var res lineResult
		select {
		case <-cancel:
			return input.ActionInterrupt
		case res = <-l.pending:
			l.pending = nil
		}
		if res.err != nil && res.line == "" {
			return input.ActionEsc
		}
		switch strings.ToLower(strings.TrimSpace(res.line)) {
		case "":
			return input.ActionEnter
		case "r":
			return input.ActionRestart
		case "q", "\x1b":
			return input.ActionEsc
		}
	}
}

// chooseScriptLine is the menu used when no terminal is available: a numbered
// list read line by line from stdin.
func chooseScriptLine(ui *uiIO, scripts, searchRoots []string) (string, bool) {
	labels := scriptLabels(scripts, searchRoots)
	var query string
	for {
		filtered := filterScripts(scripts, labels, query)
		fmt.Fprintln(ui.out, "Choose a Python script to run:")
		if len(filtered) == 0 {
			fmt.Fprintln(ui.out, "  (No matching scripts found)")
		}
		for i, s := range filtered {
			fmt.Fprintf(ui.out, "  %d) %s\n", i+1, labels[s])
		}
		if query != "" {
			fmt.Fprintln(ui.out, "Search: "+query)
		}
		fmt.Fprint(ui.out, "Enter a number to run, text to search, or a blank line to exit: ")

		line, err := ui.lines.readLine()
		if err != nil && line == "" {
			return "", false
		}
		t := strings.TrimSpace(line)
		if t == "" {
			return "", false
		}
		if n, err := strconv.Atoi(t); err == nil && n >= 1 && n <= len(filtered) {
			return filtered[n-1], true
		}
		query = t
	}
}
