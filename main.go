package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/gdamore/tcell/v2"
)

const (
	syntaxConf = "/rool-drive/ved/syntax.conf"
)

type UI struct {
	screen tcell.Screen
	list   *StateList
	syn    *SyntaxDB
	// edit state: the pending command being edited, possibly multi-line
	editLines []string
	editRow   int
	editCol   int
	killRing  []string // most recent kill first
	quit      bool
	// appendMode is only the line-at-a-time feeder for startup scripts
	// (-e and ~/.ved/startup). Interactive editing never sets it: the command
	// window is ordinary text, and a "." line is just the last line of
	// an a/i/c command.
	appendMode bool
	appendIdx  int // index of the script command collecting a body
	// quiet: commands committed while set are marked Hidden (not shown in
	// history) — used when executing ~/.ved/startup at startup
	quiet bool
	// themeErr is a themes.json load error from startup, shown until a command runs.
	themeErr string
	// last computed screen position of the editing cursor (set by drawCmdPane)
	cursorRow int
	cursorCol int
}

func (u *UI) kill(text string) {
	if text == "" {
		return
	}
	u.killRing = append([]string{text}, u.killRing...)
	if len(u.killRing) > 10 {
		u.killRing = u.killRing[:10]
	}
}

// yank inserts the most recent kill at the cursor.
func (u *UI) yank() {
	if len(u.killRing) == 0 {
		return
	}
	u.insertText(u.killRing[0])
}

// insertText splices text at the current cursor position, handling
// embedded newlines by splitting rows.
func (u *UI) insertText(text string) {
	line := u.editLines[u.editRow]
	rr := []rune(line)
	if u.editCol > len(rr) {
		u.editCol = len(rr)
	}
	left := string(rr[:u.editCol]) + text
	right := string(rr[u.editCol:])
	parts := strings.Split(left, "\n")
	// the last part keeps the right side of the original line
	u.editLines[u.editRow] = parts[len(parts)-1] + right
	// insert the earlier parts as new rows above
	for i := len(parts) - 1; i > 0; i-- {
		u.editLines = append(u.editLines[:u.editRow], append([]string{parts[i-1]}, u.editLines[u.editRow:]...)...)
	}
	if len(parts) > 1 {
		u.editRow += len(parts) - 1
		u.editCol = len([]rune(parts[len(parts)-1]))
	} else {
		u.editCol = len([]rune(left))
	}
}

// wordForward returns (index of end of word at/after col, newCol).
func wordNext(rr []rune, col int) int {
	i := col
	for i < len(rr) && !isWordChar(rr[i]) {
		i++
	}
	for i < len(rr) && isWordChar(rr[i]) {
		i++
	}
	return i
}

func wordPrev(rr []rune, col int) int {
	i := col
	for i > 0 && !isWordChar(rr[i-1]) {
		i--
	}
	for i > 0 && isWordChar(rr[i-1]) {
		i--
	}
	return i
}

func isWordChar(r rune) bool {
	return r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}

func main() {
	filename := ""
	execFile := ""
	args := os.Args[1:]
	for i := 0; i < len(args); i++ {
		if args[i] == "-e" {
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "ved: -e requires a file argument")
				os.Exit(1)
			}
			i++
			execFile = args[i]
		} else if args[i] == "-h" || args[i] == "--help" {
			fmt.Fprintf(os.Stderr, "usage: ved [-e execfile] [file]\n")
			os.Exit(0)
		} else {
			filename = args[i]
		}
	}
	var lines []string
	if filename != "" {
		if data, err := os.ReadFile(filename); err == nil {
			t := strings.TrimRight(string(data), "\n")
			if t != "" {
				lines = strings.Split(t, "\n")
			}
		}
	}
	list := NewList(filename, lines)

	// Execute an -e command file as though its lines were typed at the end
	// of the command history. If it doesn't end with q, the commands stay
	// in the history and the interactive session continues.
	if execFile != "" {
		syn := LoadSyntaxDB(syntaxConf)
		ui := &UI{list: list, syn: syn, editLines: []string{""}}
		data, err := os.ReadFile(execFile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ved: %v\n", err)
			os.Exit(1)
		}
		for _, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
			ui.editLines = []string{line}
			ui.editRow, ui.editCol = 0, len(line)
			ui.commit()
			if ui.quit {
				fmt.Fprintln(os.Stderr, "ved: done")
				os.Exit(0)
			}
			if msg := ui.startupErr(); msg != "" {
				fmt.Fprintf(os.Stderr, "ved: %s: %s\n", line, msg)
			}
		}
	}

	syn := LoadSyntaxDB(syntaxConf)

	screen, err := tcell.NewScreen()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := screen.Init(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer screen.Fini()

	ui := &UI{screen: screen, list: list, syn: syn, editLines: []string{""}}

	// User themes load before startup, so ~/.ved/startup can :set theme=name.
	// A missing themes file leaves the built-in light and dark themes.
	if err := loadUserThemes(); err != nil {
		ui.themeErr = err.Error()
	} else {
		applyUserTheme()
	}

	// Execute ~/.ved/startup lines silently: commands apply (settings
	// like :set nu take effect) but are marked Hidden so they never show in
	// the command history pane. Errors are reported on the status line and
	// don't stop the session.
	if home, err := os.UserHomeDir(); err == nil {
		if data, err := os.ReadFile(filepath.Join(home, ".ved", "startup")); err == nil {
			for _, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
				if strings.TrimSpace(line) == "" {
					continue
				}
				ui.editLines = []string{line}
				ui.editRow, ui.editCol = 0, len(line)
				ui.quiet = true
				ui.commit()
				ui.quiet = false
			}
		}
	}

	screen.SetStyle(tcell.StyleDefault.Background(theme.Bg).Foreground(theme.Fg))

	for !ui.quit {
		ui.draw()
		ev := screen.PollEvent()
		switch ev := ev.(type) {
		case *tcell.EventResize:
			screen.Sync()
		case *tcell.EventKey:
			if ev.Key() == tcell.KeyCtrlZ {
				suspendProcess(screen)
				continue
			}
			ui.handleKey(ev)
			if ui.quit {
				break
			}
		}
	}
}

