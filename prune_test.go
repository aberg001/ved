package main

import (
	"os"
	"strings"
	"testing"
)

func commitAll(t *testing.T, lines []string, cmds []string) *StateList {
	t.Helper()
	l := NewList("t.txt", lines)
	for _, c := range cmds {
		if l.commitTail(c, false) {
			t.Fatalf("quit on %q", c)
		}
	}
	l.Cursor = len(l.Nodes)
	return l
}

func marksEqual(a, b map[byte]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func nodeExempt(l *StateList, i int, emptyPrompt bool) bool {
	n := len(l.Nodes)
	node := l.Nodes[i]
	if i == n-1 || node.Pin || node.Open || i%retainEvery == 0 {
		return true
	}
	if l.Cursor < n {
		return i == l.Cursor || i == l.Cursor-1 || i == l.Cursor+1
	}
	return emptyPrompt && n >= 2 && i == n-2
}

func TestPruneRebuildsLinesDotMarks(t *testing.T) {
	cmds := []string{"1ka", "2d", "3kb", "$"}
	for len(cmds) <= retainEvery {
		cmds = append(cmds, "p")
	}
	l := commitAll(t, []string{"one", "two", "three", "four", "five"}, cmds)
	want := make([]EditState, len(l.Nodes))
	for i := range l.Nodes {
		if l.Nodes[i].State == nil {
			t.Fatalf("node %d missing state before prune", i)
		}
		want[i] = cloneState(*l.Nodes[i].State)
	}
	if want[0].Marks['a'] != 1 {
		t.Fatalf("mark a = %d", want[0].Marks['a'])
	}
	if want[1].Dot == want[0].Dot {
		t.Fatal("2d did not change dot")
	}
	if want[2].Marks['b'] == 0 {
		t.Fatalf("mark b missing: %#v", want[2].Marks)
	}
	l.prune(true)
	if l.Nodes[1].State != nil {
		t.Fatal("non-exempt node kept its state")
	}
	for i := range l.Nodes {
		l.materialize(i)
		got := l.Nodes[i].State
		if got == nil {
			t.Fatalf("node %d not rebuilt", i)
		}
		if !sameLines(got.Lines, want[i].Lines) || got.Dot != want[i].Dot || !marksEqual(got.Marks, want[i].Marks) {
			t.Fatalf("node %d lines %q dot %d marks %v\nwant lines %q dot %d marks %v",
				i, got.Lines, got.Dot, got.Marks, want[i].Lines, want[i].Dot, want[i].Marks)
		}
	}
}

func TestPruneShellDoesNotRerun(t *testing.T) {
	dir := t.TempDir()
	marker := dir + "/ran"
	cmd := "!true > " + marker
	var cmds []string
	for i := 0; i < 3; i++ {
		cmds = append(cmds, "p")
	}
	cmds = append(cmds, cmd)
	for len(cmds) < 20 {
		cmds = append(cmds, "p")
	}
	l := commitAll(t, []string{"one", "two"}, cmds)
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("shell did not run on commit: %v", err)
	}
	if l.Nodes[3].ShellOut != "!!" {
		t.Fatalf("shell status %q", l.Nodes[3].ShellOut)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	l.afterMove(true)
	if l.Nodes[3].State != nil {
		t.Fatal("shell node was exempt")
	}
	if l.Nodes[3].ShellOut != "!!" {
		t.Fatal("prune dropped ShellOut")
	}
	l.materialize(3)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("shell ran again: %v", err)
	}
	if l.Nodes[3].State == nil || l.Nodes[3].State.Msg != "!!" {
		t.Fatalf("status %v", l.Nodes[3].State)
	}
}

func TestEditedShellSaysNotRerun(t *testing.T) {
	dir := t.TempDir()
	marker := dir + "/ran"
	var cmds []string
	for i := 0; i < 3; i++ {
		cmds = append(cmds, "p")
	}
	cmds = append(cmds, "!true > "+marker)
	for len(cmds) < 8 {
		cmds = append(cmds, "p")
	}
	l := commitAll(t, []string{"one", "two"}, cmds)
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	l.editNode(0, "1p")
	if l.Nodes[3].ShellOut != "" || l.Nodes[3].State != nil {
		t.Fatalf("edit left shell %q state %v", l.Nodes[3].ShellOut, l.Nodes[3].State != nil)
	}
	l.Cursor = 3
	l.afterMove(false)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("edited shell ran: %v", err)
	}
	st := l.Nodes[3].State
	if st == nil || st.Msg != "not re-run" {
		t.Fatalf("status %v", st)
	}
}

func TestPruneWriteDoesNotTouchFile(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/out.txt"
	var cmds []string
	for i := 0; i < 5; i++ {
		cmds = append(cmds, "p")
	}
	cmds = append(cmds, "w "+path)
	for len(cmds) < 20 {
		cmds = append(cmds, "p")
	}
	l := commitAll(t, []string{"one", "two"}, cmds)
	if err := os.WriteFile(path, []byte("CLOBBER\n"), 0644); err != nil {
		t.Fatal(err)
	}
	l.afterMove(true)
	if l.Nodes[5].State != nil {
		t.Fatal("write node was exempt")
	}
	l.materialize(5)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "CLOBBER\n" {
		t.Fatalf("file changed to %q", data)
	}
}

