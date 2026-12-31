package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

type addrParser struct {
	s        string
	i        int
	st       *EditState
	hadComma bool // a range separator was seen (for j's default addressing)
}

func (a *addrParser) noteDot(n int) {
	a.st.Dot = n
}

func (a *addrParser) parseOne() (int, error) {
	// parse one term: base [+/- n]
	skipWS := func() {
		for a.i < len(a.s) && (a.s[a.i] == ' ' || a.s[a.i] == '\t') {
			a.i++
		}
	}
	skipWS()
	base := 0
	have := false
	if a.i < len(a.s) {
		switch a.s[a.i] {
		case '.':
			a.i++
			if a.st.Dot == 0 && len(a.st.Lines) > 0 {
				return 0, fmt.Errorf("no current line")
			}
			base = a.st.Dot
			have = true
		case '$':
			a.i++
			base = len(a.st.Lines)
			have = true
		case '\'':
			a.i++
			if a.i >= len(a.s) {
				return 0, fmt.Errorf("no mark")
			}
			ch := a.s[a.i]
			a.i++
			if a.st.Marks == nil {
				return 0, fmt.Errorf("no such mark")
			}
			l, ok := a.st.Marks[ch]
			if !ok || l < 1 || (len(a.st.Lines) > 0 && l > len(a.st.Lines)) {
				return 0, fmt.Errorf("no such mark")
			}
			base = l
			have = true
		case '/':
			pat, next := takePattern(a.s, a.i, '/')
			a.i = next
			if pat == "" {
				pat = a.st.LastRegex
			} else {
				a.st.LastRegex = pat
			}
			start := a.st.Dot
			if start == 0 {
				start = 0
			}
			re, err := regexp.Compile(pat)
			if err != nil {
				return 0, err
			}
			for k := 1; k <= len(a.st.Lines); k++ {
				l := (start+k-1)%len(a.st.Lines) + 1
				if re.MatchString(a.st.Lines[l-1]) {
					return l, nil
				}
			}
			return 0, fmt.Errorf("no match")
		case '?':
			pat, next := takePattern(a.s, a.i, '?')
			a.i = next
			if pat == "" {
				pat = a.st.LastRegex
			} else {
				a.st.LastRegex = pat
			}
			re, err := regexp.Compile(pat)
			if err != nil {
				return 0, err
			}
			start := a.st.Dot
			if start == 0 {
				start = len(a.st.Lines) + 1
			}
			for k := 0; k < len(a.st.Lines); k++ {
				l := start - 1 - k
				if l < 1 {
					l += len(a.st.Lines)
				}
				if re.MatchString(a.st.Lines[l-1]) {
					return l, nil
				}
			}
			return 0, fmt.Errorf("no match")
		}
	}
	if !have {
		// number?
		j := a.i
		for j < len(a.s) && a.s[j] >= '0' && a.s[j] <= '9' {
			j++
		}
		if j > a.i {
			n, err := strconv.Atoi(a.s[a.i:j])
			if err != nil {
				return 0, err
			}
			a.i = j
			base = n
			have = true
		}
	}
	if !have {
		// An empty buffer defaults to address 0 (ed allows `a`/`i` into a
		// brand-new file; commands like `s` will fail later with a sensible
		// address error).
		if a.st.Dot == 0 && len(a.st.Lines) > 0 {
			return 0, fmt.Errorf("no current line")
		}
		base = a.st.Dot
		have = true
	}
	// suffixes +/-n
	for a.i < len(a.s) && (a.s[a.i] == '+' || a.s[a.i] == '-' || a.s[a.i] == ' ' || a.s[a.i] == '\t') {
		sign := 1
		if a.s[a.i] == '-' {
			sign = -1
		}
		a.i++
		j := a.i
		for j < len(a.s) && a.s[j] >= '0' && a.s[j] <= '9' {
			j++
		}
		n := 1
		if j > a.i {
			v, err := strconv.Atoi(a.s[a.i:j])
			if err != nil {
				return 0, err
			}
			n = v
		}
		a.i = j
		base += sign * n
	}
	if base < 0 {
		return 0, fmt.Errorf("address out of range")
	}
	return base, nil
}