func vedlog(msg string) {
	if p := os.Getenv("VEDLOG"); p != "" {
		f, _ := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
		if f != nil {
			fmt.Fprintln(f, msg)
			f.Close()
		}
	}
}

func NewBuffer() *Buffer { return &Buffer{} }

// currentEdit returns the full pending command text.
func (u *UI) currentEdit() string { return strings.Join(u.editLines, "\n") }

func (u *UI) handleKey(ev *tcell.EventKey) {
	k := ev.Key()
	vedlog(fmt.Sprintf("key: k=%d rune=%q mods=%v", k, ev.Rune(), ev.Modifiers()))
	line := u.editLines[u.editRow]
	switch k {
	case tcell.KeyBackspace, tcell.KeyBackspace2, tcell.KeyCtrlH:
		rr := []rune(line)
		if u.editCol > 0 {
			line = string(rr[:u.editCol-1]) + string(rr[u.editCol:])
			u.editCol--
			u.editLines[u.editRow] = line
		} else if u.editRow > 0 {
			prev := u.editLines[u.editRow-1]
			u.editLines[u.editRow-1] = prev + line
			u.editLines = append(u.editLines[:u.editRow], u.editLines[u.editRow+1:]...)
			u.editRow--
			u.editCol = len([]rune(prev))
		}
	case tcell.KeyDelete:
		rr := []rune(line)
		if u.editCol < len(rr) {
			line = string(rr[:u.editCol]) + string(rr[u.editCol+1:])
			u.editLines[u.editRow] = line
		} else if u.editRow < len(u.editLines)-1 {
			u.editLines[u.editRow] = line + u.editLines[u.editRow+1]
			u.editLines = append(u.editLines[:u.editRow+1], u.editLines[u.editRow+2:]...)
		}
	case tcell.KeyLeft, tcell.KeyCtrlB:
		if u.editCol > 0 {
			u.editCol--
		} else if u.editRow > 0 {
			u.editRow--
			u.editCol = len([]rune(u.editLines[u.editRow]))
		}
	case tcell.KeyRight, tcell.KeyCtrlF:
		rr := []rune(line)
		if u.editCol < len(rr) {
			u.editCol++
		} else if u.editRow < len(u.editLines)-1 {
			u.editRow++
			u.editCol = 0
		}
	case tcell.KeyHome, tcell.KeyCtrlA:
		u.editCol = 0
	case tcell.KeyEnd, tcell.KeyCtrlE:
		u.editCol = len([]rune(line))
	case tcell.KeyCtrlK:
		rr := []rune(line)
		if u.editCol < len(rr) {
			u.kill(string(rr[u.editCol:]))
		} else if u.editRow < len(u.editLines)-1 {
			// at EOL: kill the line break
			u.kill("\n")
		}
		u.editLines[u.editRow] = string(rr[:u.editCol])
		if u.editRow < len(u.editLines)-1 {
			u.editLines = append(u.editLines[:u.editRow+1], u.editLines[u.editRow+2:]...)
		}
	case tcell.KeyCtrlP, tcell.KeyUp:
		if u.editRow > 0 {
			u.editRow--
			u.editCol = len([]rune(u.editLines[u.editRow]))
			break
		}
		if u.appendMode {
			// A startup script left a body open. Fold the in-progress line
			// into that command before leaving it.
			if text := strings.TrimRight(u.currentEdit(), "\n"); strings.TrimSpace(text) != "" {
				u.list.Nodes[u.appendIdx].Text += "\n" + text
			}
			u.appendMode = false
			u.historyUp()
			break
		}
		if u.list.Cursor == len(u.list.Nodes) {
			u.parkFreshDraft()
		} else {
			u.commitEditOnLeave(u.list.Cursor)
		}
		u.historyUp()
	case tcell.KeyCtrlN, tcell.KeyDown:
		if u.editRow < len(u.editLines)-1 {
			u.editRow++
			u.editCol = len([]rune(u.editLines[u.editRow]))
		} else {
			if u.list.Cursor < len(u.list.Nodes) {
				u.commitEditOnLeave(u.list.Cursor)
			}
			u.historyDown()
		}
	case tcell.KeyCtrlY:
		u.yank()
	case tcell.KeyCtrlW:
		// delete word before cursor (readline: unix-word-rubout)
		rr := []rune(line)
		if u.editCol > 0 {
			n := wordPrev(rr, u.editCol)
			u.kill(string(rr[n:u.editCol]))
			line = string(rr[:n]) + string(rr[u.editCol:])
			u.editCol = n
			u.editLines[u.editRow] = line
		}
	case tcell.KeyCtrlU:
		// kill from cursor to start of line
		rr := []rune(line)
		if u.editCol > 0 {
			u.kill(string(rr[:u.editCol]))
			line = string(rr[u.editCol:])
			u.editCol = 0
			u.editLines[u.editRow] = line
		}
	case tcell.KeyCtrlD:
		// delete char under cursor (forward delete)
		rr := []rune(line)
		if u.editCol < len(rr) {
			line = string(rr[:u.editCol]) + string(rr[u.editCol+1:])
			u.editLines[u.editRow] = line
		} else if u.editRow < len(u.editLines)-1 {
			u.editLines[u.editRow] = line + u.editLines[u.editRow+1]
			u.editLines = append(u.editLines[:u.editRow+1], u.editLines[u.editRow+2:]...)
		}
	case tcell.KeyCtrlT:
		// transpose chars
		rr := []rune(line)
		if u.editCol > 0 && u.editCol < len(rr) {
			rr[u.editCol-1], rr[u.editCol] = rr[u.editCol], rr[u.editCol-1]
			u.editCol++
			u.editLines[u.editRow] = string(rr)
		}
	case tcell.KeyRune:
		r := ev.Rune()
		if ev.Modifiers()&tcell.ModCtrl != 0 {
			// control-modified runes are not printable text; ignore
			break
		}
		if ev.Modifiers()&tcell.ModAlt != 0 {
			rr := []rune(line)
			switch r {
			case 'b': // backward word
				if u.editCol > 0 {
					u.editCol = wordPrev(rr, u.editCol)
				}
			case 'f': // forward word
				u.editCol = wordNext(rr, u.editCol)
			case 'd': // kill word forward
				if u.editCol < len(rr) {
					n := wordNext(rr, u.editCol)
					u.kill(string(rr[u.editCol:n]))
					line = string(rr[:u.editCol]) + string(rr[n:])
					u.editLines[u.editRow] = line
				}
			case 127, 8: // alt-backspace: like ctrl-w
				if u.editCol > 0 {
					n := wordPrev(rr, u.editCol)
					u.kill(string(rr[n:u.editCol]))
					line = string(rr[:n]) + string(rr[u.editCol:])
					u.editCol = n
					u.editLines[u.editRow] = line
				}
			}
			return
		}
		rr := []rune(line)
		if u.editCol > len(rr) {
			u.editCol = len(rr)
		}
		line = string(rr[:u.editCol]) + string(r) + string(rr[u.editCol:])
		u.editCol++
		u.editLines[u.editRow] = line
	case tcell.KeyEnter:
		// A startup script can still be collecting a body. Typing never
		// enters that mode; Enter there is the script feeder's next line.
		if u.appendMode {
			u.commit()
			break
		}
		u.breakLine()
	}
}

