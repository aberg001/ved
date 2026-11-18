package main

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

func TestWrapLineBreaksAtSpace(t *testing.T) {
	parts := wrapLine("hello world", 8)
	if len(parts) != 2 || parts[0].Text != "hello " || parts[0].Start != 0 || parts[1].Text != "world" || parts[1].Start != 6 {
		t.Fatalf("%#v", parts)
	}
}

func TestWrapLineHardBreaksLongWord(t *testing.T) {
	parts := wrapLine("abcdefghij", 4)
	got := []string{parts[0].Text, parts[1].Text, parts[2].Text}
	want := []string{"abcd", "efgh", "ij"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("%q", got)
	}
	// é is one rune, so the break is not on a byte boundary
	parts = wrapLine("héllo!!", 4)
	if parts[0].Text != "héll" || parts[1].Text != "o!!" {
		t.Fatalf("%#v", parts)
	}
}

func TestWrapCursor(t *testing.T) {
	// "hello " | "world" at width 6
	if p, c := wrapCursor("hello world", 6, 5); p != 0 || c != 5 {
		t.Fatalf("on the space: piece %d col %d", p, c)
	}
	if p, c := wrapCursor("hello world", 6, 6); p != 1 || c != 0 {
		t.Fatalf("at the break: piece %d col %d", p, c)
	}
	if p, c := wrapCursor("hello world", 6, 11); p != 1 || c != 5 {
		t.Fatalf("at end: piece %d col %d", p, c)
	}
	// a full last row puts the caret on a following blank row
	if p, c := wrapCursor("abcd", 4, 4); p != 1 || c != 0 {
		t.Fatalf("past full row: piece %d col %d", p, c)
	}
}

func TestViewTopKeepsWrappedSpan(t *testing.T) {
	if got := viewTopFor(5, 20, 0, 2); got != 0 {
		t.Fatalf("short file: %d", got)
	}
	if got := viewTopFor(100, 10, 50, 51); got != 45 {
		t.Fatalf("center: %d", got)
	}
	if got := viewTopFor(100, 10, 50, 53); got != 45 {
		t.Fatalf("span fits: %d", got)
	}
	// span would hang off the centered window; pull it up
	if got := viewTopFor(100, 10, 50, 58); got != 48 {
		t.Fatalf("span pulled on screen: %d", got)
	}
	if got := viewTopFor(100, 10, 50, 80); got != 50 {
		t.Fatalf("span taller than pane: %d", got)
	}
}

func TestSetWordWrap(t *testing.T) {
	was := wordWrap
	t.Cleanup(func() { wordWrap = was })
	if _, _, err := Apply(EditState{}, ":set nowrap"); err != nil || wordWrap {
		t.Fatalf("nowrap: err=%v on=%v", err, wordWrap)
	}
	if _, _, err := Apply(EditState{}, ":set wordwrap"); err != nil || !wordWrap {
		t.Fatalf("wordwrap: err=%v on=%v", err, wordWrap)
	}
}

func screenRow(cells []tcell.SimCell, w, row int) string {
	var b strings.Builder
	for x := 0; x < w; x++ {
		c := cells[row*w+x]
		if len(c.Runes) == 0 {
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(c.Runes[0])
	}
	return strings.TrimRight(b.String(), " ")
}

func TestDrawWrapsBufferAndCommand(t *testing.T) {
	was := wordWrap
	t.Cleanup(func() { wordWrap = was })
	wordWrap = true

	s := tcell.NewSimulationScreen("UTF-8")
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Fini() })
	const width, height = 20, 16
	s.SetSize(width, height)

	line := "one two three four five"
	ui := &UI{
		screen:    s,
		list:      NewList("t.txt", []string{line}),
		syn:       LoadSyntaxDB(""),
		editLines: []string{line},
		editCol:   len([]rune(line)),
	}
	ui.draw()
	cells, w, _ := s.GetContents()
	if w == 0 {
		w = width
	}
	// gutter is 4 columns, shared with the command pane, so the text
	// wraps in the remaining 16. "one two three " fits; "four five" is next.
	if got := screenRow(cells, w, 0); got != "    one two three" {
		t.Fatalf("row 0 %q", got)
	}
	if got := screenRow(cells, w, 1); got != "    four five" {
		t.Fatalf("row 1 %q", got)
	}
	// command pane is the bottom 3 rows; the caret is on the wrapped tail
	if ui.cursorCol < 0 || ui.cursorCol >= width {
		t.Fatalf("cursor col %d off screen", ui.cursorCol)
	}
	cmdTop := height - cmdPaneHeight(height)
	if ui.cursorRow <= cmdTop {
		t.Fatalf("cursor row %d not in the command pane (top %d)", ui.cursorRow, cmdTop)
	}
	cmd := screenRow(cells, w, ui.cursorRow)
	if !strings.Contains(cmd, "five") {
		t.Fatalf("command caret row %q", cmd)
	}

	// ~/.vedrc turns numbers on, which narrows the text column.
	ui.list.Root.ShowNumbers = true
	ui.draw()
	cells, w, _ = s.GetContents()
	if w == 0 {
		w = width
	}
	if got := screenRow(cells, w, 0); got != " 1  one two three" {
		t.Fatalf("numbered row 0 %q", got)
	}
	if got := screenRow(cells, w, 1); got != "    four five" {
		t.Fatalf("numbered row 1 %q", got)
	}

	wordWrap = false
	ui.list.Root.ShowNumbers = false
	ui.draw()
	cells, w, _ = s.GetContents()
	if w == 0 {
		w = width
	}
	if got := screenRow(cells, w, 0); !strings.HasPrefix(got, "    one two three") || strings.Contains(got, "five") {
		t.Fatalf("nowrap row 0 %q", got)
	}
	if got := screenRow(cells, w, 1); got != "" {
		t.Fatalf("nowrap row 1 %q", got)
	}
}