func (a *addrParser) parseRange() (int, int, error) {
	skip := func() {
		for a.i < len(a.s) && (a.s[a.i] == ' ' || a.s[a.i] == '\t') {
			a.i++
		}
	}
	skip()
	if a.i < len(a.s) && (a.s[a.i] == ',' || a.s[a.i] == '%' || a.s[a.i] == ';') {
		a.hadComma = true
		a.i++
		skip()
		l1 := 1
		l2 := len(a.st.Lines)
		afterComma := func() bool {
			if a.i >= len(a.s) {
				return false
			}
			c := a.s[a.i]
			return c == '.' || c == '$' || c == '/' || c == '?' ||
				(c >= '0' && c <= '9') || c == '+' || c == '-'
		}
		if afterComma() {
			var err error
			l1, err = a.parseOne()
			if err != nil {
				return 0, 0, err
			}
			skip()
			if a.i < len(a.s) && a.s[a.i] == ',' {
				a.i++
				skip()
				if a.i >= len(a.s) {
					l2 = len(a.st.Lines)
				} else {
					l2, err = a.parseOne()
					if err != nil {
						return 0, 0, err
					}
				}
			} else {
				l2 = l1
			}
		}
		if l1 > l2 {
			return 0, 0, fmt.Errorf("bad address range")
		}
		return l1, l2, nil
	}
	l1, err := a.parseOne()
	if err != nil {
		return 0, 0, err
	}
	l2 := l1
	if a.i < len(a.s) && (a.s[a.i] == ',' || a.s[a.i] == ';') {
		sep := a.s[a.i]
		a.hadComma = true
		a.i++
		if a.i >= len(a.s) || a.s[a.i] == ',' || a.s[a.i] == ';' {
			l2 = len(a.st.Lines)
		} else {
			if sep == ';' {
				a.noteDot(l1)
			}
			l2, err = a.parseOne()
			if err != nil {
				return 0, 0, err
			}
		}
	}
	if l1 > l2 {
		return 0, 0, fmt.Errorf("bad address range")
	}
	return l1, l2, nil
}

// takePattern reads the text after an opening search delimiter.
// ed lets the closing delimiter be omitted when the pattern ends the address,
// so /foo and ?foo move dot the same way /foo/ and ?foo/ do.
func takePattern(s string, i int, delim byte) (pat string, next int) {
	rest := s[i+1:]
	end := strings.IndexByte(rest, delim)
	if end < 0 {
		return rest, len(s)
	}
	return rest[:end], i + 1 + end + 1
}

func parseSingle(arg string, st *EditState) (int, error) {
	ap := &addrParser{s: arg, st: st}
	return ap.parseOne()
}

// checkDest validates a move/copy destination: 0 (top) through
// len(b.Lines) (after the last line) are legal; anything else is not.
func checkDest(dest int, b *Buffer) error {
	if dest < 0 || dest > len(b.Lines) {
		return fmt.Errorf("address out of range")
	}
	return nil
}

// subProg is one compiled substitute, shared by the engine and the pane.
// A missing closing delimiter is still a program: the pattern deletes
// until the replacement is typed, and flags stay empty until their delimiter.
// nth is the 1-based match to replace when global is false.
type subProg struct {
	re     *regexp.Regexp
	repl   string
	global bool
	nth    int
}

// cutDelim reads one field up to an unescaped delimiter.
// A backslash pair is kept intact for the later translation.
func cutDelim(s string, delim byte) (field, rest string, ended bool) {
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			sb.WriteByte('\\')
			sb.WriteByte(s[i+1])
			i++
			continue
		}
		if s[i] == delim {
			return sb.String(), s[i+1:], true
		}
		sb.WriteByte(s[i])
	}
	return sb.String(), s, false
}

