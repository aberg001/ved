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

func TestSplitShowsThePieces(t *testing.T) {
	u, s := newTestUI(t, "t.txt", []string{"a b c d"})
	u.typeText("S/ /g\n")
	u.press(tcell.KeyUp)
	if got := strings.Join(u.list.Nodes[0].State.Lines, "|"); got != "a| |b| |c| |d" {
		t.Fatalf("buffer %s", got)
	}
	u.draw()
	rows := screenRows(s, 80, 24)
	if !containsRow(rows, "  > S/ /g") {
		t.Fatalf("prefix:\n%s", strings.Join(rows, "\n"))
	}
	buf := strings.Join(bufferRows(t, s, 24), "\n")
	for _, want := range []string{"- a b c d", "+ a", "+ b", "+ c", "+ d"} {
		if !strings.Contains(buf, want) {
			t.Fatalf("missing %q:\n%s", want, buf)
		}
	}
}

func TestQuitWarnsUntilAnotherCommand(t *testing.T) {
	u, s := newTestUI(t, "t.txt", []string{"alpha", "beta"})
	u.typeText("1d\nq\n")
	if u.quit {
		t.Fatal("first q quit")
	}
	u.draw()
	if st := statusText(t, s, 24); !strings.Contains(st, "q again") {
		t.Fatalf("status %q", st)
	}
	u.typeText("p\nq\n")
	if u.quit {
		t.Fatal("q after another command quit")
	}
	u.draw()
	if st := statusText(t, s, 24); !strings.Contains(st, "q again") {
		t.Fatalf("status after reset %q", st)
	}
	u.typeText("q\n")
	if !u.quit {
		t.Fatal("repeated q stayed")
	}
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
	if !containsRow(rows, "  > a") || !containsRow(rows, `  " NEW1`) || !containsRow(rows, `  " .`) {
		t.Fatalf("command prefixes:\n%s", strings.Join(rows, "\n"))
	}
	var cols []int
	for _, row := range rows {
		if i := strings.Index(row, "NEW1"); i >= 0 {
			cols = append(cols, i)
		}
	}
	if len(cols) < 2 || cols[0] != cols[1] {
		t.Fatalf("NEW1 columns %v\n%s", cols, strings.Join(rows, "\n"))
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

func commandPane(rows []string, height int) []string {
	top := height - cmdPaneHeight(height)
	if top > len(rows) {
		return nil
	}
	return rows[top:]
}

func statusBg(s tcell.SimulationScreen, height int) tcell.Color {
	cells, w, _ := s.GetContents()
	row := height - 1 - cmdPaneHeight(height)
	_, bg, _ := cells[row*w].Style.Decompose()
	return bg
}

func TestPerformedWriteStaysQuiet(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/out.txt"
	u, s := newTestUI(t, path, []string{"alpha"})
	u.typeText("w\n")
	u.press(tcell.KeyUp)
	if !u.list.Nodes[0].Ran {
		t.Fatal("write did not run")
	}
	// A pruned write keeps Ran. Regenerating it must stay quiet.
	u.list.Nodes[0].State = nil
	u.draw()
	if !u.list.Nodes[0].Ran {
		t.Fatal("regenerating a write cleared Ran")
	}
	pane := commandPane(screenRows(s, 80, 24), 24)
	found := false
	for _, row := range pane {
		if strings.Contains(row, "! w") {
			found = true
		}
		if strings.Contains(row, "not written") {
			t.Fatalf("performed write warned: %q\n%s", row, strings.Join(pane, "\n"))
		}
	}
	if !found {
		t.Fatalf("missing ! w:\n%s", strings.Join(pane, "\n"))
	}
	if strings.Contains(statusText(t, s, 24), "not written") {
		t.Fatalf("status %q", statusText(t, s, 24))
	}
}

func TestFreshWriteDoesNotWarn(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/out.txt"
	u, s := newTestUI(t, path, []string{"alpha"})
	u.editLines = []string{"w"}
	u.editCol = 1
	u.draw()
	pane := commandPane(screenRows(s, 80, 24), 24)
	found := false
	for _, row := range pane {
		if strings.Contains(row, "! w") {
			found = true
		}
		if strings.Contains(row, "not written") {
			t.Fatalf("fresh write warned: %q\n%s", row, strings.Join(pane, "\n"))
		}
	}
	if !found {
		t.Fatalf("missing ! w:\n%s", strings.Join(pane, "\n"))
	}
	if st := statusText(t, s, 24); strings.Contains(st, "not written") {
		t.Fatalf("status %q", st)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("fresh line wrote the file: %v", err)
	}
}

func TestSkippedWriteWarnsOnTheLine(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/out.txt"
	u, s := newTestUI(t, path, []string{"alpha"})
	u.list.insertStale(0, "w")
	u.editLines = []string{"w"}
	u.editCol = 1
	u.draw()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("skipped write created the file: %v", err)
	}
	pane := commandPane(screenRows(s, 80, 24), 24)
	found := false
	for _, row := range pane {
		if strings.Contains(row, "! w") && strings.HasSuffix(row, "not written") {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing warning:\n%s", strings.Join(pane, "\n"))
	}
	if st := statusText(t, s, 24); !strings.Contains(st, "not written") {
		t.Fatalf("status %q", st)
	}
	if bg := statusBg(s, 24); bg != tcell.ColorDarkRed {
		t.Fatalf("status background %v", bg)
	}
	cells, w, _ := s.GetContents()
	statusRow := 24 - 1 - cmdPaneHeight(24)
	for r := statusRow + 1; r < 24; r++ {
		text := screenRow(cells, w, r)
		if !strings.HasSuffix(text, "not written") {
			continue
		}
		c := cells[r*w+w-1]
		fg, _, _ := c.Style.Decompose()
		if fg != theme.DelFg {
			t.Fatalf("note color %v", fg)
		}
		return
	}
	t.Fatal("warning row not found for color check")
}

func TestErrorSitsOnTheCommandLine(t *testing.T) {
	u, s := newTestUI(t, "t.txt", []string{"alpha"})
	if u.list.commitTail("bogus", false) {
		t.Fatal("quit")
	}
	errText := u.list.Nodes[0].Err
	if errText == "" {
		t.Fatal("no error stored")
	}
	u.draw()
	pane := commandPane(screenRows(s, 80, 24), 24)
	found := false
	for _, row := range pane {
		if strings.Contains(row, "> bogus") && strings.HasSuffix(row, errText) {
			found = true
		}
	}
	if !found {
		t.Fatalf("error %q not on the line:\n%s", errText, strings.Join(pane, "\n"))
	}
}

func TestFullRowDropsTheNote(t *testing.T) {
	was := wordWrap
	t.Cleanup(func() { wordWrap = was })
	wordWrap = true

	u, s := newTestUI(t, "t.txt", []string{"alpha"})
	const width, height = 24, 16
	s.SetSize(width, height)
	long := "w" + strings.Repeat("x", 40)
	u.list.insertStale(0, long)
	u.editLines = []string{long}
	u.draw()
	pane := commandPane(screenRows(s, width, height), height)
	joined := strings.Join(pane, "\n")
	if strings.Contains(joined, "not written") || strings.Contains(joined, "…") {
		t.Fatalf("note painted on a full row:\n%s", joined)
	}
	if !strings.Contains(joined, "! w") {
		t.Fatalf("missing ! w:\n%s", joined)
	}
	if st := statusText(t, s, height); !strings.Contains(st, "not written") {
		t.Fatalf("status %q\n%s", st, joined)
	}
}

func TestSkipNoteStaysOnTheFirstLine(t *testing.T) {
	u, s := newTestUI(t, "t.txt", []string{"alpha"})
	u.list.insertStale(0, "w\nextra")
	u.editLines = []string{"w", "extra"}
	u.draw()
	pane := commandPane(screenRows(s, 80, 24), 24)
	var first, second string
	for _, row := range pane {
		if strings.Contains(row, "! w") {
			first = row
		}
		if strings.Contains(row, "extra") {
			second = row
		}
	}
	if first == "" || !strings.HasSuffix(first, "not written") {
		t.Fatalf("first %q\n%s", first, strings.Join(pane, "\n"))
	}
	if second == "" || !strings.Contains(second, `" extra`) || strings.Contains(second, "not written") {
		t.Fatalf("second %q\n%s", second, strings.Join(pane, "\n"))
	}
}

func TestUncommittedWriteWarns(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/out.txt"
	u, s := newTestUI(t, path, []string{"alpha", "beta"})
	u.typeText("1d\n")
	u.press(tcell.KeyUp)
	u.press(tcell.KeyCtrlU)
	u.typeText("w")
	u.draw()
	pane := commandPane(screenRows(s, 80, 24), 24)
	found := false
	for _, row := range pane {
		if strings.Contains(row, "! w") && strings.HasSuffix(row, "not written") {
			found = true
		}
	}
	if !found {
		t.Fatalf("edit did not warn:\n%s", strings.Join(pane, "\n"))
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("uncommitted write created the file: %v", err)
	}
	if u.list.Nodes[0].Text != "1d" {
		t.Fatalf("stored command changed: %q", u.list.Nodes[0].Text)
	}
}

func TestEditClearsLaterWrite(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/out.txt"
	u, s := newTestUI(t, path, []string{"alpha", "beta"})
	u.typeText("1d\nw\n")
	if !u.list.Nodes[1].Ran {
		t.Fatal("write did not run")
	}
	u.press(tcell.KeyUp)
	u.press(tcell.KeyUp)
	u.press(tcell.KeyCtrlU)
	u.typeText("2d")
	u.press(tcell.KeyDown)
	if u.list.Cursor != 1 || u.list.Nodes[0].Text != "2d" || u.list.Nodes[1].Ran {
		t.Fatalf("cursor %d ran %v texts %q", u.list.Cursor, len(u.list.Nodes) > 1 && u.list.Nodes[1].Ran, nodeTexts(u.list))
	}
	u.draw()
	pane := commandPane(screenRows(s, 80, 24), 24)
	var wrote, deleted string
	for _, row := range pane {
		if strings.Contains(row, "! w") {
			wrote = row
		}
		if strings.Contains(row, "2d") {
			deleted = row
		}
	}
	if wrote == "" || !strings.HasSuffix(wrote, "not written") {
		t.Fatalf("later write %q\n%s", wrote, strings.Join(pane, "\n"))
	}
	if deleted == "" || strings.Contains(deleted, "not written") || !strings.Contains(deleted, "> 2d") {
		t.Fatalf("delete row %q\n%s", deleted, strings.Join(pane, "\n"))
	}
}
