package main

import (
	"os"
	"strings"
	"testing"
)

func TestApplyDeleteThenAppend(t *testing.T) {
	prev := EditState{Lines: []string{"one", "two", "three"}, Dot: 3}
	next, _, err := Apply(prev, "1d")
	if err != nil {
		t.Fatal(err)
	}
	if prev.Lines[0] != "one" || len(prev.Lines) != 3 {
		t.Fatalf("parent mutated: %q", prev.Lines)
	}
	next, _, err = Apply(next, "a\nX\n.")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(next.Lines, "|"); got != "two|X|three" || next.Dot != 2 {
		t.Fatalf("got %q dot %d", next.Lines, next.Dot)
	}
}

func TestApplyStickyErrorSurvivesSuccess(t *testing.T) {
	st := EditState{Lines: []string{"a"}, Dot: 1}
	st, _, err := Apply(st, "99p")
	if err == nil {
		t.Fatal("expected address error")
	}
	st, _, err = Apply(st, "p")
	if err != nil {
		t.Fatal(err)
	}
	if st.StickyErr != "address out of range" {
		t.Fatalf("sticky: %q", st.StickyErr)
	}
	st, _, err = Apply(st, "h")
	if err != nil {
		t.Fatal(err)
	}
	if st.Msg != "address out of range" {
		t.Fatalf("h: %q", st.Msg)
	}
}

func TestApplyShellDoesNotRun(t *testing.T) {
	path := t.TempDir() + "/touched"
	_, effects, err := Apply(EditState{Lines: []string{"a"}, Dot: 1}, "!touch "+path)
	if err != nil {
		t.Fatal(err)
	}
	if len(effects) != 1 || effects[0].Kind != EffectShell {
		t.Fatalf("effects: %+v", effects)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("shell ran: %v", err)
	}
}