// compileUserPattern compiles an ed pattern. \<delim> is a literal delimiter.
func compileUserPattern(pat string, delim byte) (*regexp.Regexp, error) {
	var pb strings.Builder
	for i := 0; i < len(pat); i++ {
		if pat[i] == '\\' && i+1 < len(pat) {
			if pat[i+1] == delim {
				pb.WriteRune(rune(delim))
			} else {
				pb.WriteByte(pat[i])
				pb.WriteByte(pat[i+1])
			}
			i++
		} else {
			pb.WriteByte(pat[i])
		}
	}
	return regexp.Compile(pb.String())
}

func compileSub(arg string) (subProg, error) {
	if arg == "" {
		return subProg{}, fmt.Errorf("s: missing pattern")
	}
	delim := arg[0]
	rest := arg[1:]

	pat, tail, patEnded := cutDelim(rest, delim)
	repl, flags, ended := cutDelim(tail, delim)
	if !patEnded {
		// still typing the pattern: replacement is nothing yet
		repl, flags = "", ""
	} else if !ended {
		// still being typed: pattern complete, replacement is whatever
		// is on screen so far, no flags yet
		flags = ""
	}

	if pat == "" {
		return subProg{}, fmt.Errorf("s: empty pattern")
	}
	global, nth, insensitive, err := parseSubFlags(flags)
	if err != nil {
		return subProg{}, err
	}
	if insensitive {
		pat = "(?i)" + pat
	}

	re, err := compileUserPattern(pat, delim)
	if err != nil {
		return subProg{}, err
	}

	// ed replacement -> Go replacement: \1-\9 -> $n, & -> $0, \& -> &,
	// \<delim> -> delim, \n -> a real newline (the line splits there),
	// \t stays the two characters \ and t, \c -> c for other c.
	// A bare $ is literal, so it is written as $$ for Go. \$ passes one
	// $ through, which is how a named capture is spelled. The $ written
	// for & and \1-\9 is Go's own marker and is not doubled.
	var rb strings.Builder
	for i := 0; i < len(repl); i++ {
		if repl[i] == '\\' && i+1 < len(repl) {
			c := repl[i+1]
			switch {
			case c == delim:
				if delim == '$' {
					rb.WriteString("$$")
				} else {
					rb.WriteRune(rune(delim))
				}
			case c == '&':
				rb.WriteByte('&')
			case c == 'n':
				rb.WriteByte('\n')
			case c == 't':
				rb.WriteString("\\t")
			case c >= '0' && c <= '9':
				rb.WriteByte('$')
				rb.WriteByte(c)
			case c == '$':
				rb.WriteByte('$')
			default:
				rb.WriteByte(c)
			}
			i++
		} else if repl[i] == '&' {
			rb.WriteString("$0")
		} else if repl[i] == '$' {
			rb.WriteString("$$")
		} else {
			rb.WriteByte(repl[i])
		}
	}
	return subProg{re: re, repl: rb.String(), global: global, nth: nth}, nil
}

// parseSubFlags reads a Perl-style flag string. g and i may sit anywhere.
// Digits, wherever they sit, are one count: i3 and 3i are the third match.
// g together with a count is an error. Any other letter is ignored.
func parseSubFlags(flags string) (global bool, nth int, insensitive bool, err error) {
	nth = 1
	var digits string
	for i := 0; i < len(flags); i++ {
		c := flags[i]
		switch {
		case c == 'g':
			global = true
		case c == 'i':
			insensitive = true
		case c >= '0' && c <= '9':
			digits += string(c)
		}
	}
	if global && digits != "" {
		return false, 0, false, fmt.Errorf("s: g and a number")
	}
	if digits == "" {
		return global, nth, insensitive, nil
	}
	n, conv := strconv.Atoi(digits)
	if conv != nil || n < 1 {
		return false, 0, false, fmt.Errorf("s: bad count")
	}
	return global, n, insensitive, nil
}

