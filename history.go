package main

import "fmt"

// retainEvery is how often a node keeps its state when nothing else
// exempts it. It matches the old snapshot interval.
const retainEvery = 16

// MoveInfo is the block an m or t command moved or copied.
// L1 and L2 are the 1-based source range in the pre-command buffer.
// Dest is the line the block was inserted after, in those same coordinates.
type MoveInfo struct {
	L1, L2 int
	Dest   int
	Copy   bool
}

// EditState is the buffer, dot, and marks one command produces.
// Apply returns a new value and does not touch the filesystem.
type EditState struct {
	Lines       []string
	Dot         int
	Marks       map[byte]int
	LastRegex   string
	Filename    string
	HMode       bool
	ShowNumbers bool
	StickyErr   string
	Msg         string
	Move        *MoveInfo
}

// QuitClass separates a warning quit from a forced quit and from wq.
type QuitClass int

const (
	QuitNone QuitClass = iota
	QuitWarn
	QuitForce
	QuitAfterWrite
)

// EffectKind is a file or shell action Apply refused to perform.
type EffectKind int

const (
	EffectWrite EffectKind = iota
	EffectAppend
	EffectRead
	EffectShell
	EffectFilter
	EffectQuit
)

// Effect is one side effect. Lines on a write is the pure slice at the
// moment that write was recorded, with no earlier read spliced in.
// At on a read is the gap before lines[At] in that pure slice.
// A filter snapshots the whole buffer in Lines and carries the name,
// arguments, dot, and address range the program will see.
type Effect struct {
	Kind     EffectKind
	Path     string
	Shell    string
	Quit     QuitClass
	Lines    []string
	At       int
	Replace  bool
	Name     string
	Args     []string
	Dot      int
	Start    int
	End      int
	HasRange bool
}

// Node is one command and, when retained, the state it produced.
// A node is pruned when State == nil && !Stale && !Open.
// Text and ShellOut are never dropped. Pin and Open keep State.
type Node struct {
	Text     string
	Hidden   bool
	Open     bool
	Err      string
	ShellOut string
	State    *EditState
	Stale    bool
	Pin      bool
	// Ran is true after this text's effects have been performed.
	// History edits clear it. A side-effect command with Ran false
	// did not write, read, or run.
	Ran bool
}

// StateList is the sentinel root plus the command nodes.
// Cursor == len(Nodes) is the fresh line.
type StateList struct {
	Root       EditState
	Nodes      []Node
	Cursor     int
	Saved      []string
	WarnedQuit bool
}

// NewList loads a file's lines as the root. Dot starts at the last line,
// or 0 when the buffer is empty. Saved matches those lines.
func NewList(filename string, lines []string) *StateList {
	cp := append([]string(nil), lines...)
	return &StateList{
		Root: EditState{
			Lines:    cp,
			Dot:      len(cp),
			Marks:    map[byte]int{},
			Filename: filename,
		},
		Saved: append([]string(nil), cp...),
	}
}

func statePtr(st EditState) *EditState {
	c := cloneState(st)
	return &c
}

// parentState is the state a command at index i is applied to.
func (l *StateList) parentState(i int) EditState {
	if i <= 0 {
		return cloneState(l.Root)
	}
	return l.nodeState(i - 1)
}

// nodeState is the stored state of node i, or a preview when the node is open.
func (l *StateList) nodeState(i int) EditState {
	if i < 0 || i >= len(l.Nodes) {
		return cloneState(l.Root)
	}
	n := &l.Nodes[i]
	if n.Open {
		return l.openPreview(i)
	}
	l.materialize(i)
	if n.State == nil {
		return l.openPreview(i)
	}
	return cloneState(*n.State)
}

// tipState is the state the fresh line is applied to.
func (l *StateList) tipState() EditState {
	if len(l.Nodes) == 0 {
		return cloneState(l.Root)
	}
	return l.nodeState(len(l.Nodes) - 1)
}

// emptyPromptPair is the tip and the state it was applied to.
// Prune keeps that parent while the fresh line is empty. The buffer
// pane does not draw the pair: an empty line is shown with no diff.
func (l *StateList) emptyPromptPair() (shown, parent EditState) {
	if len(l.Nodes) == 0 {
		return cloneState(l.Root), cloneState(l.Root)
	}
	shown = l.tipState()
	if len(l.Nodes) == 1 {
		return shown, cloneState(l.Root)
	}
	return shown, l.parentState(len(l.Nodes) - 1)
}

func (l *StateList) openPreview(i int) EditState {
	parent := cloneState(l.Root)
	if i > 0 {
		parent = l.parentState(i)
	}
	next, _, _ := Apply(parent, l.Nodes[i].Text)
	return next
}

