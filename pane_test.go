package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

func bufferRows(t *testing.T, s tcell.SimulationScreen, height int) []string {
	t.Helper()
	cells, w, _ := s.GetContents()
	if w == 0 {
		t.Fatal("screen width 0")
	}
	n := height - 1 - cmdPaneHeight(height)
	rows := make([]string, n)
	for r := 0; r < n; r++ {
		rows[r] = screenRow(cells, w, r)
	}
	return rows
}

func statusText(t *testing.T, s tcell.SimulationScreen, height int) string {
	t.Helper()
	cells, w, _ := s.GetContents()
	if w == 0 {
		t.Fatal("screen width 0")
	}
	return screenRow(cells, w, height-1-cmdPaneHeight(height))
}

func drawUI(t *testing.T, lines []string, cmd string, cursor int, edit string) (tcell.SimulationScreen, *UI) {
	t.Helper()
	s := tcell.NewSimulationScreen("UTF-8")
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Fini() })
	const width, height = 40, 16
	s.SetSize(width, height)
	l := NewList("t.txt", lines)
	if l.commitTail(cmd, false) {
		t.Fatal("quit")
	}
	l.Cursor = cursor
	ui := &UI{
		screen:    s,
		list:      l,
		syn:       LoadSyntaxDB(""),
		editLines: []string{edit},
	}
	ui.draw()
	return s, ui
}

func TestEmptyPromptDrawsCleanBuffer(t *testing.T) {
	const height = 16
	s, _ := drawUI(t, []string{"one", "two", "three"}, "1d", 1, "")
	rows := bufferRows(t, s, height)
	joined := strings.Join(rows, "\n")
	if strings.Contains(joined, "one") {
		t.Fatalf("deleted line still shown:\n%s", joined)
	}
	if !strings.Contains(joined, "two") || !strings.Contains(joined, "three") {
		t.Fatalf("buffer:\n%s", joined)
	}
	for i, row := range rows {
		if strings.Contains(row, "+") || strings.Contains(row, "-") || strings.Contains(row, "↕") {
			t.Fatalf("row %d still marked %q", i, row)
		}
	}

	// a lone "." is the same empty line
	s, _ = drawUI(t, []string{"one", "two", "three"}, "1d", 1, ".")
	rows = bufferRows(t, s, height)
	joined = strings.Join(rows, "\n")
	if strings.Contains(joined, "+") || strings.Contains(joined, "-") || strings.Contains(joined, "one") {
		t.Fatalf("lone dot still diffs:\n%s", joined)
	}
}

func TestCursorOnCommandDrawsItsDiff(t *testing.T) {
	const height = 16
	s, _ := drawUI(t, []string{"one", "two", "three"}, "1d", 0, "1d")
	rows := bufferRows(t, s, height)
	joined := strings.Join(rows, "\n")
	if !strings.Contains(joined, "- one") {
		t.Fatalf("cursor on 1d:\n%s", joined)
	}
	if !strings.Contains(joined, "two") || !strings.Contains(joined, "three") {
		t.Fatalf("context:\n%s", joined)
	}
}

func TestTypingPreviewsAgainstTip(t *testing.T) {
	const height = 16
	s, _ := drawUI(t, []string{"one", "two", "three"}, "1d", 1, "1d")
	rows := bufferRows(t, s, height)
	joined := strings.Join(rows, "\n")
	if !strings.Contains(joined, "- two") {
		t.Fatalf("typing 1d on the fresh line:\n%s", joined)
	}
	if strings.Contains(joined, "one") {
		t.Fatalf("preview resurrected a deleted line:\n%s", joined)
	}
}

func rowBg(t *testing.T, s tcell.SimulationScreen, text string) tcell.Color {
	t.Helper()
	cells, w, h := s.GetContents()
	if w == 0 {
		t.Fatal("screen width 0")
	}
	for r := 0; r < h; r++ {
		row := screenRow(cells, w, r)
		if !strings.Contains(row, text) {
			continue
		}
		_, bg, _ := cells[r*w+4].Style.Decompose()
		return bg
	}
	t.Fatalf("no row containing %q", text)
	return 0
}

func TestFilterRangeHighlightsWhileTyping(t *testing.T) {
	s := tcell.NewSimulationScreen("UTF-8")
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Fini() })
	s.SetSize(40, 16)
	ui := &UI{
		screen:    s,
		list:      NewList("t.txt", []string{"one", "two", "three", "four"}),
		syn:       LoadSyntaxDB(""),
		editLines: []string{"2,3:upper"},
	}
	ui.draw()
	if bg := rowBg(t, s, "two"); bg != tcell.ColorNavy {
		t.Fatalf("line two background %v", bg)
	}
	if bg := rowBg(t, s, "three"); bg != tcell.ColorNavy {
		t.Fatalf("line three background %v", bg)
	}
	if bg := rowBg(t, s, "one"); bg == tcell.ColorNavy {
		t.Fatal("line one was highlighted")
	}
	// dot is the last line, outside the range, and keeps its own background
	if bg := rowBg(t, s, "four"); bg != tcell.ColorDarkSlateGray {
		t.Fatalf("dot background %v", bg)
	}

	ui.editLines = []string{":upper"}
	ui.draw()
	if bg := rowBg(t, s, "two"); bg == tcell.ColorNavy {
		t.Fatal("unaddressed :upper highlighted a line")
	}
}

