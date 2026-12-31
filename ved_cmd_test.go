package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeVed(t *testing.T, dir, name, body string) {
	t.Helper()
	path := filepath.Join(dir, "ved-"+name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0755); err != nil {
		t.Fatal(err)
	}
}

func TestApplyFilterDoesNotRun(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "ran")
	writeVed(t, dir, "mark", "touch "+marker+"\ncat\n")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	prev := EditState{Lines: []string{"one", "two"}, Dot: 2}
	next, effects, err := Apply(prev, ":mark")
	if err != nil {
		t.Fatal(err)
	}
	if !sameLines(next.Lines, prev.Lines) || next.Dot != 2 {
		t.Fatalf("Apply changed the buffer: %q dot %d", next.Lines, next.Dot)
	}
	if len(effects) != 1 || effects[0].Kind != EffectFilter || effects[0].Name != "mark" {
		t.Fatalf("effects: %+v", effects)
	}
	if effects[0].HasRange {
		t.Fatal("unaddressed :mark recorded a range")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("filter ran during Apply: %v", err)
	}
}

func TestFilterReplacesBufferAndKeepsDot(t *testing.T) {
	dir := t.TempDir()
	writeVed(t, dir, "upper", "tr a-z A-Z\n")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	st := EditState{Lines: []string{"one", "two", "three"}, Dot: 2, Marks: map[byte]int{'a': 1}}
	next, effects, err := Apply(st, ":upper")
	if err != nil {
		t.Fatal(err)
	}
	out := perform(next, effects, performOpts{files: true, shell: true})
	if out.err != nil {
		t.Fatal(out.err)
	}
	if got := strings.Join(out.state.Lines, "|"); got != "ONE|TWO|THREE" {
		t.Fatalf("lines %q", out.state.Lines)
	}
	if out.state.Dot != 2 {
		t.Fatalf("dot %d, want 2", out.state.Dot)
	}
	if len(out.state.Marks) != 0 {
		t.Fatalf("marks kept: %v", out.state.Marks)
	}
	if !out.pinned {
		t.Fatal("filter result was not pinned")
	}
}

func TestFilterDotFallsBackToLastLine(t *testing.T) {
	dir := t.TempDir()
	writeVed(t, dir, "head1", "head -n 1\n")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	st := EditState{Lines: []string{"one", "two", "three"}, Dot: 3}
	next, effects, err := Apply(st, ":head1")
	if err != nil {
		t.Fatal(err)
	}
	out := perform(next, effects, performOpts{files: true, shell: true})
	if out.err != nil {
		t.Fatal(out.err)
	}
	if got := strings.Join(out.state.Lines, "|"); got != "one" || out.state.Dot != 1 {
		t.Fatalf("lines %q dot %d", out.state.Lines, out.state.Dot)
	}
}

func TestFilterPassesArgsEnvAndStdin(t *testing.T) {
	dir := t.TempDir()
	writeVed(t, dir, "show", `printf 'dot=%s\n' "$VED_DOT"
printf 'start=%s\n' "${VED_START-unset}"
printf 'end=%s\n' "${VED_END-unset}"
printf 'args=%s\n' "$*"
printf 'stdin=\n'
cat
`)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("VED_START", "99")
	t.Setenv("VED_END", "99")

	st := EditState{Lines: []string{"aa", "bb"}, Dot: 2}
	next, effects, err := Apply(st, "1,2:show left right")
	if err != nil {
		t.Fatal(err)
	}
	if len(effects) != 1 || !effects[0].HasRange || effects[0].Start != 1 || effects[0].End != 2 {
		t.Fatalf("range: %+v", effects)
	}
	if strings.Join(effects[0].Args, " ") != "left right" {
		t.Fatalf("args %q", effects[0].Args)
	}
	out := perform(next, effects, performOpts{files: true, shell: true})
	if out.err != nil {
		t.Fatal(out.err)
	}
	want := "dot=2|start=1|end=2|args=left right|stdin=|aa|bb"
	if got := strings.Join(out.state.Lines, "|"); got != want {
		t.Fatalf("got %q want %q", got, want)
	}

	next, effects, err = Apply(st, ":show")
	if err != nil {
		t.Fatal(err)
	}
	out = perform(next, effects, performOpts{files: true, shell: true})
	if out.err != nil {
		t.Fatal(out.err)
	}
	got := strings.Join(out.state.Lines, "|")
	if !strings.Contains(got, "start=unset") || !strings.Contains(got, "end=unset") {
		t.Fatalf("unaddressed range leaked: %q", got)
	}
}

