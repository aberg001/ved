package main

import (
	"os"
	"strings"
	"testing"
)

func runScript(t *testing.T, initial string, cmds []string) EditState {
	t.Helper()
	st := EditState{
		Lines: splitInitial(initial),
		Dot:   len(splitInitial(initial)),
		Marks: map[byte]int{},
	}
	for _, c := range cmds {
		next, _, err := Apply(st, c)
		if err != nil {
			t.Fatalf("cmd %q: %v", c, err)
		}
		st = next
	}
	return st
}

func eq(t *testing.T, got []string, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("lines:\n got %q\nwant %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("line %d: got %q want %q", i, got[i], want[i])
		}
	}
}

func TestSubstituteAndAddress(t *testing.T) {
	st := runScript(t, "alpha\nbeta\ngamma\n", []string{"1,$s/a/A/"})
	eq(t, st.Lines, []string{"Alpha", "betA", "gAmma"})
}

func TestAppendBody(t *testing.T) {
	st := runScript(t, "one\n", []string{"2a\ntwo\n.", "1i\nzero\n."})
	eq(t, st.Lines, []string{"zero", "one", "two"})
}

func TestChangeDeleteMove(t *testing.T) {
	st := runScript(t, "a\nb\nc\nd\n", []string{"2,3c\nx\n.", "1m3", "1d"})
	eq(t, st.Lines, []string{"d", "a"})
}

func TestPartialSubNoPanic(t *testing.T) {
	st := EditState{Lines: []string{"beta"}, Dot: 1}
	for _, c := range []string{"s/beta", "s/beta/B", "s/beta/BETA/", "s/beta/BETA/g"} {
		next, _, err := Apply(st, c)
		if err != nil {
			continue
		}
		st = next
	}
}

func TestSearchAddress(t *testing.T) {
	st := runScript(t, "one\ntwo\nthree\n", []string{"/two/s/o/0/"})
	eq(t, st.Lines, []string{"one", "tw0", "three"})
}

func TestBareSearchMovesDot(t *testing.T) {
	st := runScript(t, "one\ntwo\nthree\n", []string{"/two"})
	if st.Dot != 2 || st.Msg != "two" {
		t.Fatalf("dot %d msg %q", st.Dot, st.Msg)
	}
	st = runScript(t, "one\ntwo\nthree\n", []string{"?one"})
	if st.Dot != 1 || st.Msg != "one" {
		t.Fatalf("dot %d msg %q", st.Dot, st.Msg)
	}
	st = runScript(t, "one\ntwo\nthree\n", []string{"/two", "/"})
	if st.Dot != 2 {
		t.Fatalf("repeat search dot %d", st.Dot)
	}
	st = runScript(t, "one\ntwo\nthree\n", []string{"/two/d"})
	eq(t, st.Lines, []string{"one", "three"})
	if st.Dot != 2 {
		t.Fatalf("dot after delete %d", st.Dot)
	}
	base := EditState{Lines: []string{"one", "two"}, Dot: 2, Marks: map[byte]int{}}
	if _, _, err := Apply(base, "/zzz"); err == nil || !strings.Contains(err.Error(), "no match") {
		t.Fatalf("missing: %v", err)
	}
}

func TestDiffLine(t *testing.T) {
	cs := DiffLine(strings.Split("a\nb\nc\n", "\n"), strings.Split("a\nB\nc\nd\n", "\n"))
	if len(cs) != 2 {
		t.Fatalf("want 2 changes, got %d: %+v", len(cs), cs)
	}
}

func TestExHelp(t *testing.T) {
	st := EditState{}
	applyEx(&st, "help i")
	if !strings.Contains(st.Msg, "insert text before") {
		t.Fatalf("help i: %q", st.Msg)
	}
	applyEx(&st, "help")
	if !strings.Contains(st.Msg, "commands:") {
		t.Fatalf("bare help: %q", st.Msg)
	}
	if !strings.Contains(st.Msg, " m ") {
		t.Fatalf("bare help lists commands: %q", st.Msg)
	}
	applyEx(&st, "help nope")
	if !strings.Contains(st.StickyErr, "no help for: nope") {
		t.Fatalf("unknown topic: StickyErr=%q", st.StickyErr)
	}
}

// wq writes the buffer then quits; a failed write must not quit.
func TestWQ(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/out.txt"

	l := NewList(path, []string{"one", "two"})
	if !l.commitTail("wq", false) {
		t.Fatal("wq did not request quit")
	}
	data, _ := os.ReadFile(path)
	if got := string(data); got != "one\ntwo\n" {
		t.Fatalf("wq wrote %q", got)
	}
	if l.Nodes[0].State == nil || l.modified(l.Nodes[0].State.Lines) {
		t.Fatal("wq left buffer marked modified")
	}

	l2 := NewList("", []string{"one"})
	if l2.commitTail("wq "+dir+"/no/such/dir/f", false) {
		t.Fatal("failed wq must not request quit")
	}
	if l2.Nodes[0].Err == "" {
		t.Fatal("expected write error")
	}
}