func TestLongDeleteShowsBothEnds(t *testing.T) {
	const height = 24
	lines := make([]string, 200)
	for i := range lines {
		lines[i] = fmt.Sprintf("L%03d", i+1)
	}
	s := tcell.NewSimulationScreen("UTF-8")
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Fini() })
	s.SetSize(40, height)
	ui := &UI{
		screen:    s,
		list:      NewList("t.txt", lines),
		syn:       LoadSyntaxDB(""),
		editLines: []string{"20,120d"},
	}
	ui.draw()
	rows := bufferRows(t, s, height)
	want := []string{
		"    L016", "    L017", "    L018", "    L019",
		"  - L020", "  - L021", "  - L022", "  - L023", "  - L024",
		"    . . . 91 lines deleted . . .",
		"  - L116", "  - L117", "  - L118", "  - L119", "  - L120",
		"    L121", "    L122", "    L123", "    L124",
	}
	got := rows[:len(want)]
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s\nwant:\n%s", strings.Join(rows, "\n"), strings.Join(want, "\n"))
	}
}

func TestSearchCentersDot(t *testing.T) {
	const height = 24
	lines := make([]string, 200)
	for i := range lines {
		lines[i] = fmt.Sprintf("L%03d", i+1)
	}
	s := tcell.NewSimulationScreen("UTF-8")
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Fini() })
	s.SetSize(40, height)
	ui := &UI{
		screen:    s,
		list:      NewList("t.txt", lines),
		syn:       LoadSyntaxDB(""),
		editLines: []string{"/L100/"},
	}
	ui.draw()
	rows := bufferRows(t, s, height)
	if rows[0] != "    L091" {
		t.Fatalf("first row %q, buffer:\n%s", rows[0], strings.Join(rows, "\n"))
	}
	joined := strings.Join(rows, "\n")
	if !strings.Contains(joined, "L100") || strings.Contains(joined, "L001") || strings.Contains(joined, "L200") {
		t.Fatalf("buffer:\n%s", joined)
	}
}

func screenRows(s tcell.SimulationScreen, width, height int) []string {
	cells, w, _ := s.GetContents()
	if w == 0 {
		w = width
	}
	rows := make([]string, height)
	for r := 0; r < height; r++ {
		rows[r] = screenRow(cells, w, r)
	}
	return rows
}

func colOf(rows []string, text string) int {
	for _, row := range rows {
		if i := strings.Index(row, text); i >= 0 {
			return i
		}
	}
	return -1
}

func TestBufferAndCommandShareTextColumn(t *testing.T) {
	const height, width = 24, 60
	draw := func(lines []string, numbers bool, edit string) []string {
		s := tcell.NewSimulationScreen("UTF-8")
		if err := s.Init(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Fini() })
		s.SetSize(width, height)
		l := NewList("t.txt", lines)
		l.Root.ShowNumbers = numbers
		ui := &UI{
			screen:    s,
			list:      l,
			syn:       LoadSyntaxDB(""),
			editLines: []string{edit},
		}
		ui.draw()
		return screenRows(s, width, height)
	}
	for _, numbers := range []bool{false, true} {
		rows := draw([]string{"alpha", "beta"}, numbers, "1d")
		alpha, beta, cmd := colOf(rows, "alpha"), colOf(rows, "beta"), colOf(rows, "1d")
		if alpha < 0 || alpha != beta || alpha != cmd {
			t.Fatalf("numbers=%v alpha %d beta %d cmd %d\n%s", numbers, alpha, beta, cmd, strings.Join(rows, "\n"))
		}
		for _, row := range rows {
			if strings.Contains(row, "alpha") && strings.Index(row, "-") >= alpha {
				t.Fatalf("diff mark is not in the gutter: %q", row)
			}
		}
	}
	// a 3-digit file widens the gutter; the command pane widens with it
	wide := make([]string, 120)
	for i := range wide {
		wide[i] = fmt.Sprintf("L%03d", i+1)
	}
	rows := draw(wide, true, "1d")
	if a, b, c := colOf(rows, "L001"), colOf(rows, "L002"), colOf(rows, "1d"); a < 0 || a != b || a != c {
		t.Fatalf("wide alpha %d beta %d cmd %d\n%s", a, b, c, strings.Join(rows, "\n"))
	}
}

func TestIndentAlignsAcrossPanes(t *testing.T) {
	const height, width = 24, 48
	for _, numbers := range []bool{false, true} {
		s := tcell.NewSimulationScreen("UTF-8")
		if err := s.Init(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Fini() })
		s.SetSize(width, height)
		l := NewList("t.txt", []string{"alpha"})
		l.Root.ShowNumbers = numbers
		if l.commitTail("a\n  indented", false) {
			t.Fatal("quit")
		}
		ui := &UI{
			screen:    s,
			list:      l,
			syn:       LoadSyntaxDB(""),
			editLines: []string{""},
		}
		ui.draw()
		rows := screenRows(s, width, height)
		var cols []int
		for _, row := range rows {
			if i := strings.Index(row, "indented"); i >= 0 {
				cols = append(cols, i)
			}
		}
		alpha := colOf(rows, "alpha")
		if len(cols) < 2 || cols[0] != cols[1] || cols[0] != alpha+2 {
			t.Fatalf("numbers=%v alpha %d indented %v\n%s", numbers, alpha, cols, strings.Join(rows, "\n"))
		}
	}
}

func TestEmptyPromptKeepsStatusMessage(t *testing.T) {
	const height = 16
	s, _ := drawUI(t, []string{"one", "two", "three", "four", "five"}, "1,3m4", 1, "")
	rows := bufferRows(t, s, height)
	joined := strings.Join(rows, "\n")
	for _, want := range []string{"four", "one", "two", "three", "five"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "↕") || strings.Contains(joined, "+") || strings.Contains(joined, "-") {
		t.Fatalf("empty prompt still marks the move:\n%s", joined)
	}
	st := statusText(t, s, height)
	if !strings.Contains(st, "moved 1-3 after 4") {
		t.Fatalf("status %q", st)
	}
}