// applySubLine rewrites one line. g replaces every match. Otherwise only
// match number nth is replaced, counting the same left-to-right matches g
// walks. The result equals the line when that match is absent.
func applySubLine(line string, p subProg) string {
	if p.global {
		return p.re.ReplaceAllString(line, p.repl)
	}
	locs := nthLocs(line, p)
	if len(locs) == 0 {
		return line
	}
	loc := locs[0]
	return line[:loc[0]] + p.re.ReplaceAllString(line[loc[0]:loc[1]], p.repl) + line[loc[1]:]
}

// nthLocs returns the one match a non-global substitute replaces.
// The count is 1-based along FindAll's non-overlapping sequence.
func nthLocs(line string, p subProg) [][]int {
	n := p.nth
	if n < 1 {
		n = 1
	}
	all := p.re.FindAllStringSubmatchIndex(line, n)
	if len(all) < n {
		return nil
	}
	return [][]int{all[n-1]}
}

// doSubstitute rewrites [l1, l2]. A newline in the replacement splits that
// line. Lines that do not change are kept. The returned slice replaces the
// whole span; pieces are not scanned again.
func doSubstitute(b *Buffer, arg string, l1, l2 int) ([]string, error) {
	p, err := compileSub(arg)
	if err != nil {
		return nil, err
	}
	var out []string
	changed := false
	for i := l1; i <= l2; i++ {
		nl := applySubLine(b.Lines[i-1], p)
		if nl == b.Lines[i-1] {
			out = append(out, nl)
			continue
		}
		changed = true
		out = append(out, strings.Split(nl, "\n")...)
	}
	if !changed {
		return nil, fmt.Errorf("no match")
	}
	return out, nil
}

// compileSplit parses S/pattern/[gi]. There is no replacement.
// A missing closing delimiter is the pattern typed so far, with no flags.
// i compiles the pattern case-insensitive. The matched text keeps its case.
func compileSplit(arg string) (*regexp.Regexp, bool, error) {
	if arg == "" {
		return nil, false, fmt.Errorf("S: missing pattern")
	}
	delim := arg[0]
	pat, tail, patEnded := cutDelim(arg[1:], delim)
	flags := ""
	if patEnded {
		flags, _, _ = cutDelim(tail, delim)
	}
	if pat == "" {
		return nil, false, fmt.Errorf("S: empty pattern")
	}
	if strings.Contains(flags, "i") {
		pat = "(?i)" + pat
	}
	re, err := compileUserPattern(pat, delim)
	if err != nil {
		return nil, false, err
	}
	return re, strings.Contains(flags, "g"), nil
}

// splitLine breaks line into before, match, and after.
// Empty ends are left out. The match is kept. A zero-width match is
// skipped. Without global only the first real match is used.
// nil means the line would not change.
func splitLine(line string, re *regexp.Regexp, global bool) []string {
	var spans [][]int
	for _, loc := range re.FindAllStringIndex(line, -1) {
		if loc[1] <= loc[0] {
			continue
		}
		spans = append(spans, loc)
		if !global {
			break
		}
	}
	if len(spans) == 0 {
		return nil
	}
	var parts []string
	pos := 0
	for _, loc := range spans {
		if loc[0] > pos {
			parts = append(parts, line[pos:loc[0]])
		}
		parts = append(parts, line[loc[0]:loc[1]])
		pos = loc[1]
	}
	if pos < len(line) {
		parts = append(parts, line[pos:])
	}
	if len(parts) < 2 {
		return nil
	}
	return parts
}

// doSplit replaces each addressed line with the pieces of splitLine.
// Lines that do not split stay as they are. The returned lines are the
// whole addressed span. An address where nothing splits is "no match".
func doSplit(b *Buffer, arg string, l1, l2 int) ([]string, error) {
	re, global, err := compileSplit(arg)
	if err != nil {
		return nil, err
	}
	var out []string
	changed := false
	for i := l1; i <= l2; i++ {
		parts := splitLine(b.Lines[i-1], re, global)
		if parts == nil {
			out = append(out, b.Lines[i-1])
			continue
		}
		changed = true
		out = append(out, parts...)
	}
	if !changed {
		return nil, fmt.Errorf("no match")
	}
	return out, nil
}