// breakLine is Enter in the command window: split the line at the caret
// and leave the caret at column 0 of the new line. A finished command on
// the fresh line is filed into history. Nothing here enters a capture mode,
// and a "." line is kept as text.
func (u *UI) breakLine() {
	if strings.TrimSpace(u.currentEdit()) == "u" {
		u.doUndo()
		return
	}
	if u.promotePrefixedCommand() {
		return
	}
	if u.list.Cursor == len(u.list.Nodes) && len(u.editLines) == 1 {
		t := strings.TrimSpace(u.editLines[0])
		if t == "" || t == "." {
			return
		}
	}
	u.splitAtCaret()
	if u.list.Cursor == len(u.list.Nodes) {
		u.commitFinishedDraft()
	}
}

// splitAtCaret breaks the current line at the caret. The caret goes to
// column 0 of the right-hand line.
func (u *UI) splitAtCaret() {
	rr := []rune(u.editLines[u.editRow])
	if u.editCol > len(rr) {
		u.editCol = len(rr)
	}
	left := string(rr[:u.editCol])
	right := string(rr[u.editCol:])
	u.editLines[u.editRow] = left
	u.editLines = append(u.editLines[:u.editRow+1],
		append([]string{right}, u.editLines[u.editRow+1:]...)...)
	u.editRow++
	u.editCol = 0
}

// promotePrefixedCommand handles typing a new a/i/c command in front of an
// existing command line. The line is "i"+"a" with the caret between them;
// a plain split would leave the caret on "a", and the next letters would
// glue onto the old command. Instead the old line is restored and the new
// command starts on its own lines above it, with the caret on a fresh line.
func (u *UI) promotePrefixedCommand() bool {
	if u.editRow != 0 || u.list.Cursor >= len(u.list.Nodes) {
		return false
	}
	rr := []rune(u.editLines[0])
	if u.editCol <= 0 || u.editCol >= len(rr) {
		return false
	}
	prefix := string(rr[:u.editCol])
	rest := string(rr[u.editCol:])
	if !cmdTakesBody(prefix) {
		return false
	}
	orig := strings.Split(u.list.Nodes[u.list.Cursor].Text, "\n")
	if len(orig) == 0 || rest != orig[0] || len(u.editLines) != len(orig) {
		return false
	}
	for i := 1; i < len(orig); i++ {
		if u.editLines[i] != orig[i] {
			return false
		}
	}
	idx := u.list.Cursor
	u.list.insertStale(idx, prefix)
	u.editLines = []string{prefix, ""}
	u.editRow = 1
	u.editCol = 0
	u.list.afterMove(false)
	return true
}

// commitFinishedDraft files a completed command off the fresh line.
// A one-line command is complete when Enter is pressed at its end.
// An a/i/c command is complete when Enter is pressed at the end of its
// "." line. The "." stays in the stored text. Enter in the middle of a
// line, or a body that has no "." yet, only inserts a line break.
func (u *UI) commitFinishedDraft() {
	if u.editRow != len(u.editLines)-1 || u.editLines[u.editRow] != "" {
		return
	}
	finished := u.editLines[:u.editRow]
	if len(finished) == 0 {
		return
	}
	if cmdTakesBody(finished[0]) {
		if strings.TrimSpace(finished[len(finished)-1]) != "." {
			return
		}
		u.quit = u.list.commitTail(strings.Join(finished, "\n"), u.quiet)
		u.resetEdit()
		u.list.afterMove(true)
		return
	}
	if len(finished) != 1 {
		return
	}
	u.quit = u.list.commitTail(finished[0], u.quiet)
	u.resetEdit()
	u.list.afterMove(true)
}

// parkFreshDraft keeps an uncommitted fresh line when Up leaves it, so the
// text is not thrown away. Effects do not run; Enter on the fresh line is
// what commits a command.
func (u *UI) parkFreshDraft() {
	text := strings.TrimRight(u.currentEdit(), "\n")
	if strings.TrimSpace(text) == "" || strings.TrimSpace(text) == "." {
		return
	}
	l := u.list
	if l.Cursor != len(l.Nodes) {
		return
	}
	l.Nodes = append(l.Nodes, Node{Text: text, Hidden: u.quiet, Stale: true})
}

// historyUp moves the edit cursor to the previous visible command.
func (u *UI) historyUp() {
	l := u.list
	for l.Cursor > 0 && l.Nodes[l.Cursor-1].Hidden {
		l.Cursor--
	}
	if l.Cursor == 0 {
		return
	}
	l.Cursor--
	u.loadCurrent()
	l.afterMove(false)
}

// historyDown moves the edit cursor to the next visible command.
// The caller has already stored an edit of the node being left.
func (u *UI) historyDown() {
	l := u.list
	if l.Cursor >= len(l.Nodes) {
		return
	}
	l.Cursor++
	for l.Cursor < len(l.Nodes) && l.Nodes[l.Cursor].Hidden {
		l.Cursor++
	}
	if l.Cursor == len(l.Nodes) {
		u.resetEdit()
		l.afterMove(true)
	} else {
		u.loadCurrent()
		l.afterMove(false)
	}
}

