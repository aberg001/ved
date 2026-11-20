package main

import (
	"os"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

func newTestUI(t *testing.T, filename string, lines []string) (*UI, tcell.SimulationScreen) {
	t.Helper()
	s := tcell.NewSimulationScreen("UTF-8")
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Fini() })
	s.SetSize(80, 24)
	return &UI{
		screen:    s,
		list:      NewList(filename, lines),
		syn:       LoadSyntaxDB(""),
		editLines: []string{""},
	}, s
}

func (u *UI) press(k tcell.Key) {
	u.handleKey(tcell.NewEventKey(k, 0, tcell.ModNone))
}

func (u *UI) typeText(s string) {
	for _, r := range s {
		if r == '\n' {
			u.press(tcell.KeyEnter)
			continue
		}
		u.handleKey(tcell.NewEventKey(tcell.KeyRune, r, tcell.ModNone))
	}
}

func nodeTexts(l *StateList) []string {
	out := make([]string, len(l.Nodes))
	for i, n := range l.Nodes {
		out[i] = n.Text
	}
	return out
}

func TestAppendKeepsDotAndPreviewsLive(t *testing.T) {
	u, s := newTestUI(t, "t.txt", []string{"one", "two"})
	u.typeText("a\nNEW1")
	u.draw()
	buf := strings.Join(bufferRows(t, s, 24), "\n")
	if !strings.Contains(buf, "+ NEW1") {
		t.Fatalf("live preview:\n%s", buf)
	}
	if len(u.list.Nodes) != 0 {
		t.Fatalf("body committed before dot: %q", nodeTexts(u.list))
	}

	u.typeText("\n.\n")
	if u.appendMode {
		t.Fatal("append mode still set")
	}
	if len(u.list.Nodes) != 1 || u.list.Nodes[0].Text != "a\nNEW1\n." {
		t.Fatalf("stored %q", nodeTexts(u.list))
	}
	if got := strings.Join(u.list.tipState().Lines, "|"); got != "one|two|NEW1" {
		t.Fatalf("buffer %s", got)
	}
	u.draw()
	rows := screenRows(s, 80, 24)
	if !containsRow(rows, "  > .") {
		t.Fatalf("dot not in the command pane:\n%s", strings.Join(rows, "\n"))
	}
	// The committed line is in the buffer once. The command pane shows it
	// behind the body gutter, which does not start with the text.
	n := 0
	for _, row := range bufferRows(t, s, 24) {
		if strings.Contains(row, "NEW1") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("NEW1 on %d buffer rows:\n%s", n, strings.Join(rows, "\n"))
	}
}

func TestUpDuringAppendKeepsTheLine(t *testing.T) {
	u, s := newTestUI(t, "t.txt", []string{"one"})
	u.typeText("a\nhello")
	u.press(tcell.KeyUp)
	u.press(tcell.KeyDown)
	if !strings.Contains(u.currentEdit(), "hello") {
		t.Fatalf("edit lost hello: %q", u.currentEdit())
	}
	u.draw()
	if !strings.Contains(strings.Join(screenRows(s, 80, 24), "\n"), "hello") {
		t.Fatal("hello not on screen")
	}
}

func TestInsertAboveAppendKeepsBothCommands(t *testing.T) {
	u, _ := newTestUI(t, "t.txt", nil)
	u.typeText("a\n111\n222\n333\n.\n3m1\n")
	if got := strings.Join(u.list.tipState().Lines, "|"); got != "111|333|222" {
		t.Fatalf("after 3m1: %s nodes %q", got, nodeTexts(u.list))
	}
	if u.list.Nodes[0].Text != "a\n111\n222\n333\n." {
		t.Fatalf("append %q", u.list.Nodes[0].Text)
	}

	// "." is a real line, so the a line is six Ups from the prompt:
	// 3m1, ".", 333, 222, 111, a.
	for i := 0; i < 5; i++ {
		u.press(tcell.KeyUp)
	}
	if u.editLines[u.editRow] == "a" {
		t.Fatalf("five ups already on %q; the dot line was skipped", u.editLines)
	}
	u.press(tcell.KeyUp)
	if u.editLines[u.editRow] != "a" || u.editCol != 1 {
		t.Fatalf("on %q col %d lines %q", u.editLines[u.editRow], u.editCol, u.editLines)
	}
	u.press(tcell.KeyLeft)
	u.typeText("i\nzzz\nxxx\nyyy\n.\n")

	if got := strings.Join(u.paneView().shown.Lines, "|"); got != "zzz|xxx|yyy" {
		t.Fatalf("shown %s edit %q nodes %q", got, u.editLines, nodeTexts(u.list))
	}
	if strings.Contains(strings.Join(u.editLines, "\n"), "azzz") {
		t.Fatalf("a was glued into the insert: %q", u.editLines)
	}
	if u.list.Nodes[1].Text != "a\n111\n222\n333\n." {
		t.Fatalf("a command changed: %q", nodeTexts(u.list))
	}

	// Leave the insert so its text, including ".", is stored.
	u.press(tcell.KeyDown)
	if u.list.Nodes[0].Text != "i\nzzz\nxxx\nyyy\n." {
		t.Fatalf("insert stored %q", u.list.Nodes[0].Text)
	}
	if u.list.Nodes[1].Text != "a\n111\n222\n333\n." || u.list.Nodes[2].Text != "3m1" {
		t.Fatalf("history %q", nodeTexts(u.list))
	}
	u.press(tcell.KeyDown)
	u.press(tcell.KeyDown)
	if u.list.Cursor != len(u.list.Nodes) {
		t.Fatalf("cursor %d/%d", u.list.Cursor, len(u.list.Nodes))
	}
	if got := strings.Join(u.list.tipState().Lines, "|"); got != "zzz|yyy|xxx|111|222|333" {
		t.Fatalf("full replay %s", got)
	}
}

