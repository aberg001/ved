package main

import (
	"strings"
	"unicode"
)

// wordWrap breaks long lines at whitespace when drawing.
// :set nowrap turns it off. The buffer text itself is unchanged.
var wordWrap = true

func setWordWrap(on bool) { wordWrap = on }

// wrapPiece is one visual row of a logical line.
// Start is the rune offset of Text in the original line.
type wrapPiece struct {
	Text  string
	Start int
}

// wrapLine breaks s into rows of at most width runes.
// A break falls after the last whitespace that fits. A word longer
// than width is broken hard so every rune stays reachable.
// width < 1 returns the line unchanged.
func wrapLine(s string, width int) []wrapPiece {
	r := []rune(s)
	if width < 1 || len(r) <= width {
		return []wrapPiece{{Text: s, Start: 0}}
	}
	var out []wrapPiece
	for i := 0; i < len(r); {
		end := i + width
		if end > len(r) {
			end = len(r)
		}
		br := end
		if end < len(r) {
			for j := end - 1; j > i; j-- {
				if unicode.IsSpace(r[j]) {
					br = j + 1
					break
				}
			}
		}
		if br <= i {
			br = end
		}
		out = append(out, wrapPiece{Text: string(r[i:br]), Start: i})
		i = br
	}
	return out
}

// wrapCursor maps a caret rune index onto a wrapLine result.
// A caret that sits on a break belongs to the next row, at column 0.
// When the last row is full and the caret is after it, piece is
// len(parts): the caller adds a blank row for the caret.
func wrapCursor(s string, width, col int) (piece, colIn int) {
	r := []rune(s)
	if col < 0 {
		col = 0
	}
	if col > len(r) {
		col = len(r)
	}
	if width < 1 {
		return 0, col
	}
	parts := wrapLine(s, width)
	for i, p := range parts {
		n := len([]rune(p.Text))
		if col < p.Start+n {
			return i, col - p.Start
		}
		if col == p.Start+n {
			if i+1 < len(parts) || n >= width {
				return i + 1, 0
			}
			return i, n
		}
	}
	return 0, 0
}

// displayLines is one logical command row split for the screen.
// prefix occupies the same columns on continuation rows.
func displayLines(prefix, content string, width int) []string {
	pr := []rune(prefix)
	if !wordWrap || width <= len(pr) {
		return []string{prefix + content}
	}
	parts := wrapLine(content, width-len(pr))
	pad := strings.Repeat(" ", len(pr))
	lines := make([]string, len(parts))
	for i, p := range parts {
		head := prefix
		if i > 0 {
			head = pad
		}
		lines[i] = head + p.Text
	}
	return lines
}

// caretCell is the visual row and column of a caret in content.
// extra is true when the caret needs a blank row after the text.
func caretCell(prefix, content string, width, caret int) (row, col int, extra bool) {
	pr := len([]rune(prefix))
	if !wordWrap || width <= pr {
		return 0, pr + caret, false
	}
	parts := wrapLine(content, width-pr)
	piece, colIn := wrapCursor(content, width-pr, caret)
	if piece >= len(parts) {
		return piece, pr, true
	}
	return piece, pr + colIn, false
}

// viewTopFor scrolls so target is on screen. When [target, spanEnd)
// fits in pane, the whole span stays on screen. A span taller than
// the pane shows its first row.
func viewTopFor(n, pane, target, spanEnd int) int {
	if pane < 1 || n < 1 || target < 0 {
		return 0
	}
	if target >= n {
		target = n - 1
	}
	if spanEnd <= target {
		spanEnd = target + 1
	}
	if spanEnd > n {
		spanEnd = n
	}
	top := target - pane/2
	if spanEnd-target <= pane {
		if top > target {
			top = target
		}
		if top+pane < spanEnd {
			top = spanEnd - pane
		}
		if top > target {
			top = target
		}
	} else {
		top = target
	}
	maxTop := n - pane
	if maxTop < 0 {
		maxTop = 0
	}
	if top > maxTop {
		top = maxTop
	}
	if top < 0 {
		top = 0
	}
	return top
}
