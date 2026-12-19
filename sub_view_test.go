package main

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

func TestInlineSubContiguousSpans(t *testing.T) {
	del := tcell.StyleDefault.Foreground(tcell.ColorRed)
	blue := tcell.StyleDefault.Foreground(tcell.ColorBlue)

	st := EditState{Lines: []string{"the quick brown fox"}, Dot: 1}
	rows, ok := substituteRows(st, "s/brown/red/", nil)
	if !ok {
		t.Fatal("s/brown/red/ should draw in place")
	}
	if rows[0].text != "the quick brownred fox" || !rows[0].chg || rows[0].kind != 0 {
		t.Fatalf("row %+v", rows[0])
	}
	if fgRun(rows[0], "brown") != "rrrrr" || fgRun(rows[0], "red") != "ggg" {
		t.Fatalf("spans %q %q", fgRun(rows[0], "brown"), fgRun(rows[0], "red"))
	}
	// the shared r is red inside brown and green inside red
	if got := dropped(rows[0].text, rows[0].styles, del); got != "the quick red fox" {
		t.Fatalf("dropping the old text: %q", got)
	}

	syn := &Syntax{Rules: []Rule{{Re: regexp.MustCompile("quick"), Style: blue}}}
	rows, ok = substituteRows(st, "s/brown/red/", syn)
	if !ok {
		t.Fatal("syntax")
	}
	if !strings.Contains(fgRun(rows[0], "quick"), "bbbbb") {
		t.Fatalf("unchanged word lost its color: %s", fgRun(rows[0], "quick"))
	}

	st.Lines = []string{"a xa a"}
	rows, ok = substituteRows(st, "s/a/b/", nil)
	if !ok || rows[0].text != "ab xa a" {
		t.Fatalf("first match: ok=%v %q", ok, rowText(rows))
	}
	rows, ok = substituteRows(st, "s/a/b/g", nil)
	if !ok || rows[0].text != "ab xab ab" || fgRun(rows[0], "ab xab ab") != "rg .rg rg" {
		t.Fatalf("global: ok=%v %q %q", ok, rowText(rows), fgRun(rows[0], "ab xab ab"))
	}

	st.Lines = []string{"abc"}
	rows, ok = substituteRows(st, "s/abc/axc/", nil)
	if !ok || rows[0].text != "abcaxc" || fgRun(rows[0], "abcaxc") != "rrrggg" {
		t.Fatalf("shared letters stay whole spans: %q %q", rowText(rows), fgRun(rows[0], "abcaxc"))
	}

	st.Lines = []string{"the quick brown fox"}
	rows, ok = substituteRows(st, "s/brown", nil)
	if !ok || rows[0].text != "the quick brown fox" || fgRun(rows[0], "brown") != "rrrrr" {
		t.Fatalf("unfinished replacement: ok=%v %q %q", ok, rowText(rows), fgRun(rows[0], "brown"))
	}
	if strings.Contains(fgRun(rows[0], "brown"), "g") {
		t.Fatal("empty replacement should not paint green")
	}

	st.Lines = []string{"café"}
	rows, ok = substituteRows(st, "s/é/e/", nil)
	if !ok || rows[0].text != "cafée" || len(rows[0].styles) != len([]rune(rows[0].text)) {
		t.Fatalf("unicode: ok=%v %q styles %d", ok, rowText(rows), len(rows[0].styles))
	}

	// identical replacement is not a change, so the pane keeps the line diff
	st.Lines = []string{"foo"}
	if _, ok = substituteRows(st, "s/o/o/", nil); ok {
		t.Fatal("identity substitute should not invent a diff")
	}
	if _, ok = substituteRows(st, "g/o/s/o/x/", nil); ok {
		t.Fatal("a global command stays on the line diff")
	}
	if _, ok = substituteRows(st, "s/(/", nil); ok {
		t.Fatal("a bad pattern stays on the line diff")
	}
	if _, ok = substituteRows(st, "99s/o/x/", nil); ok {
		t.Fatal("an address miss stays on the line diff")
	}

}

