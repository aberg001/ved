package main

import (
	"fmt"
	"strconv"
	"strings"
)

// textColumn is the screen column where buffer text and command text start.
// The gutter to its left holds a line number or a command mark, a diff mark,
// and a space. It is at least 4 columns, the width of "%3d " and "  > ".
func textColumn(showNumbers bool, maxNum int) int {
	const cmd = 4
	if !showNumbers {
		return cmd
	}
	if maxNum < 1 {
		maxNum = 1
	}
	g := len(strconv.Itoa(maxNum)) + 2
	if g < cmd {
		return cmd
	}
	return g
}

// bufferGutter is the textColumn-wide margin in front of a buffer row.
// A diff mark sits in the column just before the separating space, so
// "- hello" and "hello" share a text column. Continuations and gap notes
// leave the margin blank.
func bufferGutter(textCol int, showNumbers bool, lineNum, kind int, cont bool) string {
	if textCol < 2 {
		textCol = 2
	}
	g := make([]rune, textCol)
	for i := range g {
		g[i] = ' '
	}
	if cont || kind == 5 {
		return string(g)
	}
	field := textCol - 2
	if showNumbers && lineNum > 0 {
		num := strconv.Itoa(lineNum)
		if len(num) > field {
			num = num[len(num)-field:]
		}
		copy(g[field-len(num):field], []rune(num))
	}
	switch kind {
	case 1:
		g[textCol-2] = '-'
	case 2:
		g[textCol-2] = '+'
	case 3, 4:
		g[textCol-2] = '↕'
	}
	return string(g)
}

// cmdGutter is the textColumn-wide margin in front of a command row.
// mark sits where a diff mark would sit: '>' command, '"' a/c/i text, '!' side effect.
func cmdGutter(textCol int, mark rune) string {
	if textCol < 2 {
		textCol = 2
	}
	if mark == 0 {
		mark = '>'
	}
	g := make([]rune, textCol)
	for i := range g {
		g[i] = ' '
	}
	g[textCol-2] = mark
	return string(g)
}

// cmdPrefix is the gutter mark for one command row.
// Body lines of a/i/c are quoted text. !, e, E, w, W, and : reach outside
// the buffer and wear '!'. Everything else is a normal command.
func cmdPrefix(line string, body bool) rune {
	if body {
		return '"'
	}
	if skipNote(cmdLetter(line)) != "" {
		return '!'
	}
	return '>'
}

// cmdLetter is the command byte after a syntactic address, or 0.
// wq is reported as 'w'. The address is not evaluated.
func cmdLetter(line string) byte {
	s := line
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	i := 0
	skipSpace := func() {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
	}
	skipAtom := func() {
		skipSpace()
		if i >= len(s) {
			return
		}
		switch s[i] {
		case '/', '?':
			_, i = takePattern(s, i, s[i])
		case '\'':
			i++
			if i < len(s) {
				i++
			}
		case '.', '$':
			i++
		case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9', '+', '-':
			if s[i] == '+' || s[i] == '-' {
				i++
			}
			for i < len(s) && s[i] >= '0' && s[i] <= '9' {
				i++
			}
		}
		for {
			j := i
			for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
				j++
			}
			if j < len(s) && (s[j] == '+' || s[j] == '-') {
				i = j + 1
				for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
					i++
				}
				for i < len(s) && s[i] >= '0' && s[i] <= '9' {
					i++
				}
				continue
			}
			break
		}
	}
	skipSpace()
	if i < len(s) && s[i] == '%' {
		i++
	}
	skipAtom()
	skipSpace()
	if i < len(s) && (s[i] == ',' || s[i] == ';') {
		i++
		skipAtom()
	}
	skipSpace()
	if i >= len(s) {
		return 0
	}
	rest := s[i:]
	if strings.HasPrefix(rest, "wq") && (len(rest) == 2 || rest[2] == ' ' || rest[2] == '\t') {
		return 'w'
	}
	return rest[0]
}

// skipNote is the historic-mode warning for a side-effect command whose
// effects were not performed. Other commands return "".
func skipNote(letter byte) string {
	switch letter {
	case '!', ':':
		return "not re-run"
	case 'e', 'E':
		return "not re-read"
	case 'w', 'W':
		return "not written"
	}
	return ""
}

