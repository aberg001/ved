package main

import (
	"strings"
	"testing"
)

// A sequence committed through the list matches the same commands applied
// one Apply at a time, including dot.
func TestListMatchesSequentialApply(t *testing.T) {
	lines := []string{"one", "two", "three", "four", "five"}
	cmds := []string{"t2", "m6", "4t6", "2m6", "1,2d", "$", "p", "g/three/s/three/3"}
	seq, errs := applyScript(lines, cmds...)
	if len(errs) > 0 {
		t.Fatal(errs[0])
	}
	l := NewList("", lines)
	for _, c := range cmds {
		if l.commitTail(c, false) {
			t.Fatalf("%s quit", c)
		}
	}
	got := l.Nodes[len(l.Nodes)-1].State
	if got == nil {
		t.Fatal("missing tip state")
	}
	if strings.Join(got.Lines, "|") != strings.Join(seq.Lines, "|") || got.Dot != seq.Dot {
		t.Fatalf("list %q dot %d\n seq %q dot %d", got.Lines, got.Dot, seq.Lines, seq.Dot)
	}
}