func TestOldAppendWithoutDotStillSplitsOffInsert(t *testing.T) {
	u, _ := newTestUI(t, "t.txt", nil)
	u.list.commitTail("a\n111\n222\n333", false)
	u.list.commitTail("3m1", false)
	u.resetEdit()
	// No stored ".", so five Ups land on the a line.
	for i := 0; i < 5; i++ {
		u.press(tcell.KeyUp)
	}
	if u.editLines[u.editRow] != "a" {
		t.Fatalf("on %q lines %q", u.editLines[u.editRow], u.editLines)
	}
	u.press(tcell.KeyLeft)
	u.typeText("i\nzzz\nxxx\nyyy\n.\n")
	if got := strings.Join(u.paneView().shown.Lines, "|"); got != "zzz|xxx|yyy" {
		t.Fatalf("shown %s", got)
	}
	if u.list.Nodes[1].Text != "a\n111\n222\n333" {
		t.Fatalf("history %q", nodeTexts(u.list))
	}
}

func TestEnterInMiddleOfWordDoesNotStartACommand(t *testing.T) {
	u, _ := newTestUI(t, "t.txt", []string{"one"})
	u.typeText("hello")
	u.press(tcell.KeyLeft)
	u.press(tcell.KeyLeft)
	u.press(tcell.KeyLeft)
	u.press(tcell.KeyEnter)
	if strings.Join(u.editLines, "|") != "he|llo" {
		t.Fatalf("edit %q", u.editLines)
	}
	if len(u.list.Nodes) != 0 {
		t.Fatalf("committed %q", nodeTexts(u.list))
	}
}

func TestBlankAppendLineIsKept(t *testing.T) {
	u, _ := newTestUI(t, "t.txt", []string{"alpha", "beta"})
	u.typeText("1a\n\n.\n")
	if u.list.Nodes[0].Text != "1a\n\n." {
		t.Fatalf("stored %q", nodeTexts(u.list))
	}
	if got := strings.Join(u.list.tipState().Lines, "|"); got != "alpha||beta" {
		t.Fatalf("buffer %q", u.list.tipState().Lines)
	}
}

func TestEnterOnHistoryDoesNotSpliceOrRun(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/out.txt"
	u, _ := newTestUI(t, path, []string{"alpha", "beta"})
	u.typeText("1d\n")
	if len(u.list.Nodes) != 1 {
		t.Fatalf("nodes %q", nodeTexts(u.list))
	}
	u.press(tcell.KeyUp)
	u.press(tcell.KeyEnter)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("history enter wrote the file: %v", err)
	}
	if len(u.list.Nodes) != 1 || u.list.Nodes[0].Text != "1d" {
		t.Fatalf("spliced or rewrote history: %q", nodeTexts(u.list))
	}
	// Back to the fresh line and w still writes.
	for u.list.Cursor < len(u.list.Nodes) {
		u.press(tcell.KeyDown)
	}
	u.typeText("w\n")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "beta\n" {
		t.Fatalf("file %q", data)
	}
}

func TestScriptFeedKeepsDot(t *testing.T) {
	u, _ := newTestUI(t, "t.txt", nil)
	for _, line := range []string{"a", "111", "222", "."} {
		u.editLines = []string{line}
		u.editRow, u.editCol = 0, len(line)
		u.commit()
	}
	if u.appendMode {
		t.Fatal("still collecting")
	}
	if len(u.list.Nodes) != 1 || u.list.Nodes[0].Text != "a\n111\n222\n." {
		t.Fatalf("stored %q", nodeTexts(u.list))
	}
	if got := strings.Join(u.list.tipState().Lines, "|"); got != "111|222" {
		t.Fatalf("buffer %s", got)
	}
}

func containsRow(rows []string, want string) bool {
	for _, row := range rows {
		if row == want {
			return true
		}
	}
	return false
}