// fitNote right-justifies note on a row of width, after the text.
// A note that does not fit is clipped. Fewer than four columns left
// drops the note; the status line keeps the full text.
func fitNote(width, textLen int, note string) (start int, shown string, ok bool) {
	if note == "" || width <= 0 {
		return 0, "", false
	}
	room := width - textLen - 1
	if room < 4 {
		return 0, "", false
	}
	nr := []rune(note)
	if len(nr) > room {
		nr = append(nr[:room-1], '…')
	}
	return width - len(nr), string(nr), true
}

// viewRow is one visual row in the buffer pane. A wrapped logical line
// is several of these; cont marks every row after the first.
type viewRow struct {
	rline
	piece string
	start int
	cont  bool
}

// rowGroup is a run of visual rows the pane keeps together: one logical
// line, including its wrap, and both halves of a one-line replacement.
type rowGroup struct {
	start, end int
	kind       int
	pair       int
	changed    bool
}

// bufferView chooses the visual rows to paint, at most pane of them.
// With no line changes, focus (dot) stays centered, clamped at the ends.
// A change anchors the pane. A span that fits is shown whole, with context
// above and below filling the pane. A taller span splits: the top half is
// anchored on the first change, the bottom half on the last, and a note
// names the lines the gap skips.
func bufferView(rows []viewRow, pane, focus, focusEnd int) []viewRow {
	if pane < 1 || len(rows) == 0 {
		return nil
	}
	gs := rowGroups(rows)
	first, last := -1, -1
	logical := 0
	for i, g := range gs {
		if !g.changed {
			continue
		}
		logical++
		if first < 0 {
			first = i
		}
		last = i
	}
	if first < 0 {
		top := viewTopFor(len(rows), pane, focus, focusEnd)
		end := top + pane
		if end > len(rows) {
			end = len(rows)
		}
		return cloneRows(rows[top:end])
	}
	spanStart := gs[first].start
	spanEnd := gs[last].end
	if pane < 3 || logical <= 1 || spanEnd-spanStart <= pane {
		return placeSpan(rows, gs, pane, spanStart, spanEnd)
	}
	return splitSpan(rows, gs, pane, first, last)
}

func rowGroups(rows []viewRow) []rowGroup {
	var gs []rowGroup
	for i := 0; i < len(rows); {
		j := i + 1
		for j < len(rows) && rows[j].cont {
			j++
		}
		if rows[i].pair != 0 {
			for j < len(rows) && rows[j].pair == rows[i].pair {
				j++
				for j < len(rows) && rows[j].cont && rows[j].pair == rows[i].pair {
					j++
				}
			}
		}
		g := rowGroup{start: i, end: j, kind: rows[i].kind, pair: rows[i].pair}
		for k := i; k < j; k++ {
			if rows[k].chg || (rows[k].kind >= 1 && rows[k].kind <= 4) {
				g.changed = true
			}
		}
		gs = append(gs, g)
		i = j
	}
	return gs
}

func groupAt(gs []rowGroup, row int) int {
	for i, g := range gs {
		if row >= g.start && row < g.end {
			return i
		}
	}
	return -1
}

// takeBefore walks backward from row and returns a start that covers
// about budget visual rows. A one-line replacement is never split.
// A single oversized line gives its tail, the part nearest row.
func takeBefore(gs []rowGroup, row, budget int) int {
	if budget <= 0 || row <= 0 {
		return row
	}
	left := budget
	for row > 0 && left > 0 {
		gi := groupAt(gs, row-1)
		if gi < 0 {
			break
		}
		g := gs[gi]
		h := g.end - g.start
		if h > left {
			if g.pair != 0 {
				break
			}
			return row - left
		}
		row = g.start
		left -= h
	}
	return row
}

// takeAfter walks forward from row. A single oversized line gives its head,
// the part nearest row.
func takeAfter(gs []rowGroup, row, budget int) int {
	n := 0
	if len(gs) > 0 {
		n = gs[len(gs)-1].end
	}
	if budget <= 0 || row >= n {
		return row
	}
	left := budget
	for row < n && left > 0 {
		gi := groupAt(gs, row)
		if gi < 0 {
			break
		}
		g := gs[gi]
		h := g.end - g.start
		if h > left {
			if g.pair != 0 {
				break
			}
			return row + left
		}
		row = g.end
		left -= h
	}
	return row
}

