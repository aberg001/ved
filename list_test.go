package main

import (
	"os"
	"strings"
	"testing"
)

func TestTailReadPinsPerformLines(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/in.txt"
	if err := os.WriteFile(path, []byte("a\nb\n"), 0644); err != nil {
		t.Fatal(err)
	}
	l := NewList("", []string{"old"})
	if l.commitTail("r "+path, false) {
		t.Fatal("quit")
	}
	n := l.Nodes[0]
	if !n.Pin || n.State == nil {
		t.Fatalf("pin=%v state=%v", n.Pin, n.State)
	}
	if strings.Join(n.State.Lines, "|") != "old|a|b" {
		t.Fatalf("stored %q", n.State.Lines)
	}
	plain, _, err := Apply(l.Root, "r "+path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(plain.Lines, "|") != "old" {
		t.Fatalf("Apply spliced %q", plain.Lines)
	}
}

func TestScreenMatchesWrite(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/out.txt"
	l := NewList("", []string{"one", "two", "three"})
	if l.commitTail("1d", false) {
		t.Fatal("quit")
	}
	l.Nodes = append(l.Nodes, Node{Text: "a", Open: true})
	l.Cursor = len(l.Nodes)
	if l.Nodes[1].State != nil {
		t.Fatal("header enter stored a state")
	}
	l.Nodes[1].Text += "\nX"
	if l.finishOpen(1) {
		t.Fatal("quit")
	}
	l.Cursor = len(l.Nodes)
	shown, _ := l.emptyPromptPair()
	if strings.Join(shown.Lines, "|") != "two|X|three" || shown.Dot != 2 {
		t.Fatalf("paint %q dot %d", shown.Lines, shown.Dot)
	}
	if l.commitTail("w "+path, false) {
		t.Fatal("w quit")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "two\nX\nthree\n" {
		t.Fatalf("file %q", data)
	}
}

func TestHeaderEnterDoesNotWrite(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/out.txt"
	l := NewList("", []string{"x"})
	l.Nodes = append(l.Nodes, Node{Text: "G/x/", Open: true})
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("file exists before dot: %v", err)
	}
	l.Nodes[0].Text = "G/x/\nw " + path
	if l.finishOpen(0) {
		t.Fatal("quit")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "x\n" {
		t.Fatalf("file %q", data)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func dirtyList() *StateList {
	l := NewList("t.txt", []string{"alpha", "beta"})
	if l.commitTail("1d", false) {
		panic("delete quit")
	}
	return l
}

func TestSecondQuitQuitsDirtyBuffer(t *testing.T) {
	l := dirtyList()
	if l.commitTail("q", false) {
		t.Fatal("first q quit")
	}
	if !l.WarnedQuit || !strings.Contains(l.tipState().Msg, "q again") {
		t.Fatalf("warned %v msg %q", l.WarnedQuit, l.tipState().Msg)
	}
	l.Cursor = 0
	l.afterMove(false)
	l.Cursor = len(l.Nodes)
	l.afterMove(true)
	if !l.WarnedQuit {
		t.Fatal("walking history cleared the warning")
	}
	if !l.commitTail("q", false) {
		t.Fatal("second q stayed")
	}
}

func TestOtherCommandMakesQuitWarnAgain(t *testing.T) {
	l := dirtyList()
	if l.commitTail("q", false) {
		t.Fatal("first q quit")
	}
	if l.commitTail("p", false) {
		t.Fatal("print quit")
	}
	if l.WarnedQuit {
		t.Fatal("print left the warning set")
	}
	if l.commitTail("q", false) {
		t.Fatal("q after print quit")
	}
	if !l.WarnedQuit || !strings.Contains(l.tipState().Msg, "q again") {
		t.Fatalf("second warning %v msg %q", l.WarnedQuit, l.tipState().Msg)
	}

	if l.commitTail("bogus", false) {
		t.Fatal("bogus quit")
	}
	if l.WarnedQuit {
		t.Fatal("failed command left the warning set")
	}

	l.editNode(0, "2d")
	l.WarnedQuit = true
	l.editNode(0, "1d")
	if l.WarnedQuit {
		t.Fatal("history edit left the warning set")
	}

	l.WarnedQuit = true
	if !l.undo() {
		t.Fatal("undo")
	}
	if l.WarnedQuit {
		t.Fatal("undo left the warning set")
	}
}