// loadCurrent puts the command at the cursor into the editor.
func (u *UI) loadCurrent() {
	l := u.list
	if l.Cursor < len(l.Nodes) {
		u.editLines = strings.Split(l.Nodes[l.Cursor].Text, "\n")
		if len(u.editLines) == 0 {
			u.editLines = []string{""}
		}
		u.editRow = len(u.editLines) - 1
		u.editCol = len([]rune(u.editLines[u.editRow]))
	}
}

func (u *UI) resetEdit() {
	u.editLines = []string{""}
	u.editRow = 0
	u.editCol = 0
}

// commitEditOnLeave stores a change to node i when the cursor leaves it.
// An open node keeps its text and is not performed.
func (u *UI) commitEditOnLeave(i int) {
	if i < 0 || i >= len(u.list.Nodes) {
		return
	}
	text := strings.TrimRight(u.currentEdit(), "\n")
	n := &u.list.Nodes[i]
	if n.Open {
		if text != n.Text {
			n.Text = text
		}
		return
	}
	if text != n.Text {
		u.list.editNode(i, text)
	}
}

// startupErr is the sticky or node error from the latest stored state.
func (u *UI) startupErr() string {
	for i := len(u.list.Nodes) - 1; i >= 0; i-- {
		n := u.list.Nodes[i]
		if n.Err != "" {
			return n.Err
		}
		if n.State != nil && n.State.StickyErr != "" {
			return n.State.StickyErr
		}
	}
	return ""
}

// commit handles Enter on the pending command.
// cmdTakesBody returns true if the command text is a/i/c (with any address)
// and thus consumes following lines as its body.
func cmdTakesBody(text string) bool {
	t := strings.TrimSpace(text)
	// strip an address prefix crudely: skip leading chars valid in addresses
	i := 0
	for i < len(t) {
		r := rune(t[i])
		if r >= '0' && r <= '9' || r == '.' || r == '$' || r == '+' || r == '-' ||
			r == ',' || r == ';' || r == '/' || r == '?' || r == ' ' || r == '\t' ||
			r == '%' {
			// regex addresses may contain letters; bail if we hit one unquoted
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
				break
			}
			i++
			continue
		}
		break
	}
	rest := strings.TrimSpace(t[i:])
	if len(rest) >= 1 && (rest[0] == 'a' || rest[0] == 'i' || rest[0] == 'c') &&
		(len(rest) == 1 || rest[1] == ' ' || rest[1] == '\t') {
		return true
	}
	// G/V (interactive global) collect one response per matching line
	if len(rest) >= 2 && (rest[0] == 'G' || rest[0] == 'V') &&
		(rest[1] == '/' || rest[1] == '?' || rest[1] == '%' || rest[1] == ':') {
		return true
	}
	// g/v whose tail command is a/i/c collects a body for it
	if len(rest) >= 1 && (rest[0] == 'g' || rest[0] == 'v') && len(rest) > 1 {
		delim := rest[1]
		if j := strings.IndexByte(rest[2:], delim); j >= 0 {
			tail := strings.TrimLeft(rest[2+j+1:], " \t")
			if len(tail) >= 1 && (tail[0] == 'a' || tail[0] == 'i' || tail[0] == 'c') &&
				(len(tail) == 1 || tail[1] == ' ' || tail[1] == '\t') {
				return true
			}
		}
	}
	return false
}

func (u *UI) commit() {
	text := u.currentEdit()
	trimmed := strings.TrimSpace(text)

	// u pops the last visible command wherever the cursor sits. It is not stored.
	if trimmed == "u" {
		u.doUndo()
		return
	}

	if u.appendMode {
		if trimmed == "." {
			// Keep the terminator in the command text. Apply strips it
			// from the body, so the buffer does not gain a "." line.
			u.list.Nodes[u.appendIdx].Text += "\n."
			quit := u.list.finishOpen(u.appendIdx)
			u.appendMode = false
			u.list.Cursor = len(u.list.Nodes)
			u.resetEdit()
			u.list.afterMove(true)
			u.quit = quit
			return
		}
		u.list.Nodes[u.appendIdx].Text += "\n" + text
		u.list.Cursor = u.appendIdx + 1
		u.resetEdit()
		return
	}

	if u.list.Cursor < len(u.list.Nodes) {
		// Script entry landed on a history line. Store the text. Do not
		// insert a blank node: that slot is what made later w/q look dead.
		u.list.editNode(u.list.Cursor, text)
		u.loadCurrent()
		return
	}

	if trimmed == "" || trimmed == "." {
		return
	}
	if cmdTakesBody(text) {
		u.list.Nodes = append(u.list.Nodes, Node{Text: text, Hidden: u.quiet, Open: true})
		u.appendIdx = len(u.list.Nodes) - 1
		u.list.Cursor = len(u.list.Nodes)
		u.appendMode = true
		u.resetEdit()
		return
	}
	u.quit = u.list.commitTail(text, u.quiet)
	u.resetEdit()
	u.list.afterMove(true)
}

func (u *UI) doUndo() {
	u.list.undo()
	u.appendMode = false
	u.appendIdx = 0
	u.resetEdit()
	u.list.afterMove(true)
}

// paneView is the buffer on screen and the parent it is diffed against.
// cmd is the command whose effect is showing. It is empty when the prompt
// is empty and the buffer is the tip itself.
type paneView struct {
	shown      EditState
	parent     EditState
	cmd        string
	previewErr string
	nodeErr    string
	differ     bool
}

