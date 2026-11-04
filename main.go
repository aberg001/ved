package main

import (
	"fmt"
	"golang.org/x/sys/unix"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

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
	// append mode: after entering a/i/c, subsequent lines become the body
	// of that command until a lone "." is entered.
	appendMode bool
	appendIdx  int // index of the command collecting the body
	// editing the body of an existing a/i/c command (left collect mode via
	// up-arrow, or mid-body editing); Enter adds lines, Down exits
	editingBody bool
	// quiet: commands committed while set are marked Hidden (not shown in
	// history) — used when executing ~/.vedrc at startup
	quiet bool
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

	// Execute ~/.vedrc lines silently at startup: commands apply (settings
	// like :set nu take effect) but are marked Hidden so they never show in
	// the command history pane. Errors are reported on the status line and
	// don't stop the session.
	if home, err := os.UserHomeDir(); err == nil {
		if data, err := os.ReadFile(filepath.Join(home, ".vedrc")); err == nil {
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

	screen.SetStyle(tcell.StyleDefault.Background(tcell.ColorDefault).Foreground(tcell.ColorDefault))

	for !ui.quit {
		ui.draw()
		ev := screen.PollEvent()
		switch ev := ev.(type) {
		case *tcell.EventResize:
			screen.Sync()
		case *tcell.EventKey:
			if ev.Key() == tcell.KeyCtrlZ {
				// Restore the terminal, then reset SIGTSTP to its default
				// disposition before raising it, so the kernel actually stops
				// us. If the disposition is left caught/ignored the process
				// keeps running and the parent shell waits forever.
				vedlog("ctrl-z: suspending")
				screen.Fini()
				vedlog("ctrl-z: screen fini done")
				// Hand the terminal's foreground process group back to the
				// shell before stopping. Normally the shell does this itself
				// when it notices the job stopped, but zsh can fail to notice
				// a self-raised SIGTSTP, leaving the tty with a stopped pgrp
				// and the shell blocked forever.
				if err := tcsetpgrpTo(int(os.Stdin.Fd()), os.Getppid()); err != nil {
					vedlog(fmt.Sprintf("ctrl-z: tcsetpgrp to shell failed: %v", err))
				} else {
					vedlog("ctrl-z: tty handed back to shell pgrp")
				}
				signal.Reset(syscall.SIGTSTP)
				vedlog("ctrl-z: SIGTSTP reset to default, raising now")
				syscall.Kill(syscall.Getpid(), syscall.SIGTSTP)
				vedlog("ctrl-z: returned from kill (should only happen if stop unsupported or SIGCONT resumed)")
				// On a real OS, execution stops inside Kill and resumes here
				// after SIGCONT. If stopping is unsupported (sandboxes),
				// Kill returns immediately and we just repaint.
				// Reclaim the terminal foreground pgrp now that we're resumed.
				if err := tcsetpgrpTo(int(os.Stdin.Fd()), unix.Getpgrp()); err != nil {
					vedlog(fmt.Sprintf("resume: tcsetpgrp to self failed: %v", err))
				} else {
					vedlog("resume: tty reclaimed")
				}
				screen.Init()
				screen.Clear()
				screen.Sync() // full repaint after resume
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
		} else if u.appendMode {
			// moving up out of the append edit: fold the in-progress line into
			// the collecting command so un-committed typing is not lost
			if text := u.currentEdit(); strings.TrimSpace(text) != "" {
				u.list.Nodes[u.appendIdx].Text += "\n" + text
			}
			u.appendMode = false
			u.historyUp()
			u.editingBody = true
			u.editRow = len(u.editLines) - 1
			if u.editRow < 0 {
				u.editRow = 0
			}
			u.editCol = len([]rune(u.editLines[u.editRow]))
		} else {
			if u.list.Cursor < len(u.list.Nodes) {
				u.commitEditOnLeave(u.list.Cursor)
				u.editingBody = false
			}
			u.historyUp()
		}
	case tcell.KeyCtrlN, tcell.KeyDown:
		if u.editRow < len(u.editLines)-1 {
			// still inside this command; keep editingBody
			u.editRow++
			u.editCol = len([]rune(u.editLines[u.editRow]))
		} else {
			if u.list.Cursor < len(u.list.Nodes) {
				u.commitEditOnLeave(u.list.Cursor)
				u.editingBody = false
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
		if u.editingBody {
			line := u.editLines[u.editRow]
			if strings.TrimSpace(line) == "." {
				u.closeBody()
				return
			}
			// insert a line break at the cursor, like collect mode
			rr := []rune(line)
			u.editLines[u.editRow] = string(rr[:u.editCol])
			next := string(rr[u.editCol:])
			u.editLines = append(u.editLines[:u.editRow+1],
				append([]string{next}, u.editLines[u.editRow+1:]...)...)
			u.editRow++
			u.editCol = len([]rune(next))
			return
		}
		u.commit()
	}
}

// closeBody drops the lone "." and either performs an open node or
// edits an already-performed body command. It does not splice a blank.
func (u *UI) closeBody() {
	if u.editRow > 0 {
		u.editLines = u.editLines[:u.editRow]
	} else if len(u.editLines) > 0 {
		u.editLines = u.editLines[1:]
	}
	if len(u.editLines) == 0 {
		u.editLines = []string{""}
	}
	i := u.list.Cursor
	if i < 0 || i >= len(u.list.Nodes) {
		u.editingBody = false
		return
	}
	text := u.currentEdit()
	if u.list.Nodes[i].Open {
		u.list.Nodes[i].Text = text
		quit := u.list.finishOpen(i)
		u.appendMode = false
		u.editingBody = false
		u.list.Cursor = len(u.list.Nodes)
		u.resetEdit()
		u.list.afterMove(true)
		u.quit = quit
		return
	}
	u.list.editNode(i, text)
	u.editingBody = false
	u.loadCurrent()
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
		u.editingBody = l.Nodes[l.Cursor].Open || cmdTakesBody(u.editLines[0])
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
	text := u.currentEdit()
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
			quit := u.list.finishOpen(u.appendIdx)
			u.appendMode = false
			u.editingBody = false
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
		if cmdTakesBody(text) {
			// A finished node turning into a body is an edit, not a first commit.
			u.list.markStale(u.list.Cursor, text)
			u.editingBody = true
			return
		}
		u.list.markStale(u.list.Cursor, text)
		u.list.spliceBlank(u.list.Cursor)
		u.editingBody = false
		u.resetEdit()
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
	u.editingBody = false
	u.appendIdx = 0
	u.resetEdit()
	u.list.afterMove(true)
}

// paneView is the buffer on screen and the parent it is diffed against.
type paneView struct {
	shown      EditState
	parent     EditState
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
		return paneView{shown: next, parent: parent, previewErr: verr, differ: differ}
	}

	if l.Cursor >= len(l.Nodes) {
		if strings.TrimSpace(edit) == "" || strings.TrimSpace(edit) == "." {
			shown, parent := l.emptyPromptPair()
			return paneView{shown: shown, parent: parent}
		}
		tip := l.tipState()
		next, _, err := Apply(tip, edit)
		verr := ""
		if err != nil {
			verr = err.Error()
		}
		return paneView{shown: next, parent: tip, previewErr: verr, differ: true}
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
		return paneView{shown: next, parent: parent, previewErr: verr, differ: differ}
	}
	l.materialize(i)
	shown := cloneState(l.Root)
	if l.Nodes[i].State != nil {
		shown = cloneState(*l.Nodes[i].State)
	}
	return paneView{shown: shown, parent: parent, nodeErr: l.Nodes[i].Err}
}

// rline is one rendered row in the top pane.
type rline struct {
	text    string
	kind    int // 0 normal, 1 old(red), 2 new(green), 3 moved-from, 4 moved-to
	styles  []tcell.Style
	lineNum int // 1-based line number in preview buffer for normal lines
	oldIdx  int // 0-based index into base buffer for old lines
}

// editIsSub reports whether the pending command is a substitute (s), so the
// diff can be rendered characterwise: changed chars highlighted, common
// parts left plain.
func (u *UI) editIsSub() bool {
	e := u.currentEdit()
	if u.appendMode && u.appendIdx < len(u.list.Nodes) {
		e = u.list.Nodes[u.appendIdx].Text + "\n" + e
	}
	if strings.TrimSpace(e) == "" && u.list.Cursor == len(u.list.Nodes) && len(u.list.Nodes) > 0 {
		e = u.list.Nodes[len(u.list.Nodes)-1].Text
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

func (u *UI) draw() {
	s := u.screen
	w, h := s.Size()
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
	var rows []rline
	syn := u.syn.For(view.shown.Filename)
	changes := DiffLine(base.Lines, preview.Lines)
	ci := 0
	oi, ni := 0, 0
	for oi < len(base.Lines) || ni < len(preview.Lines) {
		if ci < len(changes) && oi >= changes[ci].OldStart && ni >= changes[ci].NewStart {
			ch := changes[ci]
			for i := ch.OldStart; i < ch.OldEnd; i++ {
				// deleted lines keep their pre-edit line numbers
				rows = append(rows, rline{text: base.Lines[i], kind: 1, oldIdx: i, lineNum: i + 1})
			}
			for i := ch.NewStart; i < ch.NewEnd; i++ {
				rows = append(rows, rline{text: preview.Lines[i], kind: 2, lineNum: i + 1})
			}
			// characterwise diff for substitute commands: one old line replaced
			// by one new line gets per-character highlighting instead of two
			// fully colored rows
			if ch.OldEnd-ch.OldStart == 1 && ch.NewEnd-ch.NewStart == 1 && u.editIsSub() {
				delSt := tcell.StyleDefault.Foreground(tcell.ColorRed)
				addSt := tcell.StyleDefault.Foreground(tcell.ColorGreen)
				rows[len(rows)-2].styles, rows[len(rows)-1].styles = charDiffPair(
					base.Lines[ch.OldStart], preview.Lines[ch.NewStart], syn, delSt, addSt,
					tcell.StyleDefault.Foreground(tcell.ColorDefault))
			}
			oi, ni = ch.OldEnd, ch.NewEnd
			ci++
			continue
		}
		if ni < len(preview.Lines) {
			rows = append(rows, rline{text: preview.Lines[ni], kind: 0, lineNum: ni + 1})
			oi++
			ni++
		}
	}
	// If the current command was an m/t, recolor what actually moved/copied
	// instead of showing the generic (often misleading) delete/insert pair.
	if len(changes) > 0 {
		overlayMove(rows, view.shown.Move)
	}
	numW := 0
	if view.shown.ShowNumbers {
		maxNum := 1
		for _, rl := range rows {
			if rl.lineNum > maxNum {
				maxNum = rl.lineNum
			}
		}
		numW = len(fmt.Sprint(maxNum)) + 2 // gutter width: number + two spaces
	}
	// shownLine is one visual row. A wrapped logical line is several of these.
	type shownLine struct {
		rline
		piece string
		start int
		cont  bool
	}
	var shown []shownLine
	for _, rl := range rows {
		prefixRunes := 0
		switch rl.kind {
		case 1, 2, 3, 4:
			prefixRunes = 2
		}
		cw := w - numW - prefixRunes
		parts := []wrapPiece{{Text: rl.text, Start: 0}}
		if wordWrap {
			if cw < 1 {
				cw = 1
			}
			parts = wrapLine(rl.text, cw)
		}
		for i, p := range parts {
			shown = append(shown, shownLine{rline: rl, piece: p.Text, start: p.Start, cont: i > 0})
		}
	}
	// vertical scroll: keep the dot line, and the rest of its wrap, on screen
	target, spanEnd := 0, 1
	if dot > 0 {
		target = -1
		for i, vr := range shown {
			same := vr.lineNum == dot && vr.kind != 1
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
	viewTop := viewTopFor(len(shown), topRows, target, spanEnd)
	// dot highlight style: subtle background for the current line
	dotBg := tcell.ColorDarkSlateGray
	for r := 0; r < topRows; r++ {
		idx := viewTop + r
		if idx >= len(shown) {
			break
		}
		vr := shown[idx]
		isDot := vr.lineNum == dot && dot > 0
		numSt := tcell.StyleDefault.Foreground(tcell.ColorSteelBlue)
		var bodySt tcell.Style
		switch vr.kind {
		case 1:
			bodySt = tcell.StyleDefault.Foreground(tcell.ColorRed)
		case 2:
			bodySt = tcell.StyleDefault.Foreground(tcell.ColorGreen)
		case 3:
			bodySt = tcell.StyleDefault.Foreground(tcell.ColorYellow)
		case 4:
			bodySt = tcell.StyleDefault.Foreground(tcell.ColorTeal).Bold(true)
		default:
			bodySt = tcell.StyleDefault.Foreground(tcell.ColorDefault)
		}
		prefix := ""
		switch vr.kind {
		case 1:
			prefix = "- "
		case 2:
			prefix = "+ "
		case 3, 4:
			prefix = "↕ "
		}
		if vr.cont && prefix != "" {
			prefix = "  "
		}
		if isDot {
			numSt = numSt.Background(dotBg)
			bodySt = bodySt.Background(dotBg)
		}
		gutter := ""
		if numW > 0 {
			if vr.cont {
				gutter = strings.Repeat(" ", numW)
			} else {
				gutter = fmt.Sprintf("%*d", numW-2, vr.lineNum) + "  "
			}
		}
		// Style only what this row shows. A wrapped piece already fits;
		// an unwrapped line is clipped to the screen so a huge line
		// does not get styled end to end.
		visText := vr.piece
		avail := w - len([]rune(gutter)) - len([]rune(prefix))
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
		rrunes = append(rrunes, []rune(prefix)...)
		prefixR := len(rrunes)
		var bodyStyles []tcell.Style
		if vr.kind == 0 {
			bodyStyles = LineStyles(visText, syn, bodySt)
		}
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
		}
		rrunes = append(rrunes, []rune(visText)...)
		styles := make([]tcell.Style, len(rrunes))
		for i := range styles {
			st := bodySt
			if i < gutterR {
				st = numSt
			} else if i < prefixR {
				st = bodySt
			} else if vr.kind == 0 && i-prefixR < len(bodyStyles) {
				st = bodyStyles[i-prefixR]
			} else if diffStyles != nil && i-prefixR >= 0 && i-prefixR < len(diffStyles) {
				st = diffStyles[i-prefixR]
			}
			styles[i] = st
		}
		drawStyledLine(s, 0, r, w, string(rrunes), styles, bodySt, true)
	}
	if len(rows) == 0 && topRows > 0 {
		// empty buffer
	}

	status := fmt.Sprintf(" %s%s | %d lines, %d words, %d chars | cmd %d/%d",
		view.shown.Filename, modMark(u.list.modified(view.shown.Lines)), preview.NumLines(), preview.WordCount(),
		preview.CharCount(), u.list.Cursor, len(u.list.Nodes))
	switch {
	case view.differ && view.previewErr != "":
		status = " " + view.previewErr
	case view.shown.Msg != "":
		status = " " + view.shown.Msg
	}
	statusSt := tcell.StyleDefault.Background(tcell.ColorDarkBlue).Foreground(tcell.ColorWhite)
	red := (view.differ && view.previewErr != "") ||
		(view.shown.StickyErr != "" && strings.TrimSpace(status) == view.shown.StickyErr) ||
		(!view.differ && view.nodeErr != "")
	if red {
		statusSt = tcell.StyleDefault.Background(tcell.ColorDarkRed).Foreground(tcell.ColorWhite).Bold(true)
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
	u.cursorCol = 4 + u.editCol
	u.drawCmdPane(statusRow+1, h-statusRow-1, w)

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

// drawCmdPane renders the command history with the editing cursor line.
func (u *UI) drawCmdPane(top, height, width int) {
	s := u.screen
	nodes := u.list.Nodes
	cursor := u.list.Cursor
	// Build display rows: each history command is one or more lines; the
	// current edit occupies its position.
	type prow struct {
		text    string
		current bool
		body    bool
	}
	var rows []prow
	// editing cursor row (set while building the current command's rows)
	editCursorRow := -1
	num := 0 // visible command number (hidden rc commands don't count)
	for i := 0; i <= len(nodes); i++ {
		if i < len(nodes) && nodes[i].Hidden && i != cursor {
			continue
		}
		if i < len(nodes) {
			num++
		}
		if i == cursor {
			// the command being edited (or the prompt) renders at its position
			if u.appendMode && u.appendIdx == cursor-1 && cursor-1 < len(nodes) {
				// collecting: stored body (minus first line) shown above,
				// the first line comes as part of editLines[0]
				bodyLines := strings.Split(nodes[cursor-1].Text, "\n")[1:]
				for _, l := range bodyLines {
					rows = append(rows, prow{text: "  > " + l, current: true, body: true})
				}
			}
			for j, l := range u.editLines {
				n := num
				if i == len(nodes) {
					n = num + 1 // prompt shows the next command's number
				}
				p := fmt.Sprintf("%3d ", n)
				isBody := j > 0
				if u.appendMode || u.editingBody || isBody {
					p = "  > "
				}
				rows = append(rows, prow{text: p + l, current: true, body: isBody})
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
			// below; only show its first line here.
			lines := strings.Split(c.Text, "\n")
			rows = append(rows, prow{text: fmt.Sprintf("%3d ", num) + lines[0], current: false})
			continue
		}
		prompt := fmt.Sprintf("%3d ", num)
		for j, l := range strings.Split(c.Text, "\n") {
			p := prompt
			if j > 0 {
				p = "  > "
			}
			rows = append(rows, prow{text: p + l, current: false, body: j > 0})
		}
	}
	if wordWrap && width > 0 {
		var expanded []prow
		newCursor := -1
		for i, pr := range rows {
			rr := []rune(pr.text)
			prefix, content := pr.text, ""
			if len(rr) >= 4 {
				prefix, content = string(rr[:4]), string(rr[4:])
			}
			lines := displayLines(prefix, content, width)
			row, col, extra := caretCell(prefix, content, width, u.editCol)
			if i == editCursorRow {
				if extra {
					lines = append(lines, strings.Repeat(" ", len([]rune(prefix))))
				}
				newCursor = len(expanded) + row
				u.cursorCol = col
			}
			for _, ln := range lines {
				expanded = append(expanded, prow{text: ln, current: pr.current, body: pr.body})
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
			u.cursorCol = 4 + u.editCol
		}
	}

	for r := 0; r < height; r++ {
		idx := viewTop + r
		if idx >= len(rows) {
			break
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
		drawText(s, 0, top+r, width, pr.text, st)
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