func TestEditDropsLaterReadPin(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/in.txt"
	if err := os.WriteFile(path, []byte("FROMFILE\n"), 0644); err != nil {
		t.Fatal(err)
	}
	cmds := []string{"1d", "e " + path}
	for len(cmds) < 8 {
		cmds = append(cmds, "1p")
	}
	l := commitAll(t, []string{"one", "two", "three"}, cmds)
	if !l.Nodes[1].Pin {
		t.Fatal("e was not pinned")
	}
	if err := os.WriteFile(path, []byte("CHANGED\n"), 0644); err != nil {
		t.Fatal(err)
	}
	l.editNode(0, "2d")
	if l.Nodes[1].Pin || l.Nodes[1].State != nil {
		t.Fatalf("pin %v state %v", l.Nodes[1].Pin, l.Nodes[1].State != nil)
	}
	l.Cursor = 1
	l.afterMove(false)
	st := l.Nodes[1].State
	if st == nil {
		t.Fatal("landing did not store a state")
	}
	if strings.Join(st.Lines, "|") != "one|three" || st.Msg != "not re-read" {
		t.Fatalf("lines %q msg %q", st.Lines, st.Msg)
	}
	if l.Nodes[1].Pin {
		t.Fatal("pin came back")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "CHANGED\n" {
		t.Fatalf("file %q", data)
	}
}

func TestArrowPrunesToExemptSet(t *testing.T) {
	var cmds []string
	for len(cmds) < retainEvery+6 {
		cmds = append(cmds, "p")
	}
	l := commitAll(t, []string{"one", "two"}, cmds)
	steps := 0
	for l.Cursor > 0 && steps < retainEvery+4 {
		l.Cursor--
		l.afterMove(false)
		steps++
	}
	if steps <= retainEvery {
		t.Fatalf("walked %d nodes", steps)
	}
	for i := range l.Nodes {
		has := l.Nodes[i].State != nil
		exempt := nodeExempt(l, i, false)
		if has != exempt {
			t.Fatalf("node %d state=%v exempt=%v cursor=%d", i, has, exempt, l.Cursor)
		}
	}
}

func TestEmptyPromptKeepsDiffParent(t *testing.T) {
	l := NewList("t.txt", []string{"one", "two"})
	for i := 0; i < 20; i++ {
		if l.commitTail("p", false) {
			t.Fatal("quit")
		}
		l.afterMove(true)
	}
	n := len(l.Nodes)
	if l.Nodes[n-1].State == nil || l.Nodes[n-2].State == nil {
		t.Fatal("tip or diff parent dropped")
	}
	if l.Nodes[1].State != nil {
		t.Fatal("non-exempt node retained")
	}
	parent := l.Nodes[n-2].State
	shown, diffParent := l.emptyPromptPair()
	if l.Nodes[n-2].State != parent {
		t.Fatal("idle prompt rebuilt the diff parent")
	}
	if !sameLines(shown.Lines, parent.Lines) || !sameLines(diffParent.Lines, parent.Lines) {
		t.Fatal("empty prompt pair diverged")
	}
	saved := cloneState(*parent)
	l.Nodes[n-2].State = nil
	got := l.parentState(n - 1)
	if l.Nodes[n-2].State == nil {
		t.Fatal("missing diff parent was not regenerated")
	}
	if !sameLines(got.Lines, saved.Lines) || got.Dot != saved.Dot {
		t.Fatalf("regenerated parent lines %q dot %d, want %q dot %d", got.Lines, got.Dot, saved.Lines, saved.Dot)
	}
}

func TestPruneKeepsPinnedRead(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/in.txt"
	if err := os.WriteFile(path, []byte("a\nb\n"), 0644); err != nil {
		t.Fatal(err)
	}
	var cmds []string
	for i := 0; i < 3; i++ {
		cmds = append(cmds, "p")
	}
	cmds = append(cmds, "r "+path)
	for len(cmds) < 20 {
		cmds = append(cmds, "p")
	}
	l := commitAll(t, []string{"old"}, cmds)
	if !l.Nodes[3].Pin || l.Nodes[3].State == nil {
		t.Fatal("read was not pinned")
	}
	want := append([]string(nil), l.Nodes[3].State.Lines...)
	parent := append([]string(nil), l.Nodes[2].State.Lines...)
	if sameLines(want, parent) {
		t.Fatal("read did not change lines")
	}
	l.afterMove(true)
	n := l.Nodes[3]
	if !n.Pin || n.State == nil || !sameLines(n.State.Lines, want) {
		t.Fatalf("pin %v lines %v", n.Pin, n.State)
	}
	if sameLines(n.State.Lines, parent) {
		t.Fatal("prune put the parent lines back")
	}
}

func TestOpenNodeIsNotPrunedOrRegenerated(t *testing.T) {
	var cmds []string
	for len(cmds) < 20 {
		cmds = append(cmds, "p")
	}
	l := commitAll(t, []string{"one"}, cmds)
	sentinel := l.Nodes[5].State
	l.Nodes[5].Open = true
	l.afterMove(true)
	if l.Nodes[5].State != sentinel {
		t.Fatal("prune dropped an open node")
	}
	l.materialize(5)
	if l.Nodes[5].State != sentinel {
		t.Fatal("materialize rebuilt an open node")
	}
	l.Nodes[5].State = nil
	l.Nodes[5].Stale = false
	l.materialize(5)
	if l.Nodes[5].State != nil {
		t.Fatal("materialize stored a state on an open node")
	}
}