func (u *UI) paneView() paneView {
	l := u.list
	edit := u.currentEdit()

	if u.appendMode && u.appendIdx >= 0 && u.appendIdx < len(l.Nodes) {
		parent := l.parentState(u.appendIdx)
		text := l.Nodes[u.appendIdx].Text
		differ := strings.TrimSpace(edit) != ""
		if differ {
			text += "\n" + edit
		}
		next, _, err := Apply(parent, text)
		verr := ""
		if differ && err != nil {
			verr = err.Error()
		}
		return paneView{shown: next, parent: parent, cmd: text, previewErr: verr, differ: differ}
	}

	if l.Cursor >= len(l.Nodes) {
		// An empty fresh line has nothing to preview. Show the tip against
		// itself so the last command's marks leave the buffer. The tip's
		// message still fills the status line.
		if strings.TrimSpace(edit) == "" || strings.TrimSpace(edit) == "." {
			shown := l.tipState()
			return paneView{shown: shown, parent: cloneState(shown)}
		}
		tip := l.tipState()
		next, _, err := Apply(tip, edit)
		verr := ""
		if err != nil {
			verr = err.Error()
		}
		return paneView{shown: next, parent: tip, cmd: edit, previewErr: verr, differ: true}
	}

	i := l.Cursor
	parent := l.parentState(i)
	n := l.Nodes[i]
	if n.Open || edit != n.Text {
		next, _, err := Apply(parent, edit)
		differ := edit != n.Text
		verr := ""
		if differ && err != nil {
			verr = err.Error()
		}
		return paneView{shown: next, parent: parent, cmd: edit, previewErr: verr, differ: differ}
	}
	l.materialize(i)
	shown := cloneState(l.Root)
	if l.Nodes[i].State != nil {
		shown = cloneState(*l.Nodes[i].State)
	}
	return paneView{shown: shown, parent: parent, cmd: n.Text, nodeErr: l.Nodes[i].Err}
}

// rline is one logical row in the buffer diff.
// kind: 0 normal, 1 old (red), 2 new (green), 3 moved-from, 4 moved-to, 5 gap note.
// pair ties the old and new rows of a one-line replacement so a window
// does not show one without the other.
// chg marks a same-line substitute. The gutter stays blank, and the pane
// still treats the row as a change.
type rline struct {
	text    string
	kind    int
	styles  []tcell.Style
	lineNum int // 1-based line number in the preview buffer for normal lines
	oldIdx  int // 0-based index into the base buffer for old lines
	pair    int
	chg     bool
}

// editIsSub reports whether the pending command is a substitute (s), so the
// diff can be rendered characterwise: changed chars highlighted, common
// parts left plain.
func (u *UI) editIsSub() bool {
	e := u.currentEdit()
	if u.appendMode && u.appendIdx < len(u.list.Nodes) {
		e = u.list.Nodes[u.appendIdx].Text + "\n" + e
	}
	if len(e) < 2 || e[0] != 's' {
		return false
	}
	switch e[1] {
	case '/', '|', '^', ',', '%', '@', ';', '#':
		return true
	}
	return false
}

// charDiffPair computes rune-indexed styles for an old/new line pair:
// deleted ranges on the old line get delSt, inserted ranges on the new
// line get addSt; common characters keep their syntax style.
func charDiffPair(oldText, newText string, syn *Syntax, delSt, addSt, bodySt tcell.Style) (oldSt, newSt []tcell.Style) {
	baseOld := LineStyles(oldText, syn, bodySt)
	baseNew := LineStyles(newText, syn, bodySt)
	for _, ch := range DiffRunes([]rune(oldText), []rune(newText)) {
		for i := ch.OldStart; i < ch.OldEnd && i < len(baseOld); i++ {
			baseOld[i] = delSt
		}
		for i := ch.NewStart; i < ch.NewEnd && i < len(baseNew); i++ {
			baseNew[i] = addSt
		}
	}
	return baseOld, baseNew
}

// overlayMove recolors rows affected by a just-issued m/t command so the
// preview shows what actually moved instead of an arbitrary delete/insert
// pair. A block move like 1,3m4 is content-identical to moving the
// intervening line the other way; only the engine knows which block the
// user meant.
func overlayMove(rows []rline, mv *MoveInfo) {
	if mv == nil {
		return
	}
	size := mv.L2 - mv.L1 + 1
	newStart := mv.Dest
	if !mv.Copy {
		// the block is deleted first; if the destination was after the block,
		// the insertion point shifts up by the block size (dest can't fall
		// inside the block — ed forbids that)
		if mv.Dest > mv.L2 {
			newStart = mv.Dest - size
		}
	}
	for k := range rows {
		if mv.Copy {
			// source lines stay put; only the inserted block is marked
			if rows[k].lineNum >= newStart+1 && rows[k].lineNum <= newStart+size {
				rows[k].kind = 4
			}
		} else {
			if rows[k].kind == 1 && rows[k].oldIdx+1 >= mv.L1 && rows[k].oldIdx+1 <= mv.L2 {
				rows[k].kind = 3
			}
			if rows[k].lineNum >= newStart+1 && rows[k].lineNum <= newStart+size {
				rows[k].kind = 4
			}
		}
	}
}

// diffRows is the before/after line diff. A one-line substitute that this
// path still sees keeps the older per-character coloring on the two rows.
func (u *UI) diffRows(base, preview []string, syn *Syntax, mv *MoveInfo) []rline {
	var rows []rline
	changes := DiffLine(base, preview)
	pairSeq := 0
	ci := 0
	oi, ni := 0, 0
	for oi < len(base) || ni < len(preview) {
		if ci < len(changes) && oi >= changes[ci].OldStart && ni >= changes[ci].NewStart {
			ch := changes[ci]
			pair := 0
			if ch.OldEnd-ch.OldStart == 1 && ch.NewEnd-ch.NewStart == 1 {
				pairSeq++
				pair = pairSeq
			}
			for i := ch.OldStart; i < ch.OldEnd; i++ {
				// deleted lines keep their pre-edit line numbers
				rows = append(rows, rline{text: base[i], kind: 1, oldIdx: i, lineNum: i + 1, pair: pair})
			}
			for i := ch.NewStart; i < ch.NewEnd; i++ {
				rows = append(rows, rline{text: preview[i], kind: 2, lineNum: i + 1, pair: pair})
			}
			if ch.OldEnd-ch.OldStart == 1 && ch.NewEnd-ch.NewStart == 1 && u.editIsSub() {
				delSt := tcell.StyleDefault.Foreground(theme.DelFg)
				addSt := tcell.StyleDefault.Foreground(theme.AddFg)
				rows[len(rows)-2].styles, rows[len(rows)-1].styles = charDiffPair(
					base[ch.OldStart], preview[ch.NewStart], syn, delSt, addSt,
					tcell.StyleDefault.Foreground(theme.Fg))
			}
			oi, ni = ch.OldEnd, ch.NewEnd
			ci++
			continue
		}
		if ni < len(preview) {
			rows = append(rows, rline{text: preview[ni], kind: 0, lineNum: ni + 1})
			oi++
			ni++
		}
	}
	if len(changes) > 0 {
		overlayMove(rows, mv)
	}
	return rows
}