// materialize stores a state on a stale or pruned node.
// An open node is left alone. Effects are discarded.
// Only the landing node is stored.
func (l *StateList) materialize(i int) {
	if i < 0 || i >= len(l.Nodes) {
		return
	}
	n := &l.Nodes[i]
	if n.Open || (n.State != nil && !n.Stale) {
		vedlog(fmt.Sprintf("materialize: i=%d retained=%t open=%t gap=0", i, n.State != nil && !n.Stale, n.Open))
		return
	}
	pruned := !n.Stale
	prev := cloneState(l.Root)
	start := 0
	for j := i - 1; j >= 0; j-- {
		a := &l.Nodes[j]
		if a.Open {
			continue
		}
		if a.State != nil && !a.Stale {
			prev = cloneState(*a.State)
			start = j + 1
			break
		}
	}
	gap := i - start + 1
	vedlog(fmt.Sprintf("materialize: i=%d retained=false gap=%d", i, gap))
	if pruned && gap > retainEvery {
		vedlog(fmt.Sprintf("materialize: i=%d gap %d exceeds %d on a non-stale node", i, gap, retainEvery))
	}
	st := prev
	var err error
	for j := start; j <= i; j++ {
		base := st
		var e error
		st, _, e = Apply(st, l.Nodes[j].Text)
		if j != i {
			continue
		}
		err = e
		switch outerCmd(base, l.Nodes[j].Text) {
		case '!':
			if l.Nodes[j].ShellOut != "" {
				st.Msg = l.Nodes[j].ShellOut
			} else {
				st.Msg = "not re-run"
			}
		case 'r', 'e', 'E':
			st.Msg = "not re-read"
		}
	}
	if err != nil {
		l.Nodes[i].Err = err.Error()
	} else {
		l.Nodes[i].Err = ""
	}
	l.Nodes[i].State = statePtr(st)
	l.Nodes[i].Stale = false
}

// editNode replaces a committed command and applies it, discarding effects.
// Descendants are left stale. An unchanged text leaves the suffix alone.
func (l *StateList) editNode(i int, text string) {
	if i < 0 || i >= len(l.Nodes) {
		return
	}
	if l.Nodes[i].Text == text && !l.Nodes[i].Stale && l.Nodes[i].State != nil {
		return
	}
	l.forgetQuitWarning()
	l.markStale(i, text)
	l.materialize(i)
}

// markStale drops stored state from i to the end and sets the text at i.
func (l *StateList) markStale(i int, text string) {
	l.Nodes[i].Text = text
	l.Nodes[i].Open = false
	for j := i; j < len(l.Nodes); j++ {
		l.Nodes[j].Stale = true
		l.Nodes[j].State = nil
		l.Nodes[j].Pin = false
		l.Nodes[j].ShellOut = ""
		l.Nodes[j].Ran = false
	}
}

// spliceBlank inserts an empty node after i and moves the cursor onto it.
func (l *StateList) spliceBlank(i int) {
	rest := append([]Node(nil), l.Nodes[i+1:]...)
	l.Nodes = append(l.Nodes[:i+1], append([]Node{{Stale: true}}, rest...)...)
	l.Cursor = i + 1
}

// insertStale inserts a command at i and puts the cursor on it.
// The new node and every node after it drop stored state. Effects do not run:
// this is an edit of history, not a new tail commit.
func (l *StateList) insertStale(i int, text string) {
	if i < 0 {
		i = 0
	}
	if i > len(l.Nodes) {
		i = len(l.Nodes)
	}
	l.Nodes = append(l.Nodes, Node{})
	copy(l.Nodes[i+1:], l.Nodes[i:])
	l.Nodes[i] = Node{Text: text, Stale: true}
	l.forgetQuitWarning()
	for j := i; j < len(l.Nodes); j++ {
		l.Nodes[j].Stale = true
		l.Nodes[j].State = nil
		l.Nodes[j].Pin = false
		l.Nodes[j].ShellOut = ""
		l.Nodes[j].Ran = false
	}
	l.Cursor = i
}

// prune drops State on every node outside the exempt set.
// emptyPrompt is true when the cursor is the fresh line and the edit
// buffer is empty, which is the case that keeps Nodes[len-2].
// Text, Hidden, ShellOut, Pin, and Open are left in place.
func (l *StateList) prune(emptyPrompt bool) {
	n := len(l.Nodes)
	if n == 0 {
		return
	}
	keep := make([]bool, n)
	keep[n-1] = true
	if l.Cursor < n {
		keep[l.Cursor] = true
		if l.Cursor > 0 {
			keep[l.Cursor-1] = true
		}
		if l.Cursor+1 < n {
			keep[l.Cursor+1] = true
		}
	} else if emptyPrompt && n >= 2 {
		keep[n-2] = true
	}
	for i := range l.Nodes {
		if l.Nodes[i].Pin || l.Nodes[i].Open || i%retainEvery == 0 {
			keep[i] = true
		}
		if !keep[i] {
			l.Nodes[i].State = nil
		}
	}
}

