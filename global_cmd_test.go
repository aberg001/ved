package main

import (
	"strings"
	"testing"
)

func run(cmds ...string) (EditState, []error) {
	return applyScript([]string{"one", "two", "three", "four", "five"}, cmds...)
}

func TestGlobalNoAddrDefaultsAll(t *testing.T) {
	st, errs := run("g/one/d")
	if len(errs) > 0 || strings.Join(st.Lines, "|") != "two|three|four|five" || st.Dot != 1 {
		t.Errorf("g: %v %q cur=%d", errs, st.Lines, st.Dot)
	}
	st, errs = run("v/e/d")
	if len(errs) > 0 {
		t.Errorf("v: %v", errs)
	}
	if strings.Join(st.Lines, "|") != "one|three|five" {
		t.Errorf("v: %q", st.Lines)
	}
}

func TestGlobalWithBody(t *testing.T) {
	st, errs := run("g/two/a\nMORE\n.")
	if len(errs) > 0 {
		t.Errorf("g+body: %v", errs)
		return
	}
	got := strings.Join(st.Lines, "|")
	want := "one|two|MORE|three|four|five"
	if got != want || st.Dot != 2 {
		t.Errorf("g+body: got %q want %q cur=%d", got, want, st.Dot)
	}
}

func TestGlobalBottomUp(t *testing.T) {
	st, errs := run("g/.*/d")
	if len(errs) > 0 || len(st.Lines) != 0 {
		t.Errorf("g delete-all: %v %q", errs, st.Lines)
	}
}

func TestJoinMarkListZ(t *testing.T) {
	st, errs := run("2j")
	if len(errs) > 0 || strings.Join(st.Lines, "|") != "one|two|three|four|five" || st.Dot != 2 {
		t.Errorf("j: %v %q cur=%d", errs, st.Lines, st.Dot)
	}
	st, errs = run("1", "j")
	if len(errs) > 0 || strings.Join(st.Lines, "|") != "one two|three|four|five" || st.Dot != 1 {
		t.Errorf("j bare: %v %q cur=%d", errs, st.Lines, st.Dot)
	}
	st, errs = run("2,3j")
	if len(errs) > 0 || strings.Join(st.Lines, "|") != "one|two three|four|five" {
		t.Errorf("j range: %v %q", errs, st.Lines)
	}
	st = EditState{Lines: []string{"one", "two", "three", "four", "five"}, Dot: 5, Marks: map[byte]int{}, Filename: "t.txt"}
	var err error
	st, _, err = Apply(st, "1")
	if err != nil {
		t.Fatal(err)
	}
	st, _, err = Apply(st, "kx")
	if err != nil {
		t.Fatalf("k: %v", err)
	}
	st, _, err = Apply(st, "'x")
	if err != nil || st.Dot != 1 {
		t.Errorf("'x: %v cur=%d", err, st.Dot)
	}
	st, _, err = Apply(st, "kq")
	if err != nil {
		t.Fatalf("kq: %v", err)
	}
	st, _, err = Apply(st, "3")
	if err != nil {
		t.Fatal(err)
	}
	st, _, err = Apply(st, "'q")
	if err != nil || st.Dot != 1 {
		t.Errorf("'q: %v cur=%d", err, st.Dot)
	}
	_, errs = run("1", "'q")
	if len(errs) == 0 || errs[0].Error() != "no such mark" {
		t.Errorf("unset mark: %v", errs)
	}
	st, errs = run("1", "z2")
	if len(errs) > 0 || st.Dot != 3 {
		t.Errorf("z: %v cur=%d", errs, st.Dot)
	}
}

func TestSedLikeCmds(t *testing.T) {
	st, errs := run("1,2m$")
	if len(errs) > 0 || strings.Join(st.Lines, "|") != "three|four|five|one|two" || st.Dot != 5 {
		t.Errorf("m: %v %q cur=%d", errs, st.Lines, st.Dot)
	}
	st, errs = run("1t$")
	if len(errs) > 0 || strings.Join(st.Lines, "|") != "one|two|three|four|five|one" || st.Dot != 6 {
		t.Errorf("t: %v %q cur=%d", errs, st.Lines, st.Dot)
	}
	st, errs = run("$", "i\n\x07\n.\n")
	if len(errs) > 0 {
		t.Errorf("append ctrl: %v", errs)
	}
	if len(st.Lines) != 6 {
		t.Fatalf("append: %q", st.Lines)
	}
	if got := st.Lines[4]; got != "\x07" {
		t.Errorf("append: %q", got)
	}
}

func TestHelpH(t *testing.T) {
	st, _ := run("h")
	if st.Msg != "" {
		t.Errorf("h fresh: %q", st.Msg)
	}
	st, errs := applyScript([]string{"one", "two", "three"}, "999p", "p", "h")
	if len(errs) != 1 {
		t.Fatalf("errs: %v", errs)
	}
	if st.Msg != "address out of range" {
		t.Errorf("h: %q", st.Msg)
	}
	if st.StickyErr != "address out of range" {
		t.Errorf("sticky: %q", st.StickyErr)
	}
	if len(helpTopics) == 0 {
		t.Errorf("helpTopics empty")
	}
}

func TestUndoPop(t *testing.T) {
	l := NewList("t.txt", []string{"one", "two", "three"})
	l.commitTail("s/three/THREE/", false)
	if l.Nodes[0].State == nil || strings.Join(l.Nodes[0].State.Lines, "|") != "one|two|THREE" {
		t.Fatalf("applied: %+v", l.Nodes)
	}
	if !l.undo() {
		t.Fatal("undo")
	}
	shown, _ := l.emptyPromptPair()
	if strings.Join(shown.Lines, "|") != "one|two|three" {
		t.Errorf("undo: %q", shown.Lines)
	}
}
