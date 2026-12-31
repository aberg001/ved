package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Apply runs one command against a copy of prev.
// It does not write a file, read a file, or start a shell.
// A read returns EffectRead and leaves Lines equal to its input.
// Surviving EffectRead.At values index the returned Lines.
func Apply(prev EditState, text string) (EditState, []Effect, error) {
	if strings.TrimSpace(text) == "" || strings.TrimSpace(text) == "." {
		return prev, nil, nil
	}
	st := cloneState(prev)
	st.Move = nil
	st.Msg = ""
	var effects []Effect
	err := applyTo(&st, &effects, text)
	return st, effects, err
}

func cloneState(s EditState) EditState {
	out := s
	out.Lines = append([]string(nil), s.Lines...)
	out.Marks = copyMarks(s.Marks)
	if s.Move != nil {
		m := *s.Move
		out.Move = &m
	}
	return out
}

func copyMarks(m map[byte]int) map[byte]int {
	if m == nil {
		return nil
	}
	out := make(map[byte]int, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func snapshotLines(lines []string) []string {
	return append([]string(nil), lines...)
}

func sameLines(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// remapReads moves EffectRead insert points through one buffer edit.
// The edit deletes [delStart, delEnd) and inserts ins lines at delStart.
// At is the gap before lines[At]. At == delStart stays put on a real hole
// and shifts on a pure insert, where delStart == delEnd.
func remapReads(effects []Effect, delStart, delEnd, ins int) {
	for i := range effects {
		if effects[i].Kind != EffectRead || effects[i].Replace {
			continue
		}
		at := effects[i].At
		switch {
		case at >= delEnd:
			effects[i].At = at - (delEnd - delStart) + ins
		case delStart < at && at < delEnd:
			effects[i].At = delStart + ins
		}
	}
}

func hasReplace(effects []Effect) bool {
	for _, ef := range effects {
		if ef.Kind == EffectRead && ef.Replace {
			return true
		}
	}
	return false
}

func addRead(st *EditState, effects *[]Effect, ef Effect) {
	if hasReplace(*effects) {
		st.StickyErr = "read after e"
		return
	}
	*effects = append(*effects, ef)
}

func sticky(st *EditState, err error) error {
	if err == nil {
		return nil
	}
	st.StickyErr = err.Error()
	st.Msg = err.Error()
	return err
}

func fail(st *EditState, msg string) error {
	return sticky(st, fmt.Errorf("%s", msg))
}

func (st *EditState) noteDot(n int) {
	st.Dot = n
}

func clampGap(st *EditState, gap int) int {
	if gap < 0 {
		return 0
	}
	if gap > len(st.Lines) {
		return len(st.Lines)
	}
	return gap
}

func pureInsert(st *EditState, effects *[]Effect, gap int, lines []string) {
	gap = clampGap(st, gap)
	b := &Buffer{Lines: st.Lines}
	b.InsertBefore(gap+1, lines)
	st.Lines = b.Lines
	remapReads(*effects, gap, gap, len(lines))
}

func deleteLines(st *EditState, effects *[]Effect, l1, l2 int) {
	b := &Buffer{Lines: st.Lines}
	b.Delete(l1, l2)
	st.Lines = b.Lines
	remapReads(*effects, l1-1, l2, 0)
}

// replaceLines is one edit: delete [l1, l2] and insert body at that gap.
func replaceLines(st *EditState, effects *[]Effect, l1, l2 int, body []string) {
	b := &Buffer{Lines: st.Lines}
	b.Delete(l1, l2)
	b.InsertBefore(l1, body)
	st.Lines = b.Lines
	remapReads(*effects, l1-1, l2, len(body))
}

func applyTo(st *EditState, effects *[]Effect, text string) error {
	st.Move = nil
	st.Msg = ""
	lines := strings.Split(text, "\n")
	if len(lines) > 1 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 || strings.TrimSpace(lines[0]) == "" {
		return nil
	}
	cmdline := lines[0]
	body := lines[1:]
	if len(body) > 0 && body[len(body)-1] == "." {
		body = body[:len(body)-1]
	}
	ap := &addrParser{s: cmdline, st: st}
	l1, l2, err := ap.parseRange()
	if err != nil {
		return sticky(st, err)
	}
	rest := strings.TrimLeft(cmdline[ap.i:], " \t")
	if rest == "" {
		if l1 < 1 || l1 > len(st.Lines) {
			return fail(st, "address out of range")
		}
		st.noteDot(l1)
		st.Msg = st.Lines[l1-1]
		return nil
	}
	c := rest[0]
	if c == ':' {
		next := strings.TrimLeft(rest[1:], " \t")
		if next == "" {
			return nil
		}
		rest = next
	}
	cmdWord := rest
	if i := strings.IndexAny(rest, " \t"); i >= 0 {
		cmdWord = rest[:i]
	}
	var arg string
	if c == ':' {
		arg = strings.TrimLeft(rest[1:], " \t")
	} else if cmdWord == "wq" {
		arg = strings.TrimLeft(rest[len(cmdWord):], " \t")
	} else {
		arg = strings.TrimLeft(rest[1:], " \t")
	}
	if cmdWord == "wq" {
		*effects = append(*effects, Effect{
			Kind:  EffectWrite,
			Path:  effectPath(st, arg),
			Lines: snapshotLines(st.Lines),
		}, Effect{Kind: EffectQuit, Quit: QuitAfterWrite})
		return nil
	}
	switch c {
	case 'a':
		pureInsert(st, effects, l2, body)
		if len(body) > 0 {
			st.Dot = l2 + len(body)
		}
	case 'i':
		pureInsert(st, effects, l1-1, body)
		if len(body) > 0 {
			// Address 0 is the empty buffer. The last new line is len(body),
			// not l1+len-1, which would land one line early.
			st.Dot = l1 + len(body) - 1
			if l1 < 1 {
				st.Dot = len(body)
			}
		}
	case 'c':
		if l1 < 1 || l2 > len(st.Lines) {
			return fail(st, "address out of range")
		}
		replaceLines(st, effects, l1, l2, body)
		if len(body) > 0 {
			st.Dot = l1 + len(body) - 1
		}
	case 'd':
		if l1 < 1 || l2 > len(st.Lines) {
			return fail(st, "address out of range")
		}
		deleteLines(st, effects, l1, l2)
		if l1 <= len(st.Lines) {
			st.Dot = l1
		} else {
			st.Dot = len(st.Lines)
		}
	case 'm':
		if l1 < 1 || l2 > len(st.Lines) {
			return fail(st, "address out of range")
		}
		dest, err := parseSingle(arg, st)
		if err != nil {
			return sticky(st, err)
		}
		b := &Buffer{Lines: st.Lines}
		if err := checkDest(dest, b); err != nil {
			return sticky(st, err)
		}
		if dest >= l1 && dest <= l2 {
			return fail(st, "invalid destination")
		}
		orig := dest
		moved := append([]string(nil), st.Lines[l1-1:l2]...)
		b.Delete(l1, l2)
		st.Lines = b.Lines
		remapReads(*effects, l1-1, l2, 0)
		if dest > l2 {
			dest -= (l2 - l1 + 1)
		}
		b = &Buffer{Lines: st.Lines}
		b.InsertBefore(dest+1, moved)
		st.Lines = b.Lines
		remapReads(*effects, dest, dest, len(moved))
		st.Dot = dest + (l2 - l1 + 1)
		st.Msg = fmt.Sprintf("moved %d-%d after %d", l1, l2, orig)
		st.Move = &MoveInfo{L1: l1, L2: l2, Dest: orig, Copy: false}
	case 't':
		if l1 < 1 || l2 > len(st.Lines) {
			return fail(st, "address out of range")
		}
		dest, err := parseSingle(arg, st)
		if err != nil {
			return sticky(st, err)
		}
		b := &Buffer{Lines: st.Lines}
		if err := checkDest(dest, b); err != nil {
			return sticky(st, err)
		}
		cp := append([]string(nil), st.Lines[l1-1:l2]...)
		pureInsert(st, effects, dest, cp)
		st.Dot = dest + len(cp)
		st.Msg = fmt.Sprintf("copied %d-%d after %d", l1, l2, dest)
		st.Move = &MoveInfo{L1: l1, L2: l2, Dest: dest, Copy: true}
	case 's':
		if l1 < 1 || l2 > len(st.Lines) {
			return fail(st, "address out of range")
		}
		b := &Buffer{Lines: st.Lines}
		out, err := doSubstitute(b, arg, l1, l2)
		if err != nil {
			return sticky(st, err)
		}
		replaceLines(st, effects, l1, l2, out)
		st.Dot = l1 + len(out) - 1
	case 'S':
		if l1 < 1 || l2 > len(st.Lines) {
			return fail(st, "address out of range")
		}
		b := &Buffer{Lines: st.Lines}
		out, err := doSplit(b, arg, l1, l2)
		if err != nil {
			return sticky(st, err)
		}
		replaceLines(st, effects, l1, l2, out)
		st.Dot = l1 + len(out) - 1
	case 'p', 'n':
		if l1 < 1 || l2 > len(st.Lines) {
			return fail(st, "address out of range")
		}
		var sb strings.Builder
		for i := l1; i <= l2; i++ {
			if c == 'n' {
				fmt.Fprintf(&sb, "%d\t%s\n", i, st.Lines[i-1])
			} else {
				sb.WriteString(st.Lines[i-1])
				sb.WriteByte('\n')
			}
		}
		msg := strings.TrimRight(sb.String(), "\n")
		if strings.Contains(msg, "\n") {
			n := l2 - l1 + 1
			if c == 'n' {
				st.Msg = fmt.Sprintf("%d lines:", n)
			} else {
				st.Msg = fmt.Sprintf("printed %d lines", n)
			}
		} else {
			st.Msg = msg
		}
		st.Dot = l2
	case '=':
		st.Msg = fmt.Sprintf("%d", l2)
		st.Dot = l2
	case 'w':
		*effects = append(*effects, Effect{
			Kind:  EffectWrite,
			Path:  effectPath(st, arg),
			Lines: snapshotLines(st.Lines),
		})
	case 'W':
		*effects = append(*effects, Effect{
			Kind:  EffectAppend,
			Path:  effectPath(st, arg),
			Lines: snapshotLines(st.Lines),
		})
	case 'r':
		addRead(st, effects, Effect{
			Kind: EffectRead,
			Path: effectPath(st, arg),
			At:   clampGap(st, l2),
		})
	case 'e', 'E':
		addRead(st, effects, Effect{
			Kind:    EffectRead,
			Path:    effectPath(st, arg),
			Replace: true,
		})
	case 'f':
		if arg != "" {
			st.Filename = arg
		}
	case 'q', 'Q':
		class := QuitWarn
		if c == 'Q' || arg == "!" {
			class = QuitForce
		}
		*effects = append(*effects, Effect{Kind: EffectQuit, Quit: class})
	case 'g', 'v', 'G', 'V':
		if ap.i == 0 {
			l1, l2 = 1, len(st.Lines)
		}
		if l1 < 1 {
			l1 = 1
		}
		if l2 > len(st.Lines) {
			l2 = len(st.Lines)
		}
		if err := doGlobal(st, effects, arg, body, c == 'v' || c == 'V', c == 'G' || c == 'V', l1, l2); err != nil {
			return sticky(st, err)
		}
	case 'j':
		if ap.i == 0 {
			l1 = st.Dot
			l2 = st.Dot + 1
		}
		if l1 < 1 || l2 > len(st.Lines) {
			return fail(st, "address out of range")
		}
		if l1 == l2 {
			st.noteDot(l1)
			break
		}
		for i := l2 - 1; i >= l1; i-- {
			a2 := st.Lines[i]
			a1 := st.Lines[i-1]
			sep := ""
			if a1 != "" && a2 != "" && !isSpaceByte(a1[len(a1)-1]) && !isSpaceByte(a2[0]) {
				sep = " "
			}
			st.Lines[i-1] = a1 + sep + a2
			b := &Buffer{Lines: st.Lines}
			b.Delete(i+1, i+1)
			st.Lines = b.Lines
			remapReads(*effects, i, i+1, 0)
		}
		st.Dot = l1
	case 'k':
		if arg == "" || len(arg) > 1 {
			return fail(st, "k: missing mark")
		}
		if l1 < 1 || l2 > len(st.Lines) {
			return fail(st, "address out of range")
		}
		if st.Marks == nil {
			st.Marks = map[byte]int{}
		}
		st.Marks[arg[0]] = l1
		st.Dot = l1
	case 'l':
		if l1 < 1 || l2 > len(st.Lines) {
			return fail(st, "address out of range")
		}
		var sb strings.Builder
		for i := l1; i <= l2; i++ {
			sb.WriteString(escapeList(st.Lines[i-1]))
			sb.WriteByte('\n')
		}
		msg := strings.TrimRight(sb.String(), "\n")
		if strings.Contains(msg, "\n") {
			st.Msg = fmt.Sprintf("printed %d lines", l2-l1+1)
		} else {
			st.Msg = msg
		}
		st.Dot = l2
	case 'z':
		start := l2 + 1
		if ap.i == 0 {
			start = st.Dot + 1
		}
		n := 22
		if arg != "" {
			if v, err := strconv.Atoi(arg); err == nil && v > 0 {
				n = v
			}
		}
		if start < 1 {
			start = 1
		}
		if start > len(st.Lines) {
			st.Dot = len(st.Lines)
			st.Msg = "end of buffer"
			return nil
		}
		end := start + n - 1
		if end > len(st.Lines) {
			end = len(st.Lines)
		}
		if len(st.Lines) > 0 {
			st.Msg = st.Lines[end-1]
		} else {
			st.Msg = ""
		}
		st.Dot = end
	case '!':
		*effects = append(*effects, Effect{Kind: EffectShell, Shell: arg})
	case 'h':
		st.Msg = st.StickyErr
	case 'H':
		st.HMode = !st.HMode
		if st.HMode && st.StickyErr != "" {
			st.Msg = st.StickyErr
		} else if st.HMode {
			st.Msg = "error messages on"
		} else {
			st.Msg = "error messages off"
		}
	case 'u':
		return nil
	case ':':
		applyEx(st, effects, rest, l1, l2, ap.i != 0)
	default:
		if n, err := strconv.Atoi(cmdline); err == nil {
			if n < 1 || n > len(st.Lines) {
				return fail(st, "address out of range")
			}
			st.Msg = st.Lines[n-1]
			st.Dot = n
			return nil
		}
		return fail(st, fmt.Sprintf("unknown command: %q", c))
	}
	return nil
}

func effectPath(st *EditState, arg string) string {
	if arg != "" {
		return arg
	}
	return st.Filename
}

func doGlobal(st *EditState, effects *[]Effect, arg string, body []string, inverse, interactive bool, l1, l2 int) error {
	if arg == "" {
		return fmt.Errorf("g: missing pattern")
	}
	delim := arg[0]
	rest := arg[1:]
	idx := strings.IndexByte(rest, delim)
	if idx < 0 {
		return fmt.Errorf("g: unterminated pattern")
	}
	pat := rest[:idx]
	tail := strings.TrimLeft(rest[idx+1:], " \t")
	if pat == "" {
		pat = st.LastRegex
		if pat == "" {
			return fmt.Errorf("g: no previous pattern")
		}
	} else {
		st.LastRegex = pat
	}
	if tail != "" && (tail[0] == 'g' || tail[0] == 'G' || tail[0] == 'v' || tail[0] == 'V') &&
		(len(tail) == 1 || tail[1] == ' ' || tail[1] == '\t' || tail[1] == '/') {
		return fmt.Errorf("g: cannot nest global commands")
	}
	re, err := regexp.Compile(pat)
	if err != nil {
		return err
	}
	var matches []int
	for i := l1; i <= l2 && i <= len(st.Lines); i++ {
		if re.MatchString(st.Lines[i-1]) != inverse {
			matches = append(matches, i)
		}
	}
	if interactive {
		shift := 0
		for k, m := range matches {
			if k >= len(body) {
				break
			}
			resp := strings.TrimRight(body[k], " \t")
			if resp == "." {
				break
			}
			if resp == "" {
				continue
			}
			m += shift
			if m > len(st.Lines) {
				continue
			}
			st.noteDot(m)
			before := len(st.Lines)
			if err := applyTo(st, effects, resp); err != nil {
				return err
			}
			shift += len(st.Lines) - before
		}
	} else {
		if tail == "" {
			tail = "p"
		}
		if len(body) > 0 {
			tail = tail + "\n" + strings.Join(body, "\n")
		}
		for i := len(matches) - 1; i >= 0; i-- {
			m := matches[i]
			if m > len(st.Lines) {
				continue
			}
			st.noteDot(m)
			if err := applyTo(st, effects, tail); err != nil {
				return err
			}
		}
	}
	if len(matches) > 0 {
		last := matches[len(matches)-1]
		if last <= len(st.Lines) {
			st.noteDot(last)
		}
	}
	return nil
}

func (st *EditState) exErr(msg string) {
	st.StickyErr = msg
	st.Msg = msg
}

func applyEx(st *EditState, effects *[]Effect, rest string, l1, l2 int, addressed bool) {
	arg := strings.TrimSpace(rest)
	if arg == "" {
		st.exErr("usage: :set nu|nonu|wordwrap|nowrap|theme|lightmode|darkmode")
		return
	}
	f := strings.Fields(arg)
	switch f[0] {
	case "help":
		topic := strings.Join(f[1:], " ")
		if topic == "" {
			names := make([]string, 0, len(helpTopics))
			for k := range helpTopics {
				names = append(names, k)
			}
			sort.Strings(names)
			st.Msg = "commands: " + strings.Join(names, " ") + "  (:help cmd for details)"
			return
		}
		if txt, ok := helpTopics[topic]; ok {
			st.Msg = txt
			return
		}
		st.exErr("no help for: " + topic)
		return
	case "set":
		if len(f) < 2 {
			st.exErr("usage: :set nu|nonu|wordwrap|nowrap|theme|lightmode|darkmode")
			return
		}
		opt, val := f[1], ""
		if len(f) > 2 {
			val = strings.Join(f[2:], " ")
		}
		if i := strings.IndexByte(opt, '='); i >= 0 {
			val = opt[i+1:]
			opt = opt[:i]
		}
		switch opt {
		case "nu", "number":
			st.ShowNumbers = true
		case "nonu", "nonumber":
			st.ShowNumbers = false
		case "theme":
			if val == "" && !strings.Contains(f[1], "=") && len(f) == 2 {
				st.Msg = "theme " + currentTheme()
				return
			}
			if val == "" {
				st.exErr("usage: :set theme=name")
				return
			}
			if err := selectTheme(val); err != nil {
				st.exErr(err.Error())
			}
		case "lightmode", "light":
			if err := selectTheme("light"); err != nil {
				st.exErr(err.Error())
			}
		case "darkmode", "dark":
			if err := selectTheme("dark"); err != nil {
				st.exErr(err.Error())
			}
		case "wordwrap", "wrap":
			setWordWrap(true)
		case "nowrap", "nowordwrap":
			setWordWrap(false)
		default:
			st.exErr("unknown option: " + opt)
		}
	default:
		name := f[0]
		if strings.ContainsAny(name, `/\`) {
			st.exErr("bad command name: " + name)
			return
		}
		if effects == nil {
			st.exErr("unknown command: :" + name)
			return
		}
		*effects = append(*effects, Effect{
			Kind:     EffectFilter,
			Name:     name,
			Args:     append([]string(nil), f[1:]...),
			Lines:    snapshotLines(st.Lines),
			Dot:      st.Dot,
			Start:    l1,
			End:      l2,
			HasRange: addressed,
		})
	}
}

// filterRange returns the address of an external colon command.
// Intrinsic commands (:set, :help) and a line with no address return false.
// The name may still be unfinished, so "1,3:" highlights while it is typed.
// st is not modified: a search address is resolved on a copy.
func filterRange(st EditState, cmd string) (l1, l2 int, ok bool) {
	line := cmd
	if i := strings.IndexByte(cmd, '\n'); i >= 0 {
		line = cmd[:i]
	}
	cp := cloneState(st)
	ap := &addrParser{s: line, st: &cp}
	l1, l2, err := ap.parseRange()
	if err != nil || ap.i == 0 {
		return 0, 0, false
	}
	rest := strings.TrimLeft(line[ap.i:], " \t")
	if rest == "" || rest[0] != ':' {
		return 0, 0, false
	}
	name := strings.TrimLeft(rest[1:], " \t")
	if i := strings.IndexAny(name, " \t"); i >= 0 {
		name = name[:i]
	}
	if name == "set" || name == "help" {
		return 0, 0, false
	}
	if l1 < 1 {
		l1 = 1
	}
	if l2 > len(st.Lines) {
		l2 = len(st.Lines)
	}
	if len(st.Lines) == 0 || l1 > l2 || l1 > len(st.Lines) {
		return 0, 0, false
	}
	return l1, l2, true
}

// outerCmd is the command letter Apply will dispatch.
// wq is reported as 'w' so a top-level read check stays false.
func outerCmd(prev EditState, text string) byte {
	line := text
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		line = text[:i]
	}
	st := cloneState(prev)
	ap := &addrParser{s: line, st: &st}
	if _, _, err := ap.parseRange(); err != nil {
		return 0
	}
	if ap.i > len(line) {
		return 0
	}
	rest := strings.TrimLeft(line[ap.i:], " \t")
	if rest == "" {
		return 0
	}
	if strings.HasPrefix(rest, "wq") && (len(rest) == 2 || rest[2] == ' ' || rest[2] == '\t') {
		return 'w'
	}
	return rest[0]
}

type performOpts struct {
	files bool
	shell bool
	topR  bool
	topE  bool
}

type performOut struct {
	state      EditState
	err        error
	quit       QuitClass
	hasQuit    bool
	replaced   bool
	wrote      bool
	savedSet   bool
	savedLines []string
	pinned     bool
	shellOut   string
}

type heldRead struct {
	at    int
	lines []string
	ord   int
}

// perform runs file and shell effects and returns the state to store.
// A failed effect stops the walk. Earlier successful reads stay in the
// returned lines, and savedSet records a write or replacing read that landed.
func perform(st EditState, effects []Effect, opts performOpts) performOut {
	out := performOut{state: cloneState(st)}
	var held []heldRead
	replaced := false
	fail := func(err error) performOut {
		out.err = err
		out.state.StickyErr = err.Error()
		out.state.Msg = err.Error()
		if !replaced && len(held) > 0 {
			flushReads(&out.state, held, opts.topR)
			out.pinned = true
		}
		return out
	}
	for i, ef := range effects {
		switch ef.Kind {
		case EffectWrite:
			if !opts.files {
				continue
			}
			path := ef.Path
			if path == "" {
				path = out.state.Filename
			}
			data := strings.Join(ef.Lines, "\n") + "\n"
			if err := os.WriteFile(path, []byte(data), 0644); err != nil {
				return fail(err)
			}
			out.wrote = true
			out.savedSet = true
			out.savedLines = snapshotLines(ef.Lines)
		case EffectAppend:
			if !opts.files {
				continue
			}
			path := ef.Path
			if path == "" {
				path = out.state.Filename
			}
			f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
			if err != nil {
				return fail(err)
			}
			_, werr := f.WriteString(strings.Join(ef.Lines, "\n") + "\n")
			f.Close()
			if werr != nil {
				return fail(werr)
			}
		case EffectRead:
			if !opts.files {
				continue
			}
			data, err := os.ReadFile(ef.Path)
			if err != nil {
				return fail(err)
			}
			nl := splitFile(data, ef.Replace)
			if ef.Replace {
				held = nil
				replaced = true
				out.replaced = true
				out.pinned = true
				out.state.Lines = nl
				out.state.Marks = map[byte]int{}
				if ef.Path != "" {
					out.state.Filename = ef.Path
				}
				if opts.topE {
					out.state.Dot = 0
				}
				out.savedSet = true
				out.savedLines = snapshotLines(nl)
			} else {
				held = append(held, heldRead{at: ef.At, lines: nl, ord: i})
			}
		case EffectShell:
			if !opts.shell {
				continue
			}
			raw, err := exec.Command("/bin/sh", "-c", ef.Shell).CombinedOutput()
			if err != nil && len(raw) == 0 {
				return fail(err)
			}
			out.state.Msg = shellStatus(raw)
			out.shellOut = out.state.Msg
		case EffectFilter:
			if !opts.shell {
				continue
			}
			nl, msg, err := runFilter(ef)
			if err != nil {
				return fail(err)
			}
			held = nil
			replaced = true
			out.replaced = true
			out.pinned = true
			out.state.Lines = nl
			out.state.Marks = map[byte]int{}
			dot := ef.Dot
			if dot < 1 || dot > len(nl) {
				dot = len(nl)
			}
			out.state.Dot = dot
			if msg != "" {
				out.state.Msg = msg
				out.shellOut = msg
			}
		case EffectQuit:
			out.hasQuit = true
			out.quit = ef.Quit
		}
	}
	if !replaced {
		if len(held) > 0 {
			out.pinned = true
		}
		flushReads(&out.state, held, opts.topR)
	}
	return out
}

func splitFile(data []byte, replace bool) []string {
	nl := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if replace && len(nl) == 1 && nl[0] == "" {
		return nil
	}
	return nl
}

func flushReads(st *EditState, held []heldRead, setDot bool) {
	if len(held) == 0 {
		return
	}
	sort.SliceStable(held, func(i, j int) bool {
		if held[i].at != held[j].at {
			return held[i].at > held[j].at
		}
		return held[i].ord > held[j].ord
	})
	var only *heldRead
	if len(held) == 1 {
		h := held[0]
		only = &h
	}
	for _, h := range held {
		b := &Buffer{Lines: st.Lines}
		b.InsertBefore(h.at+1, h.lines)
		st.Lines = b.Lines
	}
	if setDot && only != nil {
		st.Dot = only.at + len(only.lines)
	}
}

// runFilter looks up ved-<name> on PATH and replaces nothing itself.
// The caller installs the returned lines. A nonzero exit is an error
// and the buffer stays as it was.
func runFilter(ef Effect) ([]string, string, error) {
	path, err := exec.LookPath("ved-" + ef.Name)
	if err != nil {
		return nil, "", fmt.Errorf("ved-%s: not found", ef.Name)
	}
	var stdin []byte
	if len(ef.Lines) > 0 {
		stdin = []byte(strings.Join(ef.Lines, "\n") + "\n")
	}
	cmd := exec.Command(path, ef.Args...)
	cmd.Env = vedEnv(ef.Dot, ef.Start, ef.End, ef.HasRange)
	cmd.Stdin = bytes.NewReader(stdin)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	raw, err := cmd.Output()
	msg := strings.TrimSpace(stderr.String())
	if err != nil {
		if msg == "" {
			msg = fmt.Sprintf("ved-%s: %v", ef.Name, err)
		}
		return nil, "", fmt.Errorf("%s", msg)
	}
	return splitFile(raw, true), msg, nil
}

// vedEnv sets VED_DOT, and VED_START and VED_END only when the command
// had an address. Any inherited values of those names are dropped.
func vedEnv(dot, start, end int, hasRange bool) []string {
	env := os.Environ()
	out := make([]string, 0, len(env)+3)
	for _, e := range env {
		if strings.HasPrefix(e, "VED_DOT=") || strings.HasPrefix(e, "VED_START=") || strings.HasPrefix(e, "VED_END=") {
			continue
		}
		out = append(out, e)
	}
	out = append(out, "VED_DOT="+strconv.Itoa(dot))
	if hasRange {
		out = append(out, "VED_START="+strconv.Itoa(start), "VED_END="+strconv.Itoa(end))
	}
	return out
}

func shellStatus(out []byte) string {
	msg := strings.TrimRight(string(out), "\n")
	if msg == "" {
		return "!!"
	}
	if i := strings.LastIndex(msg, "\n"); i >= 0 {
		msg = msg[i+1:]
	}
	return "!" + msg
}