func (u *UI) draw() {
	s := u.screen
	w, h := s.Size()
	s.SetStyle(tcell.StyleDefault.Background(theme.Bg).Foreground(theme.Fg))
	s.Clear()
	statusRow := h - 1 - cmdPaneHeight(h)
	topRows := statusRow

	view := u.paneView()
	preview := &Buffer{Lines: view.shown.Lines}
	base := &Buffer{Lines: view.parent.Lines}
	dot := view.shown.Dot
	vedlog(fmt.Sprintf("draw: previewLines=%d curLine=%d cursor=%d cmds=%d lastMsg=%q perr=%q edit=%q",
		preview.NumLines(), dot, u.list.Cursor, len(u.list.Nodes), view.shown.Msg, view.previewErr, u.currentEdit()))

	// Build the render list: merged diff view.
	// A substitute is drawn from the command's own matches, one row per
	// line, instead of a deleted line followed by an inserted line.
	var rows []rline
	syn := u.syn.For(view.shown.Filename)
	if sub, ok := substituteRows(view.parent, view.cmd, syn); ok {
		rows = sub
	} else {
		rows = u.diffRows(base.Lines, preview.Lines, syn, view.shown.Move)
	}
	maxNum := 1
	if view.shown.ShowNumbers {
		for _, rl := range rows {
			if rl.lineNum > maxNum {
				maxNum = rl.lineNum
			}
		}
	}
	textCol := textColumn(view.shown.ShowNumbers, maxNum)
	// viewRow is one visual row. A wrapped logical line is several of these.
	// Every row wraps in the columns to the right of textCol, so a diff
	// mark in the gutter does not make that line wrap sooner.
	var shown []viewRow
	for _, rl := range rows {
		cw := w - textCol
		parts := []wrapPiece{{Text: rl.text, Start: 0}}
		if wordWrap {
			if cw < 1 {
				cw = 1
			}
			parts = wrapLine(rl.text, cw)
		}
		for i, p := range parts {
			shown = append(shown, viewRow{rline: rl, piece: p.Text, start: p.Start, cont: i > 0})
		}
	}
	// An addressed :foo has not changed the buffer yet. Highlight the
	// lines the address names, and keep that span on screen while it is typed.
	hi1, hi2, hiOK := 0, 0, false
	if sameLines(view.shown.Lines, view.parent.Lines) {
		hi1, hi2, hiOK = filterRange(view.parent, view.cmd)
	}
	// No line change: keep dot centered. A change anchors the pane instead,
	// so a delete at the top of a long file is not scrolled off to show dot.
	target, spanEnd := 0, 1
	if hiOK {
		target = -1
		for i, vr := range shown {
			if vr.kind != 0 || vr.lineNum < hi1 || vr.lineNum > hi2 {
				continue
			}
			if target < 0 {
				target = i
			}
			spanEnd = i + 1
		}
		if target < 0 {
			target = 0
			spanEnd = 1
			hiOK = false
		}
	} else if dot > 0 {
		target = -1
		for i, vr := range shown {
			same := vr.lineNum == dot && vr.kind != 1 && vr.kind != 5
			if target < 0 && same {
				target = i
			}
			if target >= 0 && same {
				spanEnd = i + 1
				continue
			}
			if target >= 0 {
				break
			}
		}
		if target < 0 {
			target = 0
			spanEnd = 1
		}
	}
	shown = bufferView(shown, topRows, target, spanEnd)
	// dot highlight style: subtle background for the current line
	dotBg := theme.DotBg
	rangeBg := theme.RangeBg
	for r := 0; r < topRows; r++ {
		if r >= len(shown) {
			break
		}
		vr := shown[r]
		isDot := vr.lineNum == dot && dot > 0 && vr.kind != 1 && vr.kind != 5
		inRange := hiOK && vr.kind == 0 && vr.lineNum >= hi1 && vr.lineNum <= hi2
		numSt := tcell.StyleDefault.Foreground(theme.NumFg).Background(theme.Bg)
		var bodySt tcell.Style
		switch vr.kind {
		case 1:
			bodySt = tcell.StyleDefault.Foreground(theme.DelFg)
		case 2:
			bodySt = tcell.StyleDefault.Foreground(theme.AddFg)
		case 3:
			bodySt = tcell.StyleDefault.Foreground(theme.ModFg)
		case 4:
			bodySt = tcell.StyleDefault.Foreground(theme.MoveFg).Bold(true)
		case 5:
			bodySt = tcell.StyleDefault.Foreground(theme.GapFg)
		default:
			bodySt = tcell.StyleDefault.Foreground(theme.Fg)
		}
		bodySt = bodySt.Background(theme.Bg)
		if isDot {
			numSt = numSt.Background(dotBg)
			bodySt = bodySt.Background(dotBg)
		} else if inRange {
			numSt = numSt.Background(rangeBg)
			bodySt = bodySt.Background(rangeBg)
		}
		gutter := bufferGutter(textCol, view.shown.ShowNumbers, vr.lineNum, vr.kind, vr.cont)
		// Style only what this row shows. A wrapped piece already fits;
		// an unwrapped line is clipped to the screen so a huge line
		// does not get styled end to end.
		visText := vr.piece
		avail := w - len([]rune(gutter))
		if avail < 0 {
			avail = 0
		}
		if rr := []rune(visText); len(rr) > avail {
			visText = string(rr[:avail])
		}
		// build per-cell styles in rune space: LineStyles indexes by rune,
		// so mixing byte offsets with multibyte text misaligns (and panics).
		rrunes := []rune(gutter)
		gutterR := len(rrunes)
		// A same-line substitute stores its own red/green styles on a
		// kind-0 row. Those win over a fresh syntax pass, which would
		// paint the whole row in the default color.
		var bodyStyles []tcell.Style
		var diffStyles []tcell.Style
		if vr.styles != nil {
			a := vr.start
			b := a + len([]rune(visText))
			if a < 0 {
				a = 0
			}
			if a > len(vr.styles) {
				a = len(vr.styles)
			}
			if b > len(vr.styles) {
				b = len(vr.styles)
			}
			if a < b {
				diffStyles = vr.styles[a:b]
			}
		} else if vr.kind == 0 {
			bodyStyles = LineStyles(visText, syn, bodySt)
		}
		rrunes = append(rrunes, []rune(visText)...)
		styles := make([]tcell.Style, len(rrunes))
		for i := range styles {
			st := bodySt
			if i < gutterR {
				st = numSt
				if i == gutterR-2 && vr.kind >= 1 && vr.kind <= 4 && !vr.cont {
					st = bodySt
				}
			} else if diffStyles != nil && i-gutterR >= 0 && i-gutterR < len(diffStyles) {
				st = diffStyles[i-gutterR]
				if isDot {
					st = st.Background(dotBg)
				} else if inRange {
					st = st.Background(rangeBg)
				}
			} else if i-gutterR < len(bodyStyles) {
				st = bodyStyles[i-gutterR]
			}
			styles[i] = withThemeBg(st)
		}
		drawStyledLine(s, 0, r, w, string(rrunes), styles, bodySt, true)
		// The rest of the row is not part of the text. Paint it with the
		// same background so a space between words matches the letters.
		rowBg := theme.Bg
		if isDot {
			rowBg = dotBg
		} else if inRange {
			rowBg = rangeBg
		}
		fill := tcell.StyleDefault.Foreground(theme.Fg).Background(rowBg)
		for x := len(rrunes); x < w; x++ {
			s.SetContent(x, r, ' ', nil, fill)
		}
	}
	if len(rows) == 0 && topRows > 0 {
		// empty buffer
	}

	status := fmt.Sprintf(" %s%s | %d lines, %d words, %d chars | cmd %d/%d",
		view.shown.Filename, modMark(u.list.modified(view.shown.Lines)), preview.NumLines(), preview.WordCount(),
		preview.CharCount(), u.list.Cursor, len(u.list.Nodes))
	// The command under the cursor carries its own note. A live error
	// already replaces the status. A skipped w has no Msg, so the note
	// does, and the bar turns red. The line keeps a short copy.
	note := u.commandNote(u.list.Cursor, view.previewErr)
	skipStatus := note != "" && view.shown.Msg == "" && !(view.differ && view.previewErr != "")
	switch {
	case view.differ && view.previewErr != "":
		status = " " + view.previewErr
	case view.shown.Msg != "":
		status = " " + view.shown.Msg
	case skipStatus:
		status = " " + note
	}
	if u.themeErr != "" && view.shown.Msg == "" && view.previewErr == "" {
		status = " " + u.themeErr
	}
	statusSt := tcell.StyleDefault.Background(theme.StatusBg).Foreground(theme.StatusFg)
	red := (view.differ && view.previewErr != "") ||
		(view.shown.StickyErr != "" && strings.TrimSpace(status) == view.shown.StickyErr) ||
		(!view.differ && view.nodeErr != "") ||
		skipStatus ||
		(u.themeErr != "" && strings.TrimSpace(status) == u.themeErr)
	if red {
		statusSt = tcell.StyleDefault.Background(theme.ErrBg).Foreground(theme.ErrFg).Bold(true)
	}
	if r := []rune(status); len(r) > w {
		status = string(r[:w])
	}
	for x := 0; x < w; x++ {
		r, _, _ := statusSt.Decompose()
		_ = r
		s.SetContent(x, statusRow, ' ', nil, statusSt)
	}
	drawText(s, 0, statusRow, w, status, statusSt)

	// command pane; drawCmdPane sets u.cursorRow/u.cursorCol to the edit
	// position when the edit line is on screen.
	u.cursorRow = -1
	u.cursorCol = textCol + u.editCol
	u.drawCmdPane(statusRow+1, h-statusRow-1, w, textCol, view.previewErr)

	// editing cursor lives in the command pane
	if u.cursorRow < 0 {
		u.cursorRow = statusRow + 1
	}
	s.ShowCursor(u.cursorCol, u.cursorRow)

	s.Show()
}

