package main

import (
	"fmt"
	"strings"
	"testing"
)

func vrow(text string, kind, pair int) viewRow {
	return viewRow{rline: rline{text: text, kind: kind, pair: pair, lineNum: 1}, piece: text}
}

func vtext(rows []viewRow) string {
	parts := make([]string, len(rows))
	for i, r := range rows {
		mark := " "
		switch r.kind {
		case 1:
			mark = "-"
		case 2:
			mark = "+"
		case 3:
			mark = "<"
		case 4:
			mark = ">"
		case 5:
			mark = "*"
		}
		parts[i] = mark + r.piece
	}
	return strings.Join(parts, "\n")
}

func lines(n int, from, to int, kind int) []viewRow {
	var rows []viewRow
	for i := 1; i <= n; i++ {
		k := 0
		if i >= from && i <= to {
			k = kind
		}
		rows = append(rows, vrow(fmt.Sprintf("L%03d", i), k, 0))
	}
	return rows
}

func TestTextColumnAndGutters(t *testing.T) {
	if textColumn(false, 500) != 4 {
		t.Fatalf("plain %d", textColumn(false, 500))
	}
	if textColumn(true, 9) != 4 || textColumn(true, 99) != 4 {
		t.Fatal("small files stay at the command gutter")
	}
	if textColumn(true, 100) != 5 || textColumn(true, 1000) != 6 {
		t.Fatalf("wide %d %d", textColumn(true, 100), textColumn(true, 1000))
	}
	if bufferGutter(4, false, 1, 0, false) != "    " || bufferGutter(4, false, 1, 1, false) != "  - " {
		t.Fatalf("plain gutters %q %q", bufferGutter(4, false, 1, 0, false), bufferGutter(4, false, 1, 1, false))
	}
	if bufferGutter(5, true, 20, 2, false) != " 20+ " || bufferGutter(5, true, 20, 0, true) != "     " {
		t.Fatalf("numbered %q %q", bufferGutter(5, true, 20, 2, false), bufferGutter(5, true, 20, 0, true))
	}
	if cmdGutter(4, '>') != "  > " || cmdGutter(4, '"') != "  \" " || cmdGutter(4, 0) != "  > " {
		t.Fatalf("cmd %q %q %q", cmdGutter(4, '>'), cmdGutter(4, '"'), cmdGutter(4, 0))
	}
	if cmdGutter(6, '>') != "    > " || cmdGutter(6, '"') != "    \" " {
		t.Fatalf("wide cmd %q %q", cmdGutter(6, '>'), cmdGutter(6, '"'))
	}
	// the text after every gutter starts at the same rune index
	samples := []string{
		bufferGutter(6, true, 1000, 0, false),
		bufferGutter(6, true, 1000, 1, false),
		bufferGutter(6, true, 1000, 2, true),
		cmdGutter(6, '>'),
		cmdGutter(6, '"'),
	}
	for _, g := range samples {
		if len([]rune(g)) != 6 {
			t.Fatalf("gutter %q width %d", g, len([]rune(g)))
		}
	}
}

func TestCmdPrefixAndSkipNote(t *testing.T) {
	check := func(line string, body bool, mark rune, note string) {
		t.Helper()
		if got := cmdPrefix(line, body); got != mark {
			t.Fatalf("%q body=%v mark %q want %q", line, body, string(got), string(mark))
		}
		if body {
			return
		}
		if got := skipNote(cmdLetter(line)); got != note {
			t.Fatalf("%q note %q want %q", line, got, note)
		}
	}
	for _, line := range []string{"d", "1d", "s/a/b/", "q", "r", "g/re/w", "2a", ""} {
		check(line, false, '>', "")
	}
	check("2a", true, '"', "")
	for _, line := range []string{"w", "1,3w", "1,3w wait", "wq", "wq file", "/foo/w", "%w", ".,$w", "2 w", "W"} {
		check(line, false, '!', "not written")
	}
	check(":set nu", false, '!', "not re-run")
	check("!ls", false, '!', "not re-run")
	check("e", false, '!', "not re-read")
	check("E file", false, '!', "not re-read")

	if start, shown, ok := fitNote(40, 6, "not written"); !ok || start != 29 || shown != "not written" {
		t.Fatalf("fit %d %q %v", start, shown, ok)
	}
	if _, _, ok := fitNote(20, 16, "not written"); ok {
		t.Fatal("note fit in three columns")
	}
	start, shown, ok := fitNote(12, 2, "not written")
	if !ok || start != 3 || shown != "not writ…" {
		t.Fatalf("clip %d %q %v", start, shown, ok)
	}
}

