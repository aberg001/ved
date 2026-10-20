package main

import "testing"

func TestSubstituteEscaping(t *testing.T) {
	cases := []struct {
		cmd, before, after string
	}{
		{"s/a/b\\/c/", "xax", "xb/cx"},
		{"s/a\\/b/-/", "a/b", "-"},
		{"s/o/[&]/", "foo", "f[o]o"},
		{"s/o/\\&/", "foo", "f&o"},
		{"s/(f)(o)/\\2\\1/", "fo", "of"},
		{"s/o/\\n/", "foo", "f\\no"},
		{"s/a/X/g", "aa", "XX"},
		{"s/a/X/", "aa", "Xa"},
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