func modMark(m bool) string {
	if m {
		return " [modified]"
	}
	return ""
}

const minCmdRows = 3

func cmdPaneHeight(total int) int {
	ph := total / 5
	if ph < minCmdRows {
		ph = minCmdRows
	}
	if ph > 12 {
		ph = 12
	}
	return ph
}

// commandNote is the text for command i's first line.
// The fresh line reports only a live preview error: a w typed there
// will run on Enter, so it is not "not written". A real error wins
// over the skip warning. An edit that has not been performed warns
// about the text on screen, not the stored command.
func (u *UI) commandNote(i int, previewErr string) string {
	if i >= len(u.list.Nodes) {
		return previewErr
	}
	n := &u.list.Nodes[i]
	if i == u.list.Cursor && u.currentEdit() != n.Text {
		if previewErr != "" {
			return previewErr
		}
		line := ""
		if len(u.editLines) > 0 {
			line = u.editLines[0]
		}
		return skipNote(cmdLetter(line))
	}
	return nodeNote(n)
}

// nodeNote is the stored command's error, or the skip warning when
// this text's effects were not performed.
func nodeNote(n *Node) string {
	if n.Err != "" {
		return n.Err
	}
	if n.Ran {
		return ""
	}
	return skipNote(cmdLetter(n.Text))
}