func TestApplyGlobalReadIsNotInserted(t *testing.T) {
	dir := t.TempDir()
	in := dir + "/in.txt"
	if err := os.WriteFile(in, []byte("ZZ\n"), 0644); err != nil {
		t.Fatal(err)
	}
	prev := EditState{Lines: []string{"a", "xa"}, Dot: 2}
	next, effects, err := Apply(prev, "g/a/r "+in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(next.Lines, "|") != "a|xa" {
		t.Fatalf("Apply inserted: %q", next.Lines)
	}
	n := 0
	for _, ef := range effects {
		if ef.Kind == EffectRead && !ef.Replace {
			n++
			if ef.At < 0 || ef.At > len(next.Lines) {
				t.Fatalf("At %d not an index of %q", ef.At, next.Lines)
			}
		}
	}
	if n != 2 {
		t.Fatalf("want 2 reads, got %+v", effects)
	}

	out := perform(next, effects, performOpts{files: true, shell: true})
	if out.err != nil {
		t.Fatal(out.err)
	}
	if got := strings.Join(out.state.Lines, "|"); got != "a|ZZ|xa|ZZ" {
		t.Fatalf("perform: %q", out.state.Lines)
	}
}

func TestApplyInnerWriteSeesPureSlice(t *testing.T) {
	dir := t.TempDir()
	in := dir + "/in.txt"
	out := dir + "/out.txt"
	if err := os.WriteFile(in, []byte("FILE\n"), 0644); err != nil {
		t.Fatal(err)
	}
	text := "G/x/\nr " + in + "\nw " + out
	_, effects, err := Apply(EditState{Lines: []string{"x", "x"}, Dot: 1}, text)
	if err != nil {
		t.Fatal(err)
	}
	var wrote []string
	for _, ef := range effects {
		if ef.Kind == EffectWrite {
			wrote = ef.Lines
		}
	}
	if strings.Join(wrote, "|") != "x|x" {
		t.Fatalf("write snapshot: %q effects %+v", wrote, effects)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatal("w ran during Apply")
	}
}

func TestReadRemap(t *testing.T) {
	// At == delStart on a delete stays put.
	st := EditState{Lines: []string{"a", "b", "c", "d"}, Dot: 1}
	var effects []Effect
	if err := applyTo(&st, &effects, "r /tmp/x"); err != nil {
		t.Fatal(err)
	}
	if err := applyTo(&st, &effects, "2d"); err != nil {
		t.Fatal(err)
	}
	if effects[0].At != 1 {
		t.Fatalf("2d At=%d", effects[0].At)
	}

	// At == delStart on a change stays between the predecessor and the replacement.
	st = EditState{Lines: []string{"foo", "bar"}, Dot: 1}
	effects = nil
	if err := applyTo(&st, &effects, "r /tmp/x"); err != nil {
		t.Fatal(err)
	}
	if err := applyTo(&st, &effects, "2c\nBAR"); err != nil {
		t.Fatal(err)
	}
	if effects[0].At != 1 || strings.Join(st.Lines, "|") != "foo|BAR" {
		t.Fatalf("2c At=%d lines %q", effects[0].At, st.Lines)
	}

	// m is a delete, then an insert at the adjusted destination.
	st = EditState{Lines: []string{"a", "b", "c", "d"}, Dot: 3}
	effects = nil
	if err := applyTo(&st, &effects, "r /tmp/x"); err != nil {
		t.Fatal(err)
	}
	if err := applyTo(&st, &effects, "1m3"); err != nil {
		t.Fatal(err)
	}
	if effects[0].At != 3 || strings.Join(st.Lines, "|") != "b|c|a|d" {
		t.Fatalf("m At=%d lines %q", effects[0].At, st.Lines)
	}
	if effects[0].At > len(st.Lines) {
		t.Fatalf("At %d past %q", effects[0].At, st.Lines)
	}

	// s does not move indexes.
	st = EditState{Lines: []string{"a", "b"}, Dot: 1}
	effects = nil
	if err := applyTo(&st, &effects, "r /tmp/x"); err != nil {
		t.Fatal(err)
	}
	if err := applyTo(&st, &effects, "2s/b/B/"); err != nil {
		t.Fatal(err)
	}
	if effects[0].At != 1 || st.Lines[1] != "B" {
		t.Fatalf("s At=%d lines %q", effects[0].At, st.Lines)
	}

	// j remaps once per deleted line. The gap after line 2 moves onto the join.
	st = EditState{Lines: []string{"a", "b", "c"}, Dot: 2}
	effects = nil
	if err := applyTo(&st, &effects, "r /tmp/x"); err != nil {
		t.Fatal(err)
	}
	if effects[0].At != 2 {
		t.Fatalf("pre-j At=%d", effects[0].At)
	}
	if err := applyTo(&st, &effects, "1,2j"); err != nil {
		t.Fatal(err)
	}
	if effects[0].At != 1 {
		t.Fatalf("j At=%d lines %q", effects[0].At, st.Lines)
	}
}

func TestReadAfterReplaceIsRejected(t *testing.T) {
	st := EditState{Lines: []string{"x", "x"}, Dot: 1}
	var effects []Effect
	if err := applyTo(&st, &effects, "e /tmp/file"); err != nil {
		t.Fatal(err)
	}
	if err := applyTo(&st, &effects, "r /tmp/other"); err != nil {
		t.Fatal(err)
	}
	if st.StickyErr == "" {
		t.Fatal("expected sticky error")
	}
	if len(effects) != 1 || !effects[0].Replace {
		t.Fatalf("effects: %+v", effects)
	}
}

func TestBareAddressThenAppend(t *testing.T) {
	st := EditState{Lines: []string{"one", "two", "three"}, Dot: 3}
	next, _, err := Apply(st, "1")
	if err != nil {
		t.Fatal(err)
	}
	if next.Dot != 1 {
		t.Fatalf("dot %d", next.Dot)
	}
	next, _, err = Apply(next, "a\nX\n.")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(next.Lines, "|"); got != "one|X|two|three" || next.Dot != 2 {
		t.Fatalf("lines %q dot %d", next.Lines, next.Dot)
	}
}