// takeForward covers budget rows beginning at group gi, in file order.
func takeForward(gs []rowGroup, gi, budget int) int {
	if gi < 0 || gi >= len(gs) || budget <= 0 {
		if gi < 0 || gi >= len(gs) {
			return 0
		}
		return gs[gi].start
	}
	used := 0
	end := gs[gi].start
	for i := gi; i < len(gs) && used < budget; i++ {
		h := gs[i].end - gs[i].start
		if used > 0 && used+h > budget {
			break
		}
		if used == 0 && h > budget {
			if gs[i].pair != 0 {
				return gs[i].end
			}
			return gs[i].start + budget
		}
		used += h
		end = gs[i].end
	}
	return end
}

// takeBackward covers budget rows ending at group gi.
func takeBackward(gs []rowGroup, gi, budget int) int {
	if gi < 0 || gi >= len(gs) || budget <= 0 {
		if gi < 0 || gi >= len(gs) {
			return 0
		}
		return gs[gi].end
	}
	used := 0
	start := gs[gi].end
	for i := gi; i >= 0 && used < budget; i-- {
		h := gs[i].end - gs[i].start
		if used > 0 && used+h > budget {
			break
		}
		if used == 0 && h > budget {
			if gs[i].pair != 0 {
				return gs[i].start
			}
			return gs[i].end - budget
		}
		used += h
		start = gs[i].start
	}
	return start
}

// placeSpan shows [spanStart, spanEnd) and fills the pane with context
// around it. A span taller than the pane shows its first rows.
func placeSpan(rows []viewRow, gs []rowGroup, pane, spanStart, spanEnd int) []viewRow {
	if spanEnd < spanStart {
		spanEnd = spanStart
	}
	if spanEnd-spanStart >= pane {
		end := spanStart + pane
		if end > len(rows) {
			end = len(rows)
		}
		if spanStart < 0 {
			spanStart = 0
		}
		return cloneRows(rows[spanStart:end])
	}
	extra := pane - (spanEnd - spanStart)
	above := extra / 2
	below := extra - above
	start := takeBefore(gs, spanStart, above)
	if got := spanStart - start; got < above {
		below += above - got
	}
	end := takeAfter(gs, spanEnd, below)
	if got := end - spanEnd; got < below {
		start = takeBefore(gs, start, below-got)
	}
	for end-start < pane {
		grew := false
		if end < len(rows) {
			n := takeAfter(gs, end, pane-(end-start))
			if n > end {
				end = n
				grew = true
			}
		}
		if start > 0 && end-start < pane {
			n := takeBefore(gs, start, pane-(end-start))
			if n < start {
				start = n
				grew = true
			}
		}
		if !grew {
			break
		}
	}
	if start < 0 {
		start = 0
	}
	if end > len(rows) {
		end = len(rows)
	}
	return cloneRows(rows[start:end])
}

func splitSpan(rows []viewRow, gs []rowGroup, pane, first, last int) []viewRow {
	topBudget := (pane - 1) / 2
	botBudget := pane - 1 - topBudget
	firstRow := gs[first].start
	lastEnd := gs[last].end

	aboveB := topBudget / 2
	headB := topBudget - aboveB
	if avail := firstRow; avail < aboveB {
		headB += aboveB - avail
		aboveB = avail
	}
	topStart := takeBefore(gs, firstRow, aboveB)
	if got := firstRow - topStart; got < aboveB {
		headB += aboveB - got
	}
	topEnd := takeForward(gs, first, headB)

	afterB := botBudget / 2
	tailB := botBudget - afterB
	if avail := len(rows) - lastEnd; avail < afterB {
		tailB += afterB - avail
		afterB = avail
	}
	botStart := takeBackward(gs, last, tailB)
	if got := lastEnd - botStart; got < tailB {
		afterB += tailB - got
	}
	botEnd := takeAfter(gs, lastEnd, afterB)

	if botStart <= topEnd {
		return placeSpan(rows, gs, pane, firstRow, lastEnd)
	}
	trimWindows(gs, pane, &topStart, &topEnd, &botStart, &botEnd)
	if botStart <= topEnd {
		return placeSpan(rows, gs, pane, firstRow, lastEnd)
	}
	note := gapNote(gs, topEnd, botStart)
	if note == "" {
		return placeSpan(rows, gs, pane, firstRow, lastEnd)
	}
	growWindows(gs, pane, &topStart, &topEnd, &botStart, &botEnd)
	out := cloneRows(rows[topStart:topEnd])
	out = append(out, noteRow(note))
	out = append(out, cloneRows(rows[botStart:botEnd])...)
	return out
}