// drawCmdPane renders the command history with the editing cursor line.
// textCol is the column where the command text starts, shared with the buffer.
// previewErr is the live error for the line under the cursor.
func (u *UI) drawCmdPane(top, height, width, textCol int, previewErr string) {
	s := u.screen
	nodes := u.list.Nodes
	cursor := u.list.Cursor
	// Build display rows: each history command is one or more lines; the
	// current edit occupies its position. note is the first logical line only.
	type prow struct {
		prefix  string
		content string
		current bool
		body    bool
		note    string
	}
	var rows []prow
	// editing cursor row (set while building the current command's rows)
	editCursorRow := -1
	for i := 0; i <= len(nodes); i++ {
		if i < len(nodes) && nodes[i].Hidden && i != cursor {
			continue
		}
		if i == cursor {
			// the command being edited (or the prompt) renders at its position
			if u.appendMode && u.appendIdx == cursor-1 && cursor-1 < len(nodes) {
				// collecting: stored body (minus first line) shown above,
				// the first line comes as part of the open command
				bodyLines := strings.Split(nodes[cursor-1].Text, "\n")[1:]
				for _, l := range bodyLines {
					rows = append(rows, prow{
						prefix:  cmdGutter(textCol, cmdPrefix(l, true)),
						content: l,
						current: true,
						body:    true,
					})
				}
			}
			for j, l := range u.editLines {
				body := j > 0 || u.appendMode
				note := ""
				// The in-progress script line is body text. Its warning
				// belongs on the stored command's first line.
				if j == 0 && !u.appendMode {
					note = u.commandNote(i, previewErr)
				}
				rows = append(rows, prow{
					prefix:  cmdGutter(textCol, cmdPrefix(l, body)),
					content: l,
					current: true,
					body:    body,
					note:    note,
				})
				if j == u.editRow {
					editCursorRow = len(rows) - 1
				}
			}
			continue
		}
		if i == len(nodes) {
			break
		}
		c := nodes[i]
		if u.appendMode && i == u.appendIdx {
			// the collecting command's body is rendered by the append block
			// above; only show its first line here.
			lines := strings.Split(c.Text, "\n")
			rows = append(rows, prow{
				prefix:  cmdGutter(textCol, cmdPrefix(lines[0], false)),
				content: lines[0],
				note:    nodeNote(&c),
			})
			continue
		}
		for j, l := range strings.Split(c.Text, "\n") {
			note := ""
			if j == 0 {
				note = nodeNote(&c)
			}
			rows = append(rows, prow{
				prefix:  cmdGutter(textCol, cmdPrefix(l, j > 0)),
				content: l,
				body:    j > 0,
				note:    note,
			})
		}
	}
	if wordWrap && width > 0 {
		var expanded []prow
		newCursor := -1
		for i, pr := range rows {
			lines := displayLines(pr.prefix, pr.content, width)
			row, col, extra := caretCell(pr.prefix, pr.content, width, u.editCol)
			if i == editCursorRow {
				if extra {
					lines = append(lines, strings.Repeat(" ", len([]rune(pr.prefix))))
				}
				newCursor = len(expanded) + row
				u.cursorCol = col
			}
			for k, ln := range lines {
				// displayLines already joined the gutter and the text,
				// with a blank gutter on continuation rows. The note
				// stays on the first visual row and is painted over it,
				// so a wrap does not treat the note as command text.
				note := ""
				if k == 0 {
					note = pr.note
				}
				expanded = append(expanded, prow{content: ln, current: pr.current, body: pr.body, note: note})
			}
		}
		rows = expanded
		editCursorRow = newCursor
	}
	// scroll so the caret row is visible
	focus := editCursorRow
	if focus < 0 {
		focus = 0
		for i := range rows {
			if rows[i].current {
				focus = i
			}
		}
	}
	viewTop := focus - height + 1
	if viewTop < 0 {
		viewTop = 0
	}
	// locate the editing cursor: the line being typed into (tracked above)
	if editCursorRow >= 0 {
		if row := top + (editCursorRow - viewTop); row >= top && row < top+height {
			u.cursorRow = row
		}
		if !wordWrap {
			u.cursorCol = textCol + u.editCol
		}
	}

	blank := tcell.StyleDefault.Background(theme.Bg).Foreground(theme.Fg)
	for r := 0; r < height; r++ {
		idx := viewTop + r
		if idx >= len(rows) {
			for x := 0; x < width; x++ {
				s.SetContent(x, top+r, ' ', nil, blank)
			}
			continue
		}
		pr := rows[idx]
		st := tcell.StyleDefault
		if pr.current {
			if pr.body {
				st = st.Foreground(theme.HistCur)
			} else {
				st = st.Foreground(theme.HistCur).Bold(true)
			}
		} else if pr.body {
			st = st.Foreground(theme.HistBody)
		} else {
			st = st.Foreground(theme.HistHint)
		}
		st = st.Background(theme.Bg)
		line := pr.prefix + pr.content
		drawText(s, 0, top+r, width, line, st)
		if start, shown, ok := fitNote(width, len([]rune(line)), pr.note); ok {
			drawText(s, start, top+r, width, shown, tcell.StyleDefault.Foreground(theme.DelFg).Background(theme.Bg))
		}
		for x := len([]rune(line)); x < width; x++ {
			if start, _, ok := fitNote(width, len([]rune(line)), pr.note); ok && x >= start {
				continue
			}
			s.SetContent(x, top+r, ' ', nil, st)
		}
	}
}

// drawStyledLine draws text; if styles is nil, use fallback style for all.
func drawStyledLine(s tcell.Screen, x, y, maxw int, text string, styles []tcell.Style, fallback tcell.Style, isNormal bool) {
	runes := []rune(text)
	for i, r := range runes {
		if x+i >= maxw {
			break
		}
		st := fallback
		if isNormal && styles != nil {
			// styles are indexed by rune of the original text; adjust for prefix
			off := len(runes) - len(styles)
			if i-off >= 0 && i-off < len(styles) {
				st = styles[i-off]
			}
		}
		s.SetContent(x+i, y, r, nil, st)
	}
}

func drawText(s tcell.Screen, x, y, maxw int, text string, st tcell.Style) {
	for i, r := range []rune(text) {
		if x+i >= maxw {
			break
		}
		s.SetContent(x+i, y, r, nil, st)
	}
}
