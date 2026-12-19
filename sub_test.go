package main

import (
	"strings"
	"testing"
)

func TestSubstituteEscaping(t *testing.T) {
	cases := []struct {
		cmd, before, after string
	}{
		{"s/a/b\\/c/", "xax", "xb/cx"},
		{"s/a\\/b/-/", "a/b", "-"},
		{"s/o/[&]/", "foo", "f[o]o"},
		{"s/o/\\&/", "foo", "f&o"},
		{"s/(f)(o)/\\2\\1/", "fo", "of"},
		{"s/o/\\t/", "foo", "f\\to"},
		{"s/a/X/g", "aa", "XX"},
		{"s/a/X/", "aa", "Xa"},
		{"s/%foo/$foo/", "%foo", "$foo"},
		{"s/%foo/$$foo/", "%foo", "$$foo"},
		{"s/%(?P<foo>foo)/\\$foo/", "%foo", "foo"},
		{"s/%foo/\\$foo/", "%foo", ""},
		{"s/a/$&/", "a", "$a"},
		{"s/a/&$/", "a", "a$"},
		{"s/(f)(o)/$1/", "fo", "$1"},
		{"s$%foo$\\$foo$", "%foo", "$foo"},
	}
	for _, c := range cases {
		st := EditState{Lines: []string{c.before}, Dot: 1}
		next, _, err := Apply(st, c.cmd)
		if err != nil {
			t.Errorf("%q: %v", c.cmd, err)
			continue
		}
		if next.Lines[0] != c.after {
			t.Errorf("%q: got %q want %q", c.cmd, next.Lines[0], c.after)
		}
	}
	st := EditState{Lines: []string{"x"}, Dot: 1}
	if _, _, err := Apply(st, "s//y/"); err == nil {
		t.Error("empty pattern should error")
	}
}

func TestSubstituteFlags(t *testing.T) {
	cases := []struct {
		cmd, before, after string
	}{
		{"s/hi/bye/i", "HI there", "bye there"},
		{"s/hi/BYE/i", "Hi", "BYE"},
		{"s/hi/bye/i", "xx HI hi HI", "xx bye hi HI"},
		{"s/hi/bye/gi", "Hi hI HI", "bye bye bye"},
		{"s/hi/bye/ig", "Hi hI HI", "bye bye bye"},
		{"s/hi/bye/3", "hi hi hi hi", "hi hi bye hi"},
		{"s/hi/bye/i3", "hi hi hi hi", "hi hi bye hi"},
		{"s/hi/bye/03", "hi hi hi hi", "hi hi bye hi"},
		{"s/hi/bye/3", "hi hi HI hi", "hi hi HI bye"},
		{"s/hi/bye/3i", "hi hi HI hi", "hi hi bye hi"},
		{"s/hi/bye/1", "hi hi", "bye hi"},
		{"s/hi/bye/p", "hi hi", "bye hi"},
		{"s/(h)(i)/\\2\\1/2", "hi hi", "hi ih"},
		{"s/(hi)/[&]/i", "HI", "[HI]"},
		{"s/a/X/1", "aa", "Xa"},
		{"s/hi/bye/1i2", "hi hi hi hi hi hi hi hi hi hi hi hi", "hi hi hi hi hi hi hi hi hi hi hi bye"},
	}
	for _, c := range cases {
		st := EditState{Lines: []string{c.before}, Dot: 1}
		next, _, err := Apply(st, c.cmd)
		if err != nil {
			t.Errorf("%q: %v", c.cmd, err)
			continue
		}
		if next.Lines[0] != c.after {
			t.Errorf("%q: got %q want %q", c.cmd, next.Lines[0], c.after)
		}
	}

	st := EditState{Lines: []string{"hi hi hi", "hi hi", "hi hi hi hi"}, Dot: 1}
	next, _, err := Apply(st, "1,3s/hi/bye/3")
	if err != nil || strings.Join(next.Lines, "|") != "hi hi bye|hi hi|hi hi bye hi" || next.Dot != 3 {
		t.Fatalf("per line: %v %#v dot %d", err, next.Lines, next.Dot)
	}
	if _, _, err := Apply(EditState{Lines: []string{"hi hi"}, Dot: 1}, "s/hi/bye/3"); err == nil {
		t.Fatal("too few matches succeeded")
	}
	for _, cmd := range []string{"s/hi/bye/3g", "s/hi/bye/g3", "s/hi/bye/0g"} {
		if _, _, err := Apply(st, cmd); err == nil || !strings.Contains(err.Error(), "g and a number") {
			t.Errorf("%s: %v", cmd, err)
		}
	}
	for _, cmd := range []string{"s/hi/bye/0", "s/hi/bye/i0"} {
		if _, _, err := Apply(st, cmd); err == nil || !strings.Contains(err.Error(), "bad count") {
			t.Errorf("%s: %v", cmd, err)
		}
	}
	next, _, err = Apply(EditState{Lines: []string{"a b c"}, Dot: 1}, "s/ /\\n/2")
	if err != nil || strings.Join(next.Lines, "|") != "a b|c" || next.Dot != 2 {
		t.Fatalf("nth split: %v %#v dot %d", err, next.Lines, next.Dot)
	}
}