func TestInlineSubMatchesEngine(t *testing.T) {
	del := tcell.StyleDefault.Foreground(tcell.ColorRed)
	cases := []struct {
		cmd   string
		lines []string
	}{
		{"s/brown/red/", []string{"the quick brown fox"}},
		{"s/a/b/", []string{"a xa a"}},
		{"s/a/b/g", []string{"a xa a", "aaa", "none"}},
		{"2,3s/a/b/g", []string{"a", "a xa", "za", "a"}},
		{"s/abc/axc/", []string{"ababc"}},
		{"s/(f)(o)/\\2\\1/", []string{"fo"}},
		{"s/o/[&]/", []string{"foo"}},
		{"s/o/\\n/", []string{"foo"}},
		{"s/a*/X/", []string{"bbb"}},
		{"s/a*/X/g", []string{"b", "aa", ""}},
		{"s/é/e/g", []string{"café été"}},
		{"%s/a/b/", []string{"a", "xa", "z"}},
		{"s/hi/bye/3", []string{"hi hi hi hi"}},
		{"s/hi/bye/3i", []string{"hi hI HI hi"}},
		{"s/hi/bye/gi", []string{"Hi hI"}},
		{"s/%foo/$foo/", []string{"%foo"}},
		{"s/%(?P<foo>foo)/\\$foo/", []string{"%foo"}},
	}
	for _, c := range cases {
		st := EditState{Lines: append([]string(nil), c.lines...), Dot: len(c.lines)}
		prog, err := compileSub(argOf(st, c.cmd))
		rows, ok := substituteRows(st, c.cmd, nil)
		if err != nil {
			if ok {
				t.Fatalf("%s compiled fail but drew", c.cmd)
			}
			continue
		}
		if strings.Contains(prog.repl, "\n") {
			if ok {
				t.Fatalf("%s newline replacement drew inline", c.cmd)
			}
			continue
		}
		if !ok {
			for i, line := range c.lines {
				got := line
				if inSubRange(st, c.cmd, i+1) {
					got = applySubLine(line, prog)
				}
				if strings.Contains(got, "\n") {
					continue
				}
				if got != line {
					t.Fatalf("%s line %d changed but no inline row", c.cmd, i+1)
				}
			}
			continue
		}
		for i, line := range c.lines {
			want := line
			if inSubRange(st, c.cmd, i+1) {
				want = applySubLine(line, prog)
			}
			got := rows[i].text
			if rows[i].chg {
				got = dropped(rows[i].text, rows[i].styles, del)
			}
			if got != want {
				t.Fatalf("%s line %d display %q engine %q", c.cmd, i+1, got, want)
			}
			if rows[i].chg && len(rows[i].styles) != len([]rune(rows[i].text)) {
				t.Fatalf("%s line %d style len %d text %q", c.cmd, i+1, len(rows[i].styles), rows[i].text)
			}
		}
	}
}

func TestInlineSubRangeKeepsOneRowPerLine(t *testing.T) {
	lines := make([]string, 25)
	for i := range lines {
		lines[i] = "a"
	}
	st := EditState{Lines: lines, Dot: len(lines)}
	rows, ok := substituteRows(st, "10,20s/a/b/g", nil)
	if !ok || len(rows) != len(lines) {
		t.Fatalf("ok=%v rows=%d", ok, len(rows))
	}
	for i, rl := range rows {
		switch {
		case i+1 < 10 || i+1 > 20:
			if rl.chg || rl.text != "a" || rl.lineNum != i+1 {
				t.Fatalf("line %d %+v", i+1, rl)
			}
		default:
			if !rl.chg || rl.text != "ab" || rl.kind != 0 || rl.lineNum != i+1 {
				t.Fatalf("line %d %+v", i+1, rl)
			}
		}
	}
}

func TestInlineSubFoldsBothEnds(t *testing.T) {
	lines := make([]string, 40)
	for i := range lines {
		lines[i] = fmt.Sprintf("n%02da", i+1)
	}
	st := EditState{Lines: lines, Dot: len(lines)}
	rows, ok := substituteRows(st, "5,35s/a/b/g", nil)
	if !ok {
		t.Fatal("range")
	}
	shown := make([]viewRow, len(rows))
	for i, rl := range rows {
		shown[i] = viewRow{rline: rl, piece: rl.text}
	}
	out := bufferView(shown, 12, 0, 1)
	text := vtext(out)
	if !strings.Contains(text, "n05ab") || !strings.Contains(text, "n35ab") || !strings.Contains(text, "changed") {
		t.Fatalf("fold:\n%s", text)
	}
	for _, r := range out {
		if r.kind == 1 || r.kind == 2 {
			t.Fatalf("line diff leaked into the fold: %q", r.piece)
		}
	}
}