// isSpaceByte reports whether b is a space or tab.
func isSpaceByte(b byte) bool { return b == ' ' || b == '\t' }

// escapeList renders a line like ed's l command: control characters escaped,
// a trailing $ marking the end of line.
func escapeList(s string) string {
	var sb strings.Builder
	for _, r := range s {
		switch r {
		case '\\':
			sb.WriteString("\\\\")
		case '\a':
			sb.WriteString("\\a")
		case '\b':
			sb.WriteString("\\b")
		case '\f':
			sb.WriteString("\\f")
		case '\n':
			sb.WriteString("\\n")
		case '\r':
			sb.WriteString("\\r")
		case '\t':
			sb.WriteString("\\t")
		case '\v':
			sb.WriteString("\\v")
		default:
			if r < 32 || r == 127 {
				fmt.Fprintf(&sb, "\\%03o", r)
			} else {
				sb.WriteRune(r)
			}
		}
	}
	sb.WriteByte('$')
	return sb.String()
}

// helpTopics maps each command to a one-line usage shown by :help <cmd>.
// The status line is a single row, so topics must fit on one line.
var helpTopics = map[string]string{
	"a":    "[addr] a — append text after the addressed line; end with a lone '.'",
	"i":    "[addr] i — insert text before the addressed line; end with a lone '.'",
	"c":    "[addr[,addr]] c — change lines to new text; end with a lone '.'",
	"d":    "[addr[,addr]] d — delete the addressed lines",
	"m":    "[addr[,addr]] m dest — move lines after the destination address",
	"t":    "[addr[,addr]] t dest — copy (transfer) lines after the destination",
	"s":    "[addr[,addr]] s/pat/repl/[giN] — g all, i ignore case, N the Nth; \\n splits",
	"S":    "[addr[,addr]] S/pat/[gi] — split around matches; g all, i ignore case",
	"p":    "[addr[,addr]] p — print the addressed lines (sets dot)",
	"n":    "[addr[,addr]] n — print lines with line numbers",
	"=":    "= — print the line number of the addressed line (default: last)",
	"w":    "w [file] — write the buffer to file (default: the file being edited)",
	"W":    "W [file] — append the buffer to file",
	"r":    "r [file] — read file and insert its lines after dot",
	"e":    "e [file] — replace the buffer with the contents of file",
	"f":    "f [file] — show or set the current filename",
	"q":    "q — quit; warns if the buffer is modified; (repeat to force)",
	"Q":    "Q — quit unconditionally, even if the buffer is modified",
	".":    ". — address: the current line (dot); typed alone, prints it",
	"$":    "$ — address: the last line of the buffer",
	"set":  ":set nu|nonu|wrap|theme[=name] — numbers, wrap, or theme; :set theme shows the current theme",
	"help": ":help [cmd] — show usage for cmd; no arg lists all commands",
	"g":    "[addr] g/pat/cmd — run cmd on lines matching pat (default: whole buffer)",
	"v":    "[addr] v/pat/cmd — run cmd on lines NOT matching pat",
	"G":    "[addr] G/pat — interactive: show each match, type a command per line",
	"V":    "[addr] V/pat — interactive: like G, on lines NOT matching pat",
	"j":    "[addr] j — join lines with spaces (default: dot and dot+1)",
	"k":    "[addr] kx — set mark x at the addressed line; address it as 'x",
	"l":    "[addr] l — print lines with escapes and a trailing $",
	"z":    "z[n] — print n lines starting after dot (default 22), set dot",
	"!":    "!cmd — run cmd through the shell; output shows on the status line",
	"h":    "h — print the last error message",
	"H":    "H — toggle printing of error messages as they happen",
	"E":    "E [file] — like e, but without the modified-buffer warning",
	"u":    "u — undo: removes the last command from the timeline",
}