func TestFilterFailureKeepsBuffer(t *testing.T) {
	dir := t.TempDir()
	writeVed(t, dir, "boom", "echo changed\necho boom >&2\nexit 1\n")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	st := EditState{Lines: []string{"keep"}, Dot: 1}
	next, effects, err := Apply(st, ":boom")
	if err != nil {
		t.Fatal(err)
	}
	out := perform(next, effects, performOpts{files: true, shell: true})
	if out.err == nil || !strings.Contains(out.err.Error(), "boom") {
		t.Fatalf("err %v", out.err)
	}
	if got := strings.Join(out.state.Lines, "|"); got != "keep" || out.pinned {
		t.Fatalf("lines %q pin %v", out.state.Lines, out.pinned)
	}

	next, effects, err = Apply(st, ":missing")
	if err != nil {
		t.Fatal(err)
	}
	out = perform(next, effects, performOpts{files: true, shell: true})
	if out.err == nil || out.err.Error() != "ved-missing: not found" {
		t.Fatalf("missing: %v", out.err)
	}
	if got := strings.Join(out.state.Lines, "|"); got != "keep" {
		t.Fatalf("missing changed lines: %q", out.state.Lines)
	}
}

func TestFilterLeavesBufferDirty(t *testing.T) {
	dir := t.TempDir()
	writeVed(t, dir, "upper", "tr a-z A-Z\n")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	l := NewList("t.txt", []string{"one", "two"})
	if l.commitTail(":upper", false) {
		t.Fatal("filter quit")
	}
	if !l.Nodes[0].Pin || !l.Nodes[0].Ran {
		t.Fatalf("pin %v ran %v", l.Nodes[0].Pin, l.Nodes[0].Ran)
	}
	if got := strings.Join(l.Nodes[0].State.Lines, "|"); got != "ONE|TWO" {
		t.Fatalf("lines %q", l.Nodes[0].State.Lines)
	}
	if !l.modified(l.Nodes[0].State.Lines) {
		t.Fatal("filtered buffer was marked clean")
	}
}

func TestPruneKeepsPinnedFilter(t *testing.T) {
	dir := t.TempDir()
	writeVed(t, dir, "upper", "tr a-z A-Z\n")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	var cmds []string
	for i := 0; i < 3; i++ {
		cmds = append(cmds, "p")
	}
	cmds = append(cmds, ":upper")
	for len(cmds) < 20 {
		cmds = append(cmds, "p")
	}
	l := commitAll(t, []string{"old"}, cmds)
	if !l.Nodes[3].Pin || l.Nodes[3].State == nil {
		t.Fatal("filter was not pinned")
	}
	want := append([]string(nil), l.Nodes[3].State.Lines...)
	if strings.Join(want, "|") != "OLD" {
		t.Fatalf("filter lines %q", want)
	}
	l.afterMove(true)
	n := l.Nodes[3]
	if !n.Pin || n.State == nil || !sameLines(n.State.Lines, want) {
		t.Fatalf("pin %v lines %v", n.Pin, n.State)
	}
}

func TestFilterRangeWhileTyping(t *testing.T) {
	st := EditState{Lines: []string{"one", "two", "three", "four"}, Dot: 4}
	l1, l2, ok := filterRange(st, "2,3:upper")
	if !ok || l1 != 2 || l2 != 3 {
		t.Fatalf("2,3:upper -> %d,%d ok %v", l1, l2, ok)
	}
	l1, l2, ok = filterRange(st, "2,3:")
	if !ok || l1 != 2 || l2 != 3 {
		t.Fatalf("unfinished name -> %d,%d ok %v", l1, l2, ok)
	}
	if _, _, ok := filterRange(st, ":upper"); ok {
		t.Fatal("unaddressed command highlighted a range")
	}
	if _, _, ok := filterRange(st, "2,3:set nu"); ok {
		t.Fatal(":set highlighted a range")
	}
	if _, _, ok := filterRange(st, "2,3d"); ok {
		t.Fatal("delete highlighted a filter range")
	}
	l1, l2, ok = filterRange(st, "/two/:show")
	if !ok || l1 != 2 || l2 != 2 {
		t.Fatalf("search address -> %d,%d ok %v", l1, l2, ok)
	}
	if st.LastRegex != "" {
		t.Fatalf("range parse changed LastRegex to %q", st.LastRegex)
	}
}

func TestSetAndHelpStayIntrinsic(t *testing.T) {
	next, effects, err := Apply(EditState{}, ":set nu")
	if err != nil || next.StickyErr != "" || len(effects) != 0 || !next.ShowNumbers {
		t.Fatalf("set: err %v sticky %q effects %+v nu %v", err, next.StickyErr, effects, next.ShowNumbers)
	}
	next, effects, err = Apply(EditState{}, ":help set")
	if err != nil || len(effects) != 0 || !strings.Contains(next.Msg, ":set") {
		t.Fatalf("help: err %v effects %+v msg %q", err, effects, next.Msg)
	}
	next, effects, err = Apply(EditState{}, ":../x")
	if err != nil || len(effects) != 0 || next.StickyErr != "bad command name: ../x" {
		t.Fatalf("slash: err %v effects %+v sticky %q", err, effects, next.StickyErr)
	}
}