func TestSubstituteDrawsOnOneLine(t *testing.T) {
	const height = 16
	s, _ := drawUI(t, []string{"the quick brown fox"}, "p", 1, "s/brown/red/")
	rows := bufferRows(t, s, height)
	joined := strings.Join(rows, "\n")
	if strings.Count(joined, "brownred") != 1 {
		t.Fatalf("want one in-place row:\n%s", joined)
	}
	if strings.Contains(joined, "  - ") || strings.Contains(joined, "  + ") || strings.Contains(joined, "the quick red fox") {
		t.Fatalf("still a line diff:\n%s", joined)
	}
	buf := -1
	for i, row := range rows {
		if strings.Contains(row, "brownred") {
			buf = i
		}
	}
	cells, w, _ := s.GetContents()
	start := strings.Index(rows[buf], "brownred")
	want := []tcell.Color{
		tcell.ColorRed, tcell.ColorRed, tcell.ColorRed, tcell.ColorRed, tcell.ColorRed,
		tcell.ColorGreen, tcell.ColorGreen, tcell.ColorGreen,
	}
	for k, col := range want {
		fg, _, _ := cells[buf*w+start+k].Style.Decompose()
		if fg != col {
			t.Fatalf("brownred[%d] fg %v want %v", k, fg, col)
		}
	}
	plain, _, _ := cells[buf*w+start-1].Style.Decompose()
	if plain == tcell.ColorRed || plain == tcell.ColorGreen {
		t.Fatal("the space before the match is painted as a change")
	}

	s, _ = drawUI(t, []string{"a xa a"}, "s/a/b/g", 0, "s/a/b/g")
	rows = bufferRows(t, s, height)
	joined = strings.Join(rows, "\n")
	if strings.Count(joined, "ab xab ab") != 1 || strings.Contains(joined, "  - ") {
		t.Fatalf("global:\n%s", joined)
	}

	s, _ = drawUI(t, []string{"cat", "can", "car"}, "1,3s/a/x/", 0, "1,3s/a/x/")
	rows = bufferRows(t, s, height)
	joined = strings.Join(rows, "\n")
	for _, want := range []string{"caxt", "caxn", "caxr"} {
		if strings.Count(joined, want) != 1 {
			t.Fatalf("missing %s:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "  - ") || strings.Contains(joined, "  + ") {
		t.Fatalf("range became a line diff:\n%s", joined)
	}
}

func TestNthSubHighlightsOnlyThatMatch(t *testing.T) {
	st := EditState{Lines: []string{"hi hi hi hi"}, Dot: 1}
	rows, ok := substituteRows(st, "s/hi/bye/3", nil)
	if !ok || rows[0].text != "hi hi hibye hi" {
		t.Fatalf("ok=%v text %q", ok, rowText(rows))
	}
	if fgRun(rows[0], "hibye") != "rrggg" {
		t.Fatalf("spans %q", fgRun(rows[0], "hibye"))
	}
}

func TestSubstituteNewlineDrawsAsDiff(t *testing.T) {
	const height = 16
	s, _ := drawUI(t, []string{"hello world"}, "p", 1, "s/ /\\n/")
	rows, ok := substituteRows(EditState{Lines: []string{"hello world"}, Dot: 1}, "s/ /\\n/", nil)
	if ok || rows != nil {
		t.Fatal("a newline replacement stays off the inline view")
	}
	joined := strings.Join(bufferRows(t, s, height), "\n")
	for _, want := range []string{"- hello world", "+ hello", "+ world"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q:\n%s", want, joined)
		}
	}
}

func TestSubstituteRangeFoldsOnScreen(t *testing.T) {
	const height, width = 16, 40
	lines := make([]string, 40)
	for i := range lines {
		lines[i] = fmt.Sprintf("n%02da", i+1)
	}
	s := tcell.NewSimulationScreen("UTF-8")
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Fini() })
	s.SetSize(width, height)
	l := NewList("t.txt", lines)
	if l.commitTail("5,35s/a/b/g", false) {
		t.Fatal("quit")
	}
	l.Cursor = 0
	ui := &UI{screen: s, list: l, syn: LoadSyntaxDB(""), editLines: []string{"5,35s/a/b/g"}}
	ui.draw()
	rows := bufferRows(t, s, height)
	joined := strings.Join(rows, "\n")
	first := strings.Index(joined, "n05ab")
	note := strings.Index(joined, "changed")
	last := strings.Index(joined, "n35ab")
	if first < 0 || note < first || last < note {
		t.Fatalf("ends:\n%s", joined)
	}
	if strings.Contains(joined, "  - ") || strings.Contains(joined, "  + ") {
		t.Fatalf("marks:\n%s", joined)
	}
}

func argOf(st EditState, cmd string) string {
	cp := cloneState(st)
	arg, _, _, ok := substituteSpan(&cp, cmd)
	if !ok {
		return ""
	}
	return arg
}

func inSubRange(st EditState, cmd string, line int) bool {
	cp := cloneState(st)
	_, l1, l2, ok := substituteSpan(&cp, cmd)
	return ok && line >= l1 && line <= l2
}

func rowText(rows []rline) string {
	if len(rows) == 0 {
		return ""
	}
	return rows[0].text
}

func dropped(text string, styles []tcell.Style, del tcell.Style) string {
	var b strings.Builder
	for i, r := range []rune(text) {
		if i < len(styles) && styles[i] == del {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// fgRun labels each rune of needle: r red, g green, b blue, . other.
func fgRun(rl rline, needle string) string {
	rs := []rune(rl.text)
	i := strings.Index(rl.text, needle)
	if i < 0 {
		return ""
	}
	start := len([]rune(rl.text[:i]))
	var b strings.Builder
	for k := range []rune(needle) {
		if start+k >= len(rl.styles) {
			b.WriteByte('?')
			continue
		}
		fg, _, _ := rl.styles[start+k].Decompose()
		switch fg {
		case tcell.ColorRed:
			b.WriteByte('r')
		case tcell.ColorGreen:
			b.WriteByte('g')
		case tcell.ColorBlue:
			b.WriteByte('b')
		default:
			if k > 0 && start+k < len(rs) && rs[start+k] == ' ' {
				b.WriteByte(' ')
			} else {
				b.WriteByte('.')
			}
		}
	}
	return b.String()
}
