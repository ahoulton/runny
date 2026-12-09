package tests

import (
	"errors"
	"slices"
	"testing"

	"runny/src/core"
)

// TestSplitArgs checks how an argument line typed in the launcher is split.
func TestSplitArgs(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"", []string{}},
		{"   \t ", []string{}},
		{"a b  c", []string{"a", "b", "c"}},
		{"  --name value  ", []string{"--name", "value"}},
		{`"hello world" x`, []string{"hello world", "x"}},
		{`'single quoted' "it's"`, []string{"single quoted", "it's"}},
		{`--out="my file.txt"`, []string{"--out=my file.txt"}},
		{`a"b c"d`, []string{"ab cd"}},
		{`"" x ''`, []string{"", "x", ""}},
		{`C:\Users\me\data.csv`, []string{`C:\Users\me\data.csv`}},
		{`"C:\Program Files\x"`, []string{`C:\Program Files\x`}},
		{"ünïcode ✓", []string{"ünïcode", "✓"}},
	}
	for _, c := range cases {
		got, err := core.SplitArgs(c.in)
		if err != nil {
			t.Errorf("SplitArgs(%q) error = %v", c.in, err)
			continue
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("SplitArgs(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestSplitArgsUnmatchedQuote checks that an unclosed quote is reported
// rather than guessed at.
func TestSplitArgsUnmatchedQuote(t *testing.T) {
	for _, in := range []string{`"abc`, `a 'b`, `"a" "`, `it's`} {
		if got, err := core.SplitArgs(in); !errors.Is(err, core.ErrUnmatchedQuote) {
			t.Errorf("SplitArgs(%q) = %q, %v; want ErrUnmatchedQuote", in, got, err)
		}
	}
}
