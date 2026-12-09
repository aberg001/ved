package main

import (
	"strings"
	"unicode/utf8"

	"github.com/gdamore/tcell/v2"
)

// substituteRows draws an s command in place. Each match stays on its line:
// the old text in red, then the replacement in green. Without g only the
// numbered match is called out, which is the first when no number is given.
// ok is false when the text is not a substitute, does not compile, addresses
// nothing, changes no line, or the replacement contains a newline. A split
// uses the ordinary before/after diff.
func substituteRows(parent EditState, cmd string, syn *Syntax) ([]rline, bool) {
	if strings.TrimSpace(cmd) == "" {
		return nil, false
	}
	st := cloneState(parent)
	arg, l1, l2, ok := substituteSpan(&st, cmd)
	if !ok {
		return nil, false
	}
	prog, err := compileSub(arg)
	if err != nil {
		return nil, false
	}
	if strings.Contains(prog.repl, "\n") {
		return nil, false
	}
	del := tcell.StyleDefault.Foreground(tcell.ColorRed)
	add := tcell.StyleDefault.Foreground(tcell.ColorGreen)
	plain := tcell.StyleDefault.Foreground(tcell.ColorDefault)
	rows := make([]rline, len(parent.Lines))
	any := false
	for i, line := range parent.Lines {
		rows[i] = rline{text: line, kind: 0, lineNum: i + 1}
		if i+1 < l1 || i+1 > l2 {
			continue
		}
		text, styles, chg := inlineSubLine(line, prog, syn, plain, del, add)
		if !chg {
			continue
		}
		rows[i] = rline{text: text, kind: 0, styles: styles, lineNum: i + 1, chg: true}
		any = true
	}
	if !any {
		return nil, false
	}
	return rows, true
}

// substituteSpan is the address and argument applyTo uses for s.
// The state is a clone: a search address may record LastRegex.
func substituteSpan(st *EditState, text string) (arg string, l1, l2 int, ok bool) {
	lines := strings.Split(text, "\n")
	if len(lines) > 1 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 || strings.TrimSpace(lines[0]) == "" {
		return "", 0, 0, false
	}
	cmdline := lines[0]
	ap := &addrParser{s: cmdline, st: st}
	var err error
	l1, l2, err = ap.parseRange()
	if err != nil {
		return "", 0, 0, false
	}
	rest := strings.TrimLeft(cmdline[ap.i:], " \t")
	if rest == "" || rest[0] != 's' {
		return "", 0, 0, false
	}
	arg = strings.TrimLeft(rest[1:], " \t")
	if l1 < 1 || l2 > len(st.Lines) {
		return "", 0, 0, false
	}
	return arg, l1, l2, true
}

// inlineSubLine lays the matches of one line end to end. A match whose
// replacement is identical stays plain. The whole match is one red span
// and the whole replacement one green span, including letters they share.
// Without g, only the numbered match is laid out.
func inlineSubLine(line string, p subProg, syn *Syntax, plain, del, add tcell.Style) (string, []tcell.Style, bool) {
	var locs [][]int
	if p.global {
		locs = p.re.FindAllStringSubmatchIndex(line, -1)
	} else {
		locs = nthLocs(line, p)
	}
	if len(locs) == 0 {
		return line, nil, false
	}
	base := LineStyles(line, syn, plain)
	var b strings.Builder
	var styles []tcell.Style
	pos, ri := 0, 0
	changed := false
	for _, loc := range locs {
		if len(loc) < 2 || loc[0] < pos || loc[1] < loc[0] || loc[1] > len(line) {
			continue
		}
		if loc[0] > pos {
			ri = appendPlain(&b, &styles, line[pos:loc[0]], base, ri, plain)
		}
		old := line[loc[0]:loc[1]]
		neu := p.re.ReplaceAllString(old, p.repl)
		if old == neu {
			ri = appendPlain(&b, &styles, old, base, ri, plain)
		} else {
			changed = true
			appendFixed(&b, &styles, old, del)
			appendFixed(&b, &styles, neu, add)
			ri += utf8.RuneCountInString(old)
		}
		pos = loc[1]
	}
	if pos < len(line) {
		appendPlain(&b, &styles, line[pos:], base, ri, plain)
	}
	if !changed {
		return line, nil, false
	}
	return b.String(), styles, true
}

func appendPlain(b *strings.Builder, styles *[]tcell.Style, s string, base []tcell.Style, ri int, plain tcell.Style) int {
	b.WriteString(s)
	for range []rune(s) {
		st := plain
		if ri < len(base) {
			st = base[ri]
		}
		*styles = append(*styles, st)
		ri++
	}
	return ri
}

func appendFixed(b *strings.Builder, styles *[]tcell.Style, s string, st tcell.Style) {
	b.WriteString(s)
	for range []rune(s) {
		*styles = append(*styles, st)
	}
}
