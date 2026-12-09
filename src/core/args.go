package core

import (
	"errors"
	"strings"
	"unicode"
)

// ErrUnmatchedQuote is returned by SplitArgs when a quote is never closed.
var ErrUnmatchedQuote = errors.New("unmatched quote in arguments")

// SplitArgs splits an argument line typed in the launcher into separate
// arguments. Whitespace separates arguments, and single or double quotes group
// text (including spaces) into one argument; quoted and unquoted text next to
// each other join up, and "" gives an empty argument. Backslashes are kept as
// typed, never treated as escapes, so Windows paths work unquoted.
func SplitArgs(line string) ([]string, error) {
	args := []string{}
	var cur strings.Builder
	inArg := false
	var quote rune
	for _, r := range line {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote = r
			inArg = true
		case unicode.IsSpace(r):
			if inArg {
				args = append(args, cur.String())
				cur.Reset()
				inArg = false
			}
		default:
			cur.WriteRune(r)
			inArg = true
		}
	}
	if quote != 0 {
		return nil, ErrUnmatchedQuote
	}
	if inArg {
		args = append(args, cur.String())
	}
	return args, nil
}