func TestSubstituteLiveTyping(t *testing.T) {
	st := EditState{Lines: []string{"hello"}, Dot: 1}
	next, _, err := Apply(st, "s/l/L")
	if err != nil {
		t.Fatalf("live: %v", err)
	}
	if next.Lines[0] != "heLlo" {
		t.Fatalf("live got %q", next.Lines[0])
	}
	st = EditState{Lines: []string{"x"}, Dot: 1}
	if _, _, err := Apply(st, "s/x/y\\"); err != nil {
		t.Fatalf("trailing backslash: %v", err)
	}
}

func TestSubstituteNewline(t *testing.T) {
	cases := []struct {
		cmd   string
		lines []string
		want  []string
		dot   int
	}{
		{"s/ /\\n/", []string{"hello world"}, []string{"hello", "world"}, 2},
		{"s/ /\\n/", []string{"a b c"}, []string{"a", "b c"}, 2},
		{"s/ /\\n/g", []string{"a b c"}, []string{"a", "b", "c"}, 3},
		{"s/ /\\n/g", []string{"a  b"}, []string{"a", "", "b"}, 3},
		{"1,2s/ /\\n/", []string{"a b", "c d", "keep"}, []string{"a", "b", "c", "d", "keep"}, 4},
		{"s/.*/\\n/", []string{"foo"}, []string{"", ""}, 2},
		{"s/foo/&\\n/", []string{"foo"}, []string{"foo", ""}, 2},
		{"s/foo/\\n/", []string{"foo"}, []string{"", ""}, 2},
		{"s/ /\\n", []string{"hello world"}, []string{"hello", "world"}, 2},
		{"1s/a/A/", []string{"a", "b"}, []string{"A", "b"}, 1},
		{"1,2s/a/A/", []string{"a", "x"}, []string{"A", "x"}, 2},
	}
	for _, c := range cases {
		st := EditState{Lines: append([]string(nil), c.lines...), Dot: 1}
		next, _, err := Apply(st, c.cmd)
		if err != nil {
			t.Errorf("%q: %v", c.cmd, err)
			continue
		}
		if strings.Join(next.Lines, "\x00") != strings.Join(c.want, "\x00") {
			t.Errorf("%q: got %#v want %#v", c.cmd, next.Lines, c.want)
		}
		if next.Dot != c.dot {
			t.Errorf("%q: dot %d want %d", c.cmd, next.Dot, c.dot)
		}
	}

	st := EditState{Lines: []string{"zzz"}, Dot: 1}
	if next, _, err := Apply(st, "s/ /\\n/"); err == nil || !sameLines(next.Lines, st.Lines) {
		t.Fatalf("no match: err=%v lines=%#v", err, next.Lines)
	}
	st = EditState{Lines: []string{"foo"}, Dot: 1}
	if _, _, err := Apply(st, "s/\\n/x/"); err == nil {
		t.Fatal(`s/\n/x/ matched a line`)
	}
	st = EditState{Lines: []string{"a b", "c d"}, Dot: 2}
	next, _, err := Apply(st, "s/ /\\n/")
	if err != nil || strings.Join(next.Lines, "|") != "a b|c|d" || next.Dot != 3 {
		t.Fatalf("dot line: %v %#v dot %d", err, next.Lines, next.Dot)
	}
}