// trimWindows drops outer context, then inner change rows, until the two
// windows and the note fit. The first and last change groups stay.
func trimWindows(gs []rowGroup, pane int, topStart, topEnd, botStart, botEnd *int) {
	for (*topEnd-*topStart)+1+(*botEnd-*botStart) > pane {
		if dropOuter(gs, topStart, topEnd, true) {
			continue
		}
		if dropOuter(gs, botStart, botEnd, false) {
			continue
		}
		if dropInner(gs, topStart, topEnd, false) {
			continue
		}
		if dropInner(gs, botStart, botEnd, true) {
			continue
		}
		over := (*topEnd - *topStart) + 1 + (*botEnd - *botStart) - pane
		if over > 0 && *botEnd-*botStart > over {
			*botEnd -= over
		}
		break
	}
}

func dropOuter(gs []rowGroup, start, end *int, fromTop bool) bool {
	if *end <= *start {
		return false
	}
	if fromTop {
		gi := groupAt(gs, *start)
		if gi < 0 || gs[gi].changed || gs[gi].end > *end {
			return false
		}
		*start = gs[gi].end
		return true
	}
	gi := groupAt(gs, *end-1)
	if gi < 0 || gs[gi].changed || gs[gi].start < *start {
		return false
	}
	*end = gs[gi].start
	return true
}

// dropInner removes one group from the side nearest the note.
// fromTop false drops the last group of the top window.
// dropInner removes the group nearest the note. The window's anchor group stays.
func dropInner(gs []rowGroup, start, end *int, bottom bool) bool {
	if *end <= *start {
		return false
	}
	if !bottom {
		gi := groupAt(gs, *end-1)
		if gi < 0 || gs[gi].start <= *start {
			return false
		}
		*end = gs[gi].start
		return true
	}
	gi := groupAt(gs, *start)
	if gi < 0 || gs[gi].end >= *end {
		return false
	}
	*start = gs[gi].end
	return true
}

func growWindows(gs []rowGroup, pane int, topStart, topEnd, botStart, botEnd *int) {
	for (*topEnd-*topStart)+1+(*botEnd-*botStart) < pane {
		grew := false
		room := pane - ((*topEnd - *topStart) + 1 + (*botEnd - *botStart))
		n := 0
		if len(gs) > 0 {
			n = gs[len(gs)-1].end
		}
		if *botEnd < n {
			n := takeAfter(gs, *botEnd, room)
			if n > *botEnd {
				*botEnd = n
				grew = true
				room = pane - ((*topEnd - *topStart) + 1 + (*botEnd - *botStart))
			}
		}
		if *topStart > 0 && room > 0 {
			n := takeBefore(gs, *topStart, room)
			if n < *topStart {
				*topStart = n
				grew = true
			}
		}
		if !grew {
			break
		}
	}
}

func gapNote(gs []rowGroup, gapStart, gapEnd int) string {
	var del, ins, from, to, repl, plain int
	for _, g := range gs {
		if g.start < gapStart || g.end > gapEnd {
			continue
		}
		if !g.changed {
			plain++
			continue
		}
		switch {
		case g.pair != 0:
			repl++
		case g.kind == 1:
			del++
		case g.kind == 2:
			ins++
		case g.kind == 3:
			from++
		case g.kind == 4:
			to++
		default:
			repl++
		}
	}
	n, verb := 0, ""
	switch {
	case from+to > 0 && del+ins+repl == 0:
		if from == 0 {
			n, verb = to, "copied"
		} else {
			n = from
			if to > n {
				n = to
			}
			verb = "moved"
		}
	case del > 0 && ins+from+to+repl == 0:
		n, verb = del, "deleted"
	case ins > 0 && del+from+to+repl == 0:
		n, verb = ins, "inserted"
	case del+ins+from+to+repl == 0:
		n, verb = plain, "unchanged"
	default:
		n = del + ins + repl
		if del > 0 && ins > 0 && del == ins && repl == 0 && from+to == 0 {
			n = del
		}
		verb = "changed"
	}
	if n <= 0 {
		return ""
	}
	word := "lines"
	if n == 1 {
		word = "line"
	}
	return fmt.Sprintf(". . . %d %s %s . . .", n, word, verb)
}

func noteRow(text string) viewRow {
	return viewRow{rline: rline{text: text, kind: 5}, piece: text}
}

func cloneRows(rows []viewRow) []viewRow {
	return append([]viewRow(nil), rows...)
}