func TestBufferViewSplitsLongDelete(t *testing.T) {
	// pane 9: 2 context + 2 deleted, note, 2 deleted + 2 context
	rows := lines(30, 5, 20, 1)
	got := bufferView(rows, 9, 0, 1)
	want := strings.Join([]string{
		" L003",
		" L004",
		"-L005",
		"-L006",
		"*. . . 12 lines deleted . . .",
		"-L019",
		"-L020",
		" L021",
		" L022",
	}, "\n")
	if vtext(got) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", vtext(got), want)
	}
}

func TestBufferViewDeleteAtStartDonatesContext(t *testing.T) {
	rows := lines(30, 1, 20, 1)
	got := bufferView(rows, 9, 0, 1)
	want := strings.Join([]string{
		"-L001",
		"-L002",
		"-L003",
		"-L004",
		"*. . . 14 lines deleted . . .",
		"-L019",
		"-L020",
		" L021",
		" L022",
	}, "\n")
	if vtext(got) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", vtext(got), want)
	}
}

func TestBufferViewShortChangeFillsWithContext(t *testing.T) {
	rows := lines(30, 10, 11, 1)
	got := bufferView(rows, 9, 29, 30)
	want := strings.Join([]string{
		" L007",
		" L008",
		" L009",
		"-L010",
		"-L011",
		" L012",
		" L013",
		" L014",
		" L015",
	}, "\n")
	if vtext(got) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", vtext(got), want)
	}
}

func TestBufferViewCentersDotWhenUnchanged(t *testing.T) {
	rows := lines(40, 0, -1, 0)
	got := bufferView(rows, 9, 20, 21)
	if len(got) != 9 || got[0].piece != "L017" || got[4].piece != "L021" {
		t.Fatalf("got:\n%s", vtext(got))
	}
}

func TestBufferViewNotesMovedLines(t *testing.T) {
	rows := lines(21, 0, -1, 0)
	for i := 3; i <= 7; i++ {
		rows[i].kind = 3
	}
	for i := 13; i <= 17; i++ {
		rows[i].kind = 4
	}
	got := bufferView(rows, 9, 0, 1)
	want := strings.Join([]string{
		" L002",
		" L003",
		"<L004",
		"<L005",
		"*. . . 3 lines moved . . .",
		">L017",
		">L018",
		" L019",
		" L020",
	}, "\n")
	if vtext(got) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", vtext(got), want)
	}
}

func TestBufferViewKeepsReplacementPair(t *testing.T) {
	rows := lines(25, 0, -1, 0)
	rows[1] = vrow("old", 1, 7)
	rows[2] = vrow("new", 2, 7)
	for i := 3; i <= 14; i++ {
		rows[i].kind = 1
	}
	got := bufferView(rows, 5, 0, 1)
	text := vtext(got)
	if !strings.Contains(text, "-old") || !strings.Contains(text, "+new") {
		t.Fatalf("pair split:\n%s", text)
	}
	// the two halves sit on adjacent rows
	parts := strings.Split(text, "\n")
	together := false
	for i := 0; i < len(parts)-1; i++ {
		if parts[i] == "-old" && parts[i+1] == "+new" {
			together = true
		}
	}
	if !together {
		t.Fatalf("pair not adjacent:\n%s", text)
	}
}
