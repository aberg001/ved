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