// afterMove materializes the shown node and the diff parent, then prunes.
// Call it after the cursor has moved, or after a tail commit once the
// edit buffer is empty. emptyPrompt matches prune.
func (l *StateList) afterMove(emptyPrompt bool) {
	n := len(l.Nodes)
	if l.Cursor < n {
		l.materialize(l.Cursor)
		if l.Cursor > 0 {
			l.materialize(l.Cursor - 1)
		}
		l.prune(false)
		return
	}
	if n > 0 {
		l.materialize(n - 1)
	}
	if emptyPrompt && n > 1 {
		l.materialize(n - 2)
	}
	l.prune(emptyPrompt)
}

// undo drops the last visible command and anything after it.
// It returns false when there is nothing to drop.
func (l *StateList) undo() bool {
	cut := -1
	for i := len(l.Nodes) - 1; i >= 0; i-- {
		if !l.Nodes[i].Hidden {
			cut = i
			break
		}
	}
	if cut < 0 {
		return false
	}
	l.forgetQuitWarning()
	l.Nodes = l.Nodes[:cut]
	l.Cursor = len(l.Nodes)
	return true
}

// commitTail applies text to the tip, performs effects, and appends the node.
// The returned bool is true when the editor should exit.
func (l *StateList) commitTail(text string, hidden bool) bool {
	node, quit := l.runTail(l.tipState(), text)
	node.Hidden = hidden
	l.Nodes = append(l.Nodes, node)
	l.Cursor = len(l.Nodes)
	return quit
}

// finishOpen performs an open node once and stores that state.
// Later nodes are marked stale because this is the first real result.
func (l *StateList) finishOpen(i int) bool {
	if i < 0 || i >= len(l.Nodes) {
		return false
	}
	hidden := l.Nodes[i].Hidden
	node, quit := l.runTail(l.parentState(i), l.Nodes[i].Text)
	node.Hidden = hidden
	l.Nodes[i] = node
	for j := i + 1; j < len(l.Nodes); j++ {
		l.Nodes[j].Stale = true
		l.Nodes[j].State = nil
		l.Nodes[j].Pin = false
		l.Nodes[j].ShellOut = ""
		l.Nodes[j].Ran = false
	}
	return quit
}

func (l *StateList) runTail(parent EditState, text string) (Node, bool) {
	// A second q quits. Any other command makes the next q warn again.
	if cmdLetter(text) != 'q' {
		l.forgetQuitWarning()
	}
	node := Node{Text: text}
	next, effects, err := Apply(parent, text)
	if err != nil {
		if next.StickyErr == "" {
			next.StickyErr = err.Error()
		}
		if next.Msg == "" {
			next.Msg = next.StickyErr
		}
		node.Err = err.Error()
		node.State = statePtr(next)
		return node, false
	}
	letter := outerCmd(parent, text)
	out := perform(next, effects, performOpts{
		files: true,
		shell: true,
		topR:  letter == 'r',
		topE:  letter == 'e' || letter == 'E',
	})
	node.Ran = true
	node.ShellOut = out.shellOut
	node.Pin = out.pinned
	if out.err != nil {
		node.Err = out.err.Error()
		if out.state.StickyErr == "" {
			out.state.StickyErr = out.err.Error()
		}
		if out.state.Msg == "" || out.state.Msg == next.Msg {
			out.state.Msg = out.state.StickyErr
		}
	}
	if out.savedSet {
		l.Saved = append([]string(nil), out.savedLines...)
	}
	node.State = statePtr(out.state)
	if out.err != nil || !out.hasQuit {
		return node, false
	}
	return node, l.honorQuit(node.State, out.quit, out.wrote)
}

func (l *StateList) honorQuit(st *EditState, class QuitClass, wrote bool) bool {
	switch class {
	case QuitForce:
		return true
	case QuitAfterWrite:
		return wrote
	case QuitWarn:
		if st != nil && !sameLines(st.Lines, l.Saved) && !l.WarnedQuit {
			l.WarnedQuit = true
			const msg = "warning: buffer modified (use Q to force); q again to quit"
			st.Msg = msg
			st.StickyErr = msg
			return false
		}
		return true
	}
	return false
}

// forgetQuitWarning drops the "q again" acceptance. q itself does not call
// this, so two q commands in a row still quit a dirty buffer.
func (l *StateList) forgetQuitWarning() {
	l.WarnedQuit = false
}

// modified reports whether the lines on screen differ from the last load or write.
func (l *StateList) modified(lines []string) bool {
	return !sameLines(lines, l.Saved)
}
