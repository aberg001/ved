# ved state model: one list of commands and states

| | |
|---|---|
| Author | Andrew Berg, discussed with Grok |
| Date | 2026-10-10 |
| Status | Draft |
| Branch | `grok` |
| Scope | In-memory editor state. No on-disk format change. |

This document records an architecture discussion about the `ved` editor and the state-model rewrite that discussion settled. It is not a proposal for a different editor. The command language, the address parser, and the tcell screen stay. The way buffer state is remembered does not.

## Overview

`ved` is a two-pane editor: a buffer pane on top, a command pane below it that is the history of ed commands. The owner originally wrote this in Perl. Each history node held the lines, the current address (dot), the marks, and the command that produced that node from the previous one. Memory stayed bounded because most of those stored states were thrown away and rebuilt later by re-applying the command to the nearest kept ancestor. File and shell commands ran when they were typed, not when an old node was rebuilt.

That source is gone. The owner described the design to Rool, and Rool produced the tree in this repo. The owner was not reading that code while it was written. What landed is not the list. `History` stores command strings. The buffer is not stored on those commands. Every paint and every commit rebuilds a buffer by cloning a snapshot and calling `ApplyCommand` with a `live bool` that does not mean one thing. The screen and the write path disagree on dot, so they disagree on the next default address, and they disagree on which side effects run.

The bugs that fell out of that (a replay dot panic, an append line drawn twice, a move painted as the opposite move, `!` running on redraw) were patched one at a time. The discussion compared those patches to the Perl list and stopped. The state model is to be rewritten. One function takes a previous state and a command string and returns the next state plus a description of file and shell effects. The caller performs effects only when the command is first committed at the tail. For `a` / `i` / `c` / `g` / `G` / `v` / `V`, that commit is the terminating `.`, not the header Enter that opens the body. Everything else — typing a preview, walking onto an old command, rebuilding a pruned node, the header line of a body — is that same function with the effects discarded. Pruning is part of the list, not a second cache.

## Background and motivation

### What the discussion established

The owner’s complaint was not a single wrong line. The architecture felt too complicated for the bugs he was looking at, and he had not been reading the Rool code. Walking the code against the Perl design made the mismatch concrete.

He had kept a linked list. A node stored:

- the array of lines
- dot
- the marks (`k`, addressed as `'x`)
- the command text that created this node from the previous one

The command pane edits that list. Changing an old command, or moving onto it with down-arrow, applies that command to the previous node’s state and shows the result in the buffer pane. It does not re-run the suffix, and it does not write files or start the shell again. Every so often a walk deleted most of the stored line arrays. A deleted state was rebuilt from the nearest kept ancestor by re-applying the commands in between. That is what made megabyte files usable. He described that design to Rool. Rool did not build it.

What Rool built, and what the fixes in `notes.txt` keep patching, is two replays of a string list. The fixed items in that journal — substitute escaping, the long-line freeze, the `2026-09-17.md` replay panic, the move overlay, destination bounds, deletion line numbers, append preview folding, `wq`, rune-versus-byte styles — are symptoms of replay and of command text that sometimes is one string and sometimes is several history entries. This rewrite does not re-fix them one by one. It removes the structure that produced them.

### Current architecture

Verified against the tree. Where a comment and the callers disagree, the callers are the behavior.

**Buffer.** `Buffer` in `buffer.go` is a `[]string` of lines without trailing newlines. `Clone` allocates a new slice header and `copy`s it. The Go string bytes are shared. That sharing is what makes “keep several versions of a megabyte file” cheap until the slice headers themselves pile up, and it is what the new nodes rely on.

**History and engine.** `history.go`:

- `Command` is `{Text, Err, Hidden}`. `Hidden` is how `~/.vedrc` is applied but not shown.
- `History` is a slice plus `Cursor`. `Cursor == len(Cmds)` is the fresh line at the end.
- `Snapshot` is `{AfterIndex, Buf, Dot}`, taken every `snapEvery` (16) commands by `MaybeSnapshot`. The base snapshot is `AfterIndex: -1`. Snapshots do not store marks, the last regex, or the filename.
- `Engine` holds `Base` (the file as loaded), `Hist`, `Snapshots`, `CurLine`, `Replay *int`, `LastRegex`, `Modified`, `WarnedQuit`, `QuitRequested`, `LastMsg`, `PreviewErr`, `LastMove *MoveInfo`, `ShowNumbers`, `Marks`, `HMode`, `snapEvery`.

There is no stored buffer per command.

**Two replays.** `StateAt(n)` saves the package-level `LastError` and `e.LastMsg`, clones the nearest snapshot at or before `n`, points `e.Replay` at a local dot copied from that snapshot, and replays commands `(snapshot, n]` through `ApplyCommand(..., live=true)`. It restores `LastError` and `LastMsg`. It does not restore `CurLine`, `Marks`, `LastRegex`, `HMode`, `LastMove`, or `ShowNumbers`. `:set nu` is not under `live`, so a display replay leaves the gutter flag dirty too.

`StateAtPreview(i, text)` does not replay the same way. When `i < len(Cmds)` it never sets `e.Replay` (`history.go`, the branch that clones a snapshot and loops `j < i`). It applies the commands before `i` with `live=true`, applies `text` in place of command `i`, and does not apply commands after `i`. `getDot` for that whole walk is `CurLine`. When `i` is past the end it calls `StateAt(len-1)`, which installs `Replay` and clears it before returning, and only then applies the pending text. That pending apply also sees `Replay == nil`, so its `getDot` is `CurLine`, whatever the replay just wrote there.

`MaybeSnapshot` stores that `StateAt` buffer and `e.CurLine` after the call. `setDot` has been writing `CurLine` during the replay, so the checkpoint freezes the display-path buffer and the display-path dot. `recomputeModified` never reads snapshots; it always starts from `Base`. A bad dot therefore survives past `snapEvery`. `MaybeSnapshot` runs from `commit` (the `u` path, the `.` that ends a body, and an ordinary Enter), not from `draw`.

`UI.previewBuffer` in `main.go` sets

- `base = StateAt(len(Cmds))` — the full timeline
- `preview = StateAtPreview(cursor, edit)` — history up to the cursor, with the edit buffer substituted

The top pane is `DiffLine(base, preview)` (`diff.go`), not the buffer at the cursor. A minimal line diff cannot tell `1,3m4` from moving the intervening line the other way, so `m`/`t` set `Engine.LastMove` and `overlayMove` recolors after the LCS. `LastMove` is cleared at the start of every `applyCommand`, so whichever replay ran last wins. `previewBuffer` runs the full timeline first and the preview second so the preview’s move hint survives until `draw`. That ordering is load-bearing and incidental.

`UI.recomputeModified` clones `Base`, sets `CurLine` to the last line, and replays every command with `ApplyCommand(..., live=false)`, folding bodies first. Its comment says this keeps `Modified` honest. Commit also depends on it for real file I/O and for `wq`’s `QuitRequested`, because the `live=true` path returns before `w`, `W`, `e`, `E`, `r`, and `wq`. The buffer it mutates is throwaway. The `Engine` it mutates is not: dot, marks, filename, and (for `e`/`E`) the history slice itself are written on the live engine while `draw` is about to replay a different way.

`draw` then paints the `live=true` replay. Scroll and the dot highlight read `eng.CurLine`, which either replay may have overwritten.

```mermaid
flowchart TD
  subgraph commitPath [Commit path: UI.commit then recomputeModified]
    fold[foldBodyEntries]
    applyFalse["ApplyCommand live=false"]
    fold --> applyFalse
    applyFalse --> files["w W e E r wq touch the filesystem"]
    applyFalse --> dotWrite["setDot, Marks, Modified, and for e/E replace Hist"]
    applyFalse --> shellSkip["! returns without running"]
  end
  subgraph drawPath [Draw path: every UI.draw]
    full["StateAt len, live=true"]
    prev["StateAtPreview cursor, live=true"]
    full --> lcs[DiffLine of full timeline vs preview]
    prev --> lcs
    full --> bang["every ! in the prefix runs"]
    prev --> bang
    lcs --> pane[top pane]
    bang --> pane
  end
  commitPath -.->|"CurLine, Marks, LastMove left behind"| drawPath
```

**What `live` actually gates.** The comment on `ApplyCommand` says `live=false` updates engine state. Display replay passes `true`. The modified-flag replay passes `false`. The flag is not “is this the interactive session.”

Commands that change lines (`a`, `i`, `c`, `d`, `m`, `t`, `s`, `j`, and the nested command inside `g`/`v`) change the `*Buffer` on both paths. They update dot only in `if !live` blocks. `k` writes `e.Marks` on both paths and updates dot only when `!live`. `setDot` itself, when it is called, writes the replay local *and* `e.CurLine`:

```go
func (e *Engine) setDot(n int) {
    if e.Replay != nil {
        *e.Replay = n
    }
    e.CurLine = n
}
```

So the comment “during replay, dot lives here, not in `CurLine`” is not what the function does, and most buffer commands never call it on the path `StateAt` uses. The display replay’s dot stays at the snapshot’s dot unless some command calls `setDot` unconditionally (a bare address, a one-line `j`, and `doGlobal`, which sets dot to each match before the inner `ApplyCommand`).

File commands and the shell are gated the other way around:

| Command | `live=true` (this is what `StateAt` uses) | `live=false` (this is what `recomputeModified` uses) |
|---|---|---|
| `w`, `W`, `e`, `E`, `r`, `wq` | return immediately, buffer unchanged | perform the I/O |
| `!` | `exec.Command("/bin/sh", "-c", arg)` | return immediately |

The `else` branch of `!` is commented “replay: shell effects are not re-executed.” That comment describes `live=false`. `StateAt` passes `true`. Every `!` already in history runs on every redraw. `previewBuffer` calls both `StateAt(len)` and `StateAtPreview`, and the preview of the fresh line calls `StateAt(len-1)`, which also walks the whole list, so a stored `!` at or before the cursor runs twice per paint. A `!` that is only being typed runs as well: `StateAtPreview` applies the edit buffer with `live=true`. `MaybeSnapshot` runs that walk once more, but on commit, not as a third execution per paint. `H` is the same class of bug: the toggle is not under `live`, so each of those walks flips `HMode`.

`e` and `E`, on the `live=false` path, assign `e.Hist = History{Cursor: 0}` and replace `e.Snapshots` from inside the loop in `recomputeModified` that is iterating `e.Hist.Cmds`. Quit is implemented in both layers. `UI.commit` handles `q` / `Q` / `q!` / `Q!` after the replay, including the one-shot modified warning. `applyCommand` also handles `q` / `Q`, but `recomputeModified` skips those strings before calling it. `wq` is not skipped; it sets `QuitRequested` inside `applyCommand`, and `commit` honors that flag. `u` is not an ed command in the list: `commit` pops the last non-hidden entry when the cursor is on the fresh line and returns before append. `applyCommand`’s `u` case is a no-op so a replay never sees it.

**Address parser, left as it is.** `addrParser.parseOne` treats a space or tab inside the `+`/`-` suffix loop as `+1`:

```go
for a.i < len(a.s) && (a.s[a.i] == '+' || a.s[a.i] == '-' || a.s[a.i] == ' ' || a.s[a.i] == '\t') {
    sign := 1
    if a.s[a.i] == '-' {
        sign = -1
    }
    // ... no digits means n = 1
    base += sign * n
}
```

`2 d` is address 3. On the lines `one`, `two`, `three`, `four` it deletes `three` and leaves `one`, `two`, `four`. POSIX ed treats that space as a separator. Both replay paths call the same parser, so they agree with each other and disagree with ed. A bare `/foo` with no closing delimiter returns `unterminated regex` from the same function. ed terminates a search address at newline. That bug is already the open item in `notes.txt`. It is not part of this rewrite.

**A second, cruder parser.** `cmdTakesBody` in `main.go` decides whether Enter opens a body. It recognizes `g/foo/a`. It does not recognize `/foo/a`. The scan stops at the first byte outside its address-character set. The inner “bail if we hit a letter” check is dead: a letter never satisfies the outer `if` (`main.go`, the loop in `cmdTakesBody`). `/foo/a` stops at `f`, and the remainder `foo/a` does not start with `a`, `i`, or `c`. `foldBodyEntries`, used only by `recomputeModified`, is a third reading of the same text. If `cmdTakesBody` is true and `Text` contains no newline, it glues the following history entries on, up to a lone `.`. The append-mode path in `commit` does the other thing: it appends `\n` + line onto the single `Command.Text`. `ApplyCommand` wants that single multi-line string (it splits on `\n` and strips a trailing `.` body line). The double-shown append line and the `c` replay panic on `2026-09-17.md` came from feeding one of these shapes through a replay that expected the other. The patches stopped the symptoms. Both shapes are still in the tree.

**Startup and suspend.** `main` loads the file into `Base` (a failed read leaves an empty buffer). An optional `-e` file is run through `UI.commit`, so those commands are ordinary visible history and their effects run. `~/.vedrc` is then run through `commit` with `UI.quiet` set, which stores them as `Hidden`. Hidden commands are skipped by the command pane and by up/down, and they still sit in `Hist.Cmds`, so both replays apply them. Ctrl-Z in `main` finishes the tcell screen, gives the tty foreground pgrp back to the parent with `tcsetpgrpTo` (`tty_pgrp.go`), resets `SIGTSTP`, and raises it. That behavior is unrelated to the state model and stays.

**Screen, syntax, theme.** The command pane is a readline-style editor (`handleKey`: Ctrl-A/E/B/F/K/U/W/Y, Alt-B/F/D, up/down as history motion). That stays. `syntax.go` and `syntax.conf` exist, but `main` loads the absolute path `/rool-drive/ved/syntax.conf`. `theme` in `theme.go` is consulted only by `drawCmdPane` (`HistCur`, `HistBody`, `HistHint`). Buffer diff colors and the status line in `draw` are hardcoded `tcell` colors (`ColorRed`, `ColorGreen`, `ColorSteelBlue`, `ColorDarkSlateGray`, `ColorDarkBlue`, `ColorDarkRed`). `notes.txt` says light/dark colors were threaded through the buffer and status draws. The code does not do that.

**Tests that cannot see the split.** `TestReplayUsesOwnDot` applies a script with `live=false` directly to a buffer and never appends those commands to `Hist`. `StateAt(len(Cmds)-1)` is therefore `StateAt(-1)`, which returns the base snapshot. The test logs that string and asserts nothing about it. `runScript` in `engine_test.go` calls `ApplyCommand(..., true)` and checks lines, which both values of `live` mutate. Most command tests call `ApplyCommand` once. `StateAt` is also called from `TestUndoPop` and from `TestReplayUsesOwnDot`. Neither compares a `live=false` sequence’s lines and dot to `StateAt` of the same commands. That is why the split survived.

### The divergence the two paths produce

This was traced from the source during the discussion and confirmed with a throwaway run that was not committed and is not an in-tree test.

Start with `one`, `two`, `three`. `NewEngine` sets dot to 3. History is `1d`, then `a` with body `X`.

- `StateAt` (`live=true`, what the screen replays): `d` deletes line 1 but does not call `setDot`, so the replay dot stays 3. `a` defaults to that dot. `InsertBefore` clamps an address past the end and appends. Result: `two`, `three`, `X`, dot still 3.
- Sequential `ApplyCommand(..., live=false)` (what `w` writes, via `recomputeModified`): `d` sets dot to 1, the line that slid up. `a` inserts after line 1 and sets dot to 2. Result: `two`, `X`, `three`, dot 2.

Same session, command `2 d` on `one`, `two`, `three`, `four`: both paths produce `one`, `two`, `four`. That one is the space-as-`+1` parser bug, not a replay split.

The screen can show a buffer the next `w` will not write, and the next default address depends on which path last touched dot.

## Goals and non-goals

### Goals

- One apply operation. Previous state in, command string in, next state and an effects value out. Interactive editing, preview, and regeneration call it.
- The buffer pane shows the current node’s lines. For a command with no successful read, dot and marks are the ones `Apply` produced. After a tail-commit read, the stored lines, dot, and marks are the ones `perform` returned. The next command’s default address is that dot, on screen and on write.
- File and shell effects run only when a command is first committed at the tail. For a body command, that commit is the terminating `.`.
- Editing a command marks that node and every descendant stale. A node is recomputed only when landed on, from the new previous state. The tail is not eagerly replayed.
- Pruning drops stored line arrays, dot, and marks for most nodes and never drops command text. Regeneration of a non-stale pruned node matches the original apply.
- `u` remains “pop the last non-hidden command,” not a command stored in the list. Hidden `~/.vedrc` commands stay hidden and still participate in state.
- Keep `DiffLine` / `DiffRunes`, the address parser, substitute, global, the buffer edits in `commands.go`, the tcell UI, and the readline command-pane keys.

### Non-goals

- A new editor, a new command language, or a plugin surface.
- Ed compatibility work on the address parser. The space-as-`+1` behavior of `parseOne` (`2 d` deletes line 3) stays. Both paths already agree, so it is not a reason to keep the dual replay. A one-line parser fix can land on its own.
- The open `/foo` bug in `notes.txt`. A search address with no closing delimiter remains `unterminated regex`. Making ed’s “search ends at newline” behavior is out of scope.
- Line wrapping and `:set wordwrap`. Out of scope, left as the open note in `notes.txt`.
- Syntax-path and theme wiring. `syntaxConf` stays the hardcoded `/rool-drive/ved/syntax.conf` until something else changes it. `draw` keeps its hardcoded buffer and status colors. `:set lightmode` and `:set darkmode` keep calling `setLightMode`, which assigns the global `theme`. That write stays inside `Apply`. It is not an `Effect`, and walking above the command does not restore the previous palette, because the palette is not on `EditState`. Re-applying is idempotent. These are known leftovers, not this project.
- Smart completion (`notes.txt`). Out of scope.
- Changing Ctrl-Z suspend. `tcsetpgrpTo` stays as it is.
- An on-disk history, a multi-user model, or a metrics stack.
- Re-fixing the individual `notes.txt` items that are already marked done.

## Proposed design

### The list

Replace `History` + `Snapshots` + the replay fields on `Engine` with one list. A slice, not a pointer-linked list: `History` is already a slice, `u` already truncates it, and “previous” / “next” are `i-1` / `i+1`. The semantics are the linked list the Perl editor had.

A sentinel root holds the loaded file. It is not a command. It is always retained. Dot starts at `len(lines)`, including 0 for an empty buffer, matching `NewEngine`.

```go
// Proposed. Not in the tree.
type EditState struct {
    Lines       []string       // empty slice is an empty buffer; a pruned node has no EditState
    Dot         int            // 1-based; 0 means none
    Marks       map[byte]int   // absolute line numbers, copied per state
    LastRegex   string         // for // and for g// 
    Filename    string
    HMode       bool
    ShowNumbers bool
    StickyErr   string         // last error, uncleared by success; h reads it
    Msg         string         // status text this command produced
    Move        *MoveInfo      // non-nil only for m/t; see below
}

type QuitClass int

const (
    QuitNone       QuitClass = iota
    QuitWarn                 // plain q: warn once when the buffer differs from Saved
    QuitForce                // Q, q!, Q!
    QuitAfterWrite           // wq: quit only after the write effect succeeds
)

type EffectKind int

const (
    EffectWrite   EffectKind = iota // w, and the write half of wq
    EffectAppend                    // W
    EffectRead                      // r, e, E
    EffectShell                     // !
    EffectQuit
)

type Effect struct {
    Kind    EffectKind
    Path    string
    Shell   string
    Quit    QuitClass
    // Lines is the pure slice at the moment this write or append ran.
    // It does not include earlier reads in the same effect list.
    // perform writes these bytes. A later w can clobber a file e just loaded.
    Lines   []string
    // At is the gap before lines[At] in a pure []string, not the line itself.
    // 0 is the top. At == len(lines) appends. A read after 1-based line n
    // records At = n (today's r inserts after l2, so At = l2).
    // Each later buffer edit in this Apply remaps At into the post-edit
    // pure slice (see Apply). Surviving insert At values index next.Lines.
    // A Replace ends that translation.
    At      int
    Replace bool // e/E replace the buffer; r inserts at At
}

type Node struct {
    Text     string // one command, body included; never dropped
    Hidden   bool
    Open     bool   // header Enter stored the node; "." has not committed it
    Err      string // Apply error, or perform I/O or shell error; empty on success
    ShellOut string // last trimmed shell status from the one tail commit; prune keeps it
    State    *EditState
    Stale    bool
    Pin      bool // true after a successful read effect; prune will not drop State
}

type StateList struct {
    Root       EditState
    Nodes      []Node
    Cursor     int    // index being edited; len(Nodes) is the fresh line
    Saved      []string // lines last loaded or successfully written; see Modified
    WarnedQuit bool
}
```

A node is pruned when `State == nil && !Stale && !Open`. The command text is intact and the state can be rebuilt. `materialize`, Up, and Down use that predicate. An `Open` node also has `State == nil` and `Stale` false; it is not pruned, and regenerating it would apply the unfinished header and store a state `.` is supposed to replace. `Stale` means an ancestor command changed. A stale node’s old `State` is dropped at the moment it is marked, so paint cannot show it by accident. `Pin` is cleared when the node is marked stale. A pin is not a license to show a file image after the command that produced it has changed.

`LastRegex`, `Filename`, `HMode`, and `ShowNumbers` are on the state even though the Perl description named lines, dot, and marks. They are already mutated by apply, and regeneration is not identical without them. `//` and an empty `g//` read `LastRegex`. `H` is a toggle, so re-applying it against a global flips it every time a node is rebuilt; threading the bool makes apply a pure function of the previous state. `:set nu` is idempotent but walking back above it must restore the old gutter, so the value is stored rather than re-derived by a second walk. `f`’s filename has to be the filename a later `w` at the tail sees. `StickyErr` is today’s package-level `LastError`, which `TestHelpH` requires to survive a successful command. `h` reads the previous state’s `StickyErr`. None of these are a second replay.

`Move` is the same numbers `MoveInfo` stores today (`L1`, `L2`, `Dest`, `Copy`), computed inside the `m`/`t` arm and returned on the state. It is not glued onto `Engine` after an LCS, and the next apply does not have to remember not to clear it. Prune drops it with the rest of `State`. Regeneration recomputes it by applying the command, which is on the node.

### Apply

```go
// Apply does not write a file, read a file, or start a shell.
// A read returns EffectRead and leaves Lines equal to its input.
// Surviving EffectRead.At values are indexes into the next.Lines
// this call returns. perform splices those inserts into a copy of
// that slice. It does not re-parse the command to recover the address.
func Apply(prev EditState, text string) (next EditState, effects []Effect, err error)
```

`Apply` clones `prev.Lines` and copies `prev.Marks` before editing. It does not mutate the caller’s state. The existing switch in `applyCommand` is the implementation: `doSubstitute`, `doGlobal`, `Buffer.Delete`, `Buffer.InsertBefore` stay. They run on the clone.

`doGlobal` calls `Apply` for each inner command and appends that call’s effects. It has no `live` flag and it does not perform. Non-I/O inners (`d`, `s`, `a`, `c`, `m`, and the rest of the line-editing set) feed their returned lines to the next match, so the final slice includes those edits. An inner `w` or `W` stores, on the effect, a clone of the pure slice at that iteration, before later matches run. That clone does not include earlier reads in the same global. An inner `r`, `e`, or `E` leaves the lines equal to its input and returns `EffectRead` (`Replace` true for `e` / `E`, false for `r`). The file bytes are not inserted inside the match loop, so later matches do not see them. That is true on the tail-commit path too. Preview and regenerate discard the effects, so `g/pat/r` and a `G` response of `r` show no inserted lines. Today’s `live=false` global inserts before the next match. That difference is accepted, in this design and in PR 1: pure `doGlobal` may change `live=false` global reads and the bytes a later `w` in that global writes. Do not insert inside the match loop when `live=false`, and do not give `doGlobal` a performing callback. Global stays one pure `Apply`. It does not grow a second `live` flag.

`EffectRead.At` is the gap before `lines[At]`, not the line itself. The insert lands before `lines[At]`. `0` is the top. `At == len(lines)` appends. A read after 1-based line `n` records `At = n`, so the read sits after `lines[At-1]` and in front of `lines[At]`. Today’s `r` inserts after `l2`, so the recorded `At` is `l2`. `doGlobal` records that `At` from the address resolved against the pure slice the inner command saw.

`a`, `i`, `c`, and `d` are one buffer edit: a delete of a half-open line range `[delStart, delEnd)` plus an insertion of `ins` lines at `delStart`. Both indexes are into the pre-edit pure slice. `c` is `Delete(l1, l2)` then `InsertBefore(l1, body)` (`commands.go` around 351–357), so `delStart = l1-1`, `delEnd = l2`, and `ins` is the body length. When that edit happens after an `EffectRead` was recorded, remap that effect’s `At` from the pre-edit pure slice into the post-edit pure slice:

- if `At >= delEnd`, `At = At - (delEnd - delStart) + ins`. A pure insert has `delStart == delEnd`, so this clause shifts a gap at the insertion point by `ins` and the gap stays in front of its original successor. The third interval is empty.
- if `At < delStart`, or if `At == delStart` while `delStart < delEnd`, `At` is unchanged, including when `ins != 0`. The gap at the left edge stays after the surviving predecessor. `At == 0` stays at the top.
- if `delStart < At < delEnd`, the gap sat strictly inside the hole, in front of a line that was removed. Set `At = delStart + ins` (after the replacement, before the first survivor). `delStart + ins` is only this case.

A scalar `At + (ins - (delEnd - delStart))` is the wrong map. Lines `a b c d`, a read recorded at `At = 1` (the gap after `a`, in front of `b`), then `2d` (`delStart = 1`, `delEnd = 2`, `ins = 0`): `At == delStart`, so `At` stays `1`, still after `a`. The scalar delta yields `0`. `ins = 0` makes `delStart + ins` equal `delStart`; that coincidence is not the rule. Lines `foo`, `bar`, a read at `At = 1`, then `2c` with body `BAR` (`delStart = 1`, `delEnd = 2`, `ins = 1`): `At == delStart`, so `At` stays `1`, between `foo` and `BAR`. `delStart + ins` would be `2` and would append after `BAR`. `At == 0` and `1c` (`delStart = 0`, `delEnd = 1`, `ins = 1`) stays `0`.

`m` is two remaps, not one insert at `delStart`. The `m` arm (`commands.go` around 397–402) copies the block, `Delete(l1, l2)`, subtracts `l2-l1+1` from `dest` when `dest > l2`, and `InsertBefore(dest+1, moved)`. First remap the deletion with `ins = 0` (`delStart = l1-1`, `delEnd = l2`). Then, in that post-delete coordinate system, remap an insert of the block at the adjusted destination (`delStart == delEnd == dest`, `ins` equal to the block length). One pass that inserts the block at the original `delStart` leaves `At` in the pre-move layout while `next.Lines` have the block elsewhere, so the surviving address is not an index in `next.Lines`. `t` is a pure insert, `InsertBefore(dest+1)` only, and fits the empty-delete model. `s` assigns the substituted text onto the existing line inside `doSubstitute` and does not change indexes, so it does not remap `At`. `j` is the loop around 601–610: each iteration joins the next line into the previous one and `Delete`s that next line (`Delete(i+1, i+1)`, `i` from `l2-1` down to `l1`). Each iteration is its own `ins = 0` remap in the coordinate system the previous iteration left. It is not one replacement of the whole `[l1, l2]` span.

At the end of `Apply`, every surviving `EffectRead.At` is an index in `next.Lines`, the final pure slice. `perform` applies inserts to a copy of that slice. When several inserts share a coordinate system, apply them in descending `At` so earlier indexes stay valid. Equal `At` values apply in reverse record order.

A `Replace` (`e` / `E`) ends address translation. Reads recorded before the `Replace` are discarded when the `Replace` succeeds, because the file image replaces the buffer. That matches an `r`-then-`e` end state: the earlier insert is not spliced into the new file, and it is not what gets pinned. Reads recorded after a `Replace` in the same effect list are rejected. `Apply` sets `StickyErr` and does not append those reads. `perform` does not run them. Their `At` is not an index into the new file. `Apply` cannot know the new file’s length. Rejecting them does not fail the `Apply` return, so `perform` still runs the `Replace` and the effects recorded before it. Same pattern as `:set bogus`: `StickyErr` is set, and `err` stays nil unless something else failed. If the `Replace` itself fails at `perform` time, the earlier insert-reads were still in the pre-replace coordinate system; flush those, and pin the ones that succeeded.

Every inner `!` is its own `EffectShell`, and `perform` runs each of them in order. `Node.ShellOut` and `Msg` keep only the last trimmed status line, matching today’s overwrite of `LastMsg`. The trim is the one in the `!` arm: strip a trailing newline, take the last line if there are several, prefix `!`. Empty output sets the message to `!` and then prefixes another `!`, so the status is `!!`.

`addrParser`’s language stays, including the space-as-`+1` bug. The struct’s `*Engine` does not. It reads and writes the `EditState` being built. A `;` separator sets that state’s dot to the left address before the right-hand address is parsed (the `sep == ';'` arm in `parseRange`). A search address writes `LastRegex` on the returned state even when the command then returns an error. Those fields ride on the value `Apply` returns. A preview cannot change the parent node’s regex or dot.

`:set lightmode` and `:set darkmode` are the exception to “no process writes.” They still call `setLightMode` and assign the global `theme`. That is not an `Effect`. Walking above the node does not restore the old palette. See Non-Goals.

`live` is gone. Dot updates on every path, using today’s `!live` rules, which are the rules the write path already uses:

| Command | Lines | Dot afterward | Marks |
|---|---|---|---|
| `a` | insert body after `l2` | if body non-empty, `l2+len(body)`; else unchanged | copied |
| `i` | insert body before `l1` | if body non-empty, `l1+len(body)-1` | copied |
| `c` | replace `[l1,l2]` with body | if body non-empty, `l1+len(body)-1` | copied |
| `d` | delete `[l1,l2]` | `l1` if that line exists, else `len(lines)` | copied, not renumbered |
| `m` | move | last line of the moved block | copied |
| `t` | copy | `dest+len(copied)` | copied |
| `s` | substitute | `l2` | copied |
| `j` | join | `l1` (one-line `j` sets dot and does not change lines) | copied |
| `k` | unchanged | the marked line | `Marks[name] = line` |
| `p`, `n`, `l`, `=` , `z` | unchanged | the line those commands already set when `!live` | copied |
| `w`, `W`, `wq` | unchanged | unchanged | copied |
| `f` | unchanged | unchanged | copied; `Filename` updated when an arg is present |
| `r` | unchanged inside `Apply`; `perform` inserts into a copy of `next.Lines` at `Effect.At` | top-level success: `At+len(inserted)`, today’s `l2+len`, on the state `perform` returns. A read inside `g` / `G` / `v` / `V` does not change `next.Dot` | copied |
| `e`, `E` | unchanged inside `Apply`; a successful `Replace` replaces with the file | top-level success: `0`, as today, on the state `perform` returns. An inner read does not change the global’s dot | empty map after a successful replace, top-level or inner |
| `!` | unchanged; `Msg` is not set by `Apply` | unchanged | copied |
| `H` | unchanged | unchanged | copied; `HMode = !prev.HMode` |
| `h` | unchanged | unchanged | copied; `Msg = prev.StickyErr` |
| `g` / `v` / `G` / `V` | non-I/O inners only; reads do not insert here | the dot today’s `doGlobal` final `setDot` leaves, already on `next`. `perform` does not replace it with `At+len(inserted)` or with `0` | threaded through the inner applies; a successful inner `e` / `E` clears them on the state `perform` returns |
| `u` | not passed to `Apply`; the UI pops first | | |
| empty text, lone `.` | identity if called | unchanged | copied |

Marks stay absolute line numbers. Delete and insert do not renumber them and do not clear them. `'x` still fails with `no such mark` when the stored number is missing or out of range (`addrParser`, the `'\''` arm). That is today’s behavior; the difference is that the map is a property of the node, not `Engine.Marks` left behind by whichever replay ran last.

A top-level `e` / `E` keeps today’s `setDot(0)` and today’s lack of a modified-buffer warning. On a non-empty file, dot 0 makes the next default address fail with `no current line`. That is what the code does now for a top-level `e` / `E`. An `e` or `E` inside `g` / `G` / `v` / `V` does not replace the dot `doGlobal`’s final `setDot` already put on `next`. The PR 1 adapter’s `setDot(0)` is that same top-level limit. This rewrite does not “correct” it toward ed. What it does stop doing is `e.Hist = History{Cursor: 0}` from inside a replay. The node list is the history. `e` is a normal node whose stored lines are the file that was read at the tail commit. Arrow up shows the buffer from before `e`. Arrow down shows the stored lines and does not read the file again.

The `1d` then `a` case under this function, on `one` / `two` / `three`:

1. Root dot is 3.
2. `1d` deletes line 1 and sets dot to 1. Lines are `two`, `three`.
3. `a` with body `X` defaults to dot 1, inserts after that line, sets dot to 2. Lines are `two`, `X`, `three`.

Screen and write both hold that result, because there is no second call with a different dot policy.

```mermaid
sequenceDiagram
  participant UI
  participant List
  participant Apply
  UI->>List: commit "1d" at tail
  List->>Apply: prev lines one,two,three dot 3
  Apply-->>List: lines two,three dot 1, no effects
  UI->>List: commit "a" plus body X at tail
  List->>Apply: prev dot 1
  Apply-->>List: lines two,X,three dot 2, no effects
  Note over UI,List: paint and w both read node 1
```

### Who performs effects

`perform(node, next, effects) EditState` is the only function that touches the filesystem or the shell. It returns the `EditState` that is stored. The caller assigns that value to `node.State` before considering the node done: before the node is treated as committed, before quit is honored, and before the tail-commit prune. The returned value starts as `next` and then has successful read splices, the post-read dot, and, for a successful `Replace`, cleared marks and the filename applied. An insert keeps the copied marks and the previous filename. `Pin` refers to those lines, not to `Apply`’s pre-read lines. It is called from exactly two UI sites, both of which are the first commit of a finished command at the tail: Enter of a non-body command on the fresh line, and the terminating `.` of an `Open` body (append mode, or `editingBody` on a node that has never been performed). Startup included. `-e` and `~/.vedrc` commit at the tail before the screen starts, so a `!` or `w` in those files runs once, which is what `commit` does today. Header Enter, keystroke preview, edit of an already-committed node, up-arrow, and down-arrow call `Apply` and drop the effects. They do not call `perform`.

`perform` walks the effects in the order `Apply` returned them and stops at the first I/O or shell error. It edits a copy of `next.Lines`. Insert-reads that still share that copy’s coordinate system are applied in descending `At`, and equal `At` values in reverse record order, before that stop and at the end of a walk that did not end in a successful `Replace`. A successful `Replace` discards insert-reads recorded before it instead of splicing them. The UI appends the node with `State` set to the returned value and only then honors a quit class. Quitting does not skip the append.

- `EffectWrite`: write `Effect.Lines`, joined with newlines plus a trailing newline, mode `0644`, to `Path` or the state’s filename. `EffectWrite.Lines` is the pure slice at the moment the inner command ran. It does not include earlier reads in the same global. A `w` after an earlier `r` or `e` in the same effect list writes that snapshotted pure slice, and can clobber a file `e` just loaded. That is accepted. Do not “fix” it by inserting inside the match loop or by giving `doGlobal` a performing callback. Global stays one pure `Apply`. On success, set `Saved` to those lines.
- `EffectAppend`: append those same bytes. Does not change `Saved`. Today’s `W` arm does not clear `Modified`. `recomputeModified` then forces its local `mod` false for any text with prefix `w`, including `W`, including a failed write. The new rule follows the arm, not the prefix check. The same prefix check treats `e` as clearing the flag and does not treat `E` as clearing it, because `E` does not have prefix `e`. A successful `E` therefore stays dirty today even though the arm set `Modified` false, and a failed `e` becomes clean today even though the read never happened. Under `Saved`, a successful `E` is clean and a failed `e`, `E`, or `r` leaves `Saved` alone. `r` never matched the prefix and stays dirty when it succeeds in changing lines; that part already matches the `r` arm.
- `EffectRead`: read `Path`. Do not re-parse the command and do not clear `Nodes`. On failure, do not `Pin` this read and do not update `Saved`. Flush insert-reads already held, descending `At`, equal `At` in reverse record order, into the state being returned, and `Pin` if one of those earlier reads succeeded. Then stop. On success, if `Replace`, discard held inserts, replace the lines with the file, clear marks, set the filename, set `Saved` to the new lines, and `Pin`. The pin is the file image. If this `Replace` is a top-level `e` / `E`, set dot to 0. If it is inside `g` / `G` / `v` / `V`, leave `Dot` as `next` already has it. If not `Replace`, hold `(At, bytes)`. That `At` is an index in `next.Lines`. `Pin` once the flush writes those bytes into the returned state. A top-level `r` then sets dot to `At+len(inserted)`. A read inside `g` / `G` / `v` / `V` does not override the dot `doGlobal`’s final `setDot` already put on `next`.
- `EffectShell`: run `/bin/sh -c` once, unless an earlier effect in this list already failed. Store the trimmed output on `Node.ShellOut` and on `Msg`, using the trim above, including `!!` for empty output. The node keeps the last shell that actually ran. A non-zero status with empty output is an error, as today, and stops the walk before that empty status overwrites a previous line.
- `EffectQuit`: record the class. Do not exit inside the walk. For `QuitAfterWrite`, the class quits only when the `EffectWrite` in this list succeeded. `Apply` cannot see `Saved` or `WarnedQuit`; it only sets `Quit`.

Quit classes, which a bool cannot separate (`q` and `wq` are both non-force):

- `QuitWarn`, plain `q`. The node is stored. If the lines being shown differ from `Saved` and `WarnedQuit` is false, set `WarnedQuit`, set `Msg` and `StickyErr` to today’s warning text (`warning: buffer modified (use Q to force); q again to quit`), and do not quit. If already warned, or the lines match `Saved`, quit. This is not an I/O error.
- `QuitForce`, `Q` / `q!` / `Q!`. The node is stored. Quit, modified or not.
- `QuitAfterWrite`, `wq`. Quit only if the `EffectWrite` in this list succeeded. Do not apply the modified-buffer warning. `TestWQ` is the success path. A failed write follows the error rule and does not quit. `commit` today honors `QuitRequested` before it looks at a `q` string; the class is what keeps that order without treating `wq` as `QuitWarn`.

Failure policy, matching today’s “the node is already in the pane”:

- Append the node whether `Apply` or `perform` failed. A failed `w`, a warning `q`, and an unknown command all stay.
- Non-nil error from `Apply`: store `next` and do not `perform`. A `g` / `v` / `G` / `V` that errors on a later match has already changed `next.Lines` for the earlier non-I/O matches; those lines are the stored state. Set `Node.Err` and `StickyErr` from the error.
- Nil error from `Apply`: call `perform` and store the `EditState` it returns, assigned to `node.State` before the node is done. That value includes successful splices even when a later effect in the same list errors. A nil `Apply` error can still have set `StickyErr`. `:set bogus` does that today, and `handleExCommand` does not fail the `ApplyCommand` return (`commands_test.go`). `Node.Err` stays empty unless `perform` sets it. A read rejected because it was recorded after a `Replace` is this case: `StickyErr` is set, the read is absent from the effect list, and `perform` still runs.
- I/O or shell error from `perform`: set `Node.Err` and `StickyErr`, do not quit. Store `perform`’s returned state anyway. Do not update `Saved` for the effect that failed. `Saved` updates that already happened for an earlier successful write or replacing read in the same list stay; they describe bytes already on disk or a buffer already replaced. Do not `Pin` a read that failed. If an earlier read in the same list succeeded, `Pin` stays set on that returned state, because those spliced lines (or the file image, after a successful `Replace`) are no longer a function of the command text and prune must not drop them. A failed `Replace` does not discard the inserts recorded before it; those stay flushed and pinned when they succeeded.
- A later successful command copies `StickyErr` forward and stores an empty `Node.Err` on the new node. The failed node’s `Err` is left alone. `h` reads `StickyErr`. That is `TestHelpH`: a successful `p` does not clear the previous error.

`q` / `Q` logic leaves `applyCommand`. The UI is the only place that quits.

### Operations

Three UI cases are decided before `Apply` and never call it:

- Fresh-line text empty, or a lone `.`: return. Do not append. Do not `perform`. `Apply("")` and `Apply(".")` are identities, but only as the description of a blank placeholder in the middle of the pane. A prompt `.` must not become a node, or `perform` would treat it as a command. Today’s `commit` already returns for those two strings when `Cursor == len` (the checks before append).
- `u`, on the fresh line or on any other node: the same pop. Truncate the slice at the last non-hidden node, the cut `commit` makes today when the cursor is on the fresh line (`Cmds = Cmds[:i]`). Do not call `Apply`. Do not store the text `u`. Do not splice. Hidden `~/.vedrc` commands are a prefix, so this drops the last visible command and anything after it. The new tip was computed before the dropped command and is not stale. No effects run. Today a `u` in the middle falls through into the splice and would replace that node’s text with `u`. That stops. There is still no undo stack. When the pop drops the `Open` node or the node `editingBody` is on, clear `appendMode`, `editingBody`, and `appendIdx` in the same step. The next keystroke must not preview `Text + "\n" + line` against a node the pop removed.

**Commit of a non-body command at the tail.** Cursor is `len(Nodes)`, `cmdTakesBody` is false, and the text was not rejected above. Materialize the parent (the last node, or the root). `Apply`. On a nil error, `perform` and store the `EditState` it returns. On a non-nil `Apply` error, store `next` and do not `perform`. Append the node either way, with the failure policy above, and assign `node.State` before the node is considered done. `Open` is false. `Stale` is false. `Pin` follows the read rule in that policy and refers to the lines on that stored state. Hidden is `UI.quiet`, still set only around `~/.vedrc`. Cursor stays at `len`. Reset the edit buffer to empty, then run the tail-commit prune. The reset is what makes the fresh line empty, so the prune exempts `Nodes[len-2]` before the first `draw`. A pass that ran while `editLines` still held the command just entered would not treat the prompt as empty and would drop the diff parent. The `.` that closes an `Open` body uses this same sequence after its `Apply` and `perform`: store the returned state, reset the edit buffer, then prune.

**Body collection.** One node is one command. The body lives in that node’s `Text`, newlines included, which is what append mode already stores and what `ApplyCommand` already splits. `foldBodyEntries` is deleted. `cmdTakesBody` remains only the UI test that Enter opens a body. Apply does not call it. `/foo/a` still does not open a body. A following command is a following node and is never swallowed into a body. The mode is today’s `appendMode` / `editingBody` pair plus `Node.Open`.

- Header Enter on the fresh line, `cmdTakesBody` true, not already `editingBody`: append one node, `Text` = the header line, `Open` = true, `State` = nil. Do not `Apply` to store a result. Do not `perform`. Return to a fresh edit line in `appendMode`. This is the early return in `commit` around the `cmdTakesBody` branch. A `!` or `w` typed later as a `g` / `G` / `v` / `V` response has not run.
- Keystrokes in `appendMode` preview `Apply(parent, Text + "\n" + pendingLine)` when the pending line is non-empty, otherwise `Apply(parent, Text)`. Discard effects. The pending line is not parsed as its own command. That is the substitution `previewBuffer` already does for a body line in progress, and it is what e2e tests 1–3 require (`+ NEW1` while typing, the line once after `.`).
- Further Enter in `appendMode`, text not a lone `.`: append `"\n" + text` onto that same `Text` and return. No new node. No `perform`.
- Lone `.` in `appendMode`: drop the dot. Clear `Open`. `Apply` the finished `Text` to the parent. On a nil error, `perform` and store the `EditState` it returns; on a non-nil `Apply` error, store `next`. Assign that state before the node is done, then reset the edit buffer and prune, the same tail-commit sequence as a non-body commit. The `.` is not a node. This is the only `perform` for that command. Effects inside the body, including `!` and `w` in a `g` / `G` / `v` / `V` response, run here, once, not at the header Enter and not as a later edit.
- Up during `appendMode`: if the in-progress line is non-empty, fold it into `Text` first. Clear `appendMode`, set `editingBody`, move the cursor onto the open node. Do not `perform`. e2e test 6 is this fold.
- `editingBody` Enter, line not a lone `.`: insert a newline into the edit buffer, as `handleKey` does today. Do not splice. Do not `perform`.
- `editingBody` Enter, lone `.`: drop the dot line. If the node is `Open`, close it with the same `Apply` + `perform` as append-mode `.`, and store the `EditState` `perform` returns. That is still the first commit. If the node is not `Open`, it is an edit: replace `Text`, mark this node and every descendant stale, drop their state, `Apply` to the parent, discard effects, store `Apply`’s `next` on this node, clear `Stale` only here. Do not splice in either case. Leave the following node where it is.
- Enter in the middle of the pane on a non-body command: replace that node’s text, splice one blank node under the cursor, mark the suffix stale, do not replay it, do not `perform`. The blank text is empty. `Apply("")` is the identity used if that placeholder is applied later. It is not pinned and it runs no effects. This is the only blank splice. Lone `.` while `editingBody` is set does not take this path. Today it does: `handleKey` sets `editingBody` false and then calls `commit` (`main.go` around 446–460), and `commit` sees `Cursor < len` and splices a blank `Command`. Non-dot `editingBody` Enter returns before that splice (`main.go` around 462–470). The new code must not splice on lone `.`. It applies the `Open` or edit rule and leaves the following node where it is.
- Enter in the middle that turns a non-body node into a body command (`cmdTakesBody` becomes true while `editingBody` is still false): do not splice. Do not set `Open`. This path never `perform`s. Replace `Text`, mark the suffix stale, set `editingBody` so later Enters extend this node. A later `.` is the edit rule above and discards effects. The node was already performed; `Open` stays false.

**Preview of a non-body line.** No node is inserted. `Apply(parent, editBuffer)`, effects discarded. Parent is the tip when the cursor is on the fresh line, and node `i-1` (or the root) when the cursor is on node `i`. Do not use this shape for an `appendMode` keystroke; that preview includes the header and the body so far. A preview error does not replace the committed node’s `StickyErr`. This replaces `StateAtPreview`.

**Edit committed onto an already-performed node `i`.** Down-arrow leaving the node, or `editingBody` `.` when `Open` is false. If the text is unchanged, the suffix is left alone.

1. Replace `Text`.
2. Mark node `i` and every descendant `Stale`, set their `State` to nil, clear `Pin` and `ShellOut`.
3. Materialize `i-1` if it was pruned. It is not stale; the edit is at `i`.
4. `Apply` the new text, discard effects, store `Apply`’s `next` on `i`, clear `i.Stale`. This path does not call `perform`, so the stored lines are `next.Lines`.
5. Show `i`. Do not walk `i+1` onward. Do not `perform`. An edit of a `g` / `G` body therefore does not re-run a `!` or `w` that ran at the original `.`.

**Down-arrow.** Down clears `editingBody` only when the cursor actually leaves the node (`historyDown` / `historyUp`). A Down that only changes `editRow` keeps the flag, unlike `handleKey` today, which clears `editingBody` on any Down and then may only move inside the body (`main.go` around 353–363). Up inside the body already leaves the flag set. If the edit buffer changed the node being left, and the cursor is leaving that node, run the edit operation first, unless that node is `Open`: then update `Text` from the edit buffer and do not `perform`. Then move the cursor, skipping `Hidden` nodes the way `historyUp` / `historyDown` already do. Landing on a node whose `State` is non-nil and `Stale` is false shows it with no apply. Landing on a stale node, or on a pruned node (`State == nil && !Stale && !Open`), regenerates. Do not regenerate an `Open` node. Do not `perform`. After the landing node and the diff parent are materialized, run the prune pass. Prune is not part of `draw`.

**Up-arrow.** Show the previous non-hidden node, regenerating it if it is pruned (`State == nil && !Stale && !Open`) or stale. Do not regenerate an `Open` node. Do not `perform`. Append-mode Up is the fold above, not this step. After the landing node and the diff parent are materialized, run the same prune pass as down-arrow and as tail commit.

**Regenerate.** Only a pruned or stale node. Pruned means `State == nil && !Stale && !Open`. `materialize` uses that predicate. Do not regenerate an `Open` node: the pane uses the body-preview rule until `.` commits it, and applying the unfinished header would store a state `.` is supposed to replace. Find the nearest ancestor with `State != nil && !Stale`, or the root. `Apply` each intervening command, discarding effects, until the landing node. Store the result only on the landing node. Do not retain the intermediates.

If the landing command is `!` and `ShellOut` is non-empty, set the stored `Msg` from `ShellOut`. That is what `draw` reads, including when prune had dropped `State` and left `ShellOut`. `Apply` of `!` does not set `Msg` and does not run the shell. If an ancestor edit cleared `ShellOut`, set `Msg` to the fixed string `not re-run`. Do not execute.

Navigation is one node at a time. The node just left was materialized, so the usual step is one `Apply`. Storing every intermediate would undo a prune as soon as the cursor walked a gap, which is why the prune pass runs at the end of the arrow, once the landing node and the diff parent are on the exempt list. The every-16 ancestors bound a jump across a pruned, non-stale gap to 16 applies. A stale suffix is not a jump: the edited node was just stored, and each down-arrow applies one command to it. There is no jump-to-end, and this design does not add one.

```mermaid
flowchart TD
  root[root EditState: file as loaded]
  n0[node 0]
  n1["node 1: text kept, state pruned"]
  n2["node 2: tip, state retained"]
  root --> n0 --> n1 --> n2
  header["header Enter of a, i, c, g, G, v, V"] --> open["append one Open node, no perform"]
  keys["body keystroke"] --> prevBody["Apply parent, header plus body so far, discard effects"]
  dot["lone ."] --> perf["Apply finished text, perform once, clear Open"]
  mid["Enter on a non-body command in the middle"] --> splice["splice one blank node, no perform"]
  arrow["Up or Down"] --> mat["materialize landing node and diff parent"]
  mat --> prune["prune pass, same exemptions as after tail commit"]
```

### What the pane shows

`draw` stops calling `previewBuffer`. It materializes the state it is about to paint and that state’s parent.

The diff pair is deliberate, including at the empty prompt. Today an empty fresh line diffs the timeline against itself: `base = StateAt(len)` and `StateAtPreview` for `i >= len` with an empty edit returns `StateAt(len-1)`, the same commands, so after Enter the red and green marks clear. The new pane does not do that. An empty fresh line shows the tip against its parent (`Nodes[len-2]`, or the root when there is one node). The last command’s diff stays on screen while the user sits at the prompt. That is a visible change at the tail, not only in the middle of the list. In the middle, the pair is also this node against its parent, not this prefix against the final timeline.

`test/test_e2e.py` does not lock the cleared diff. Test 3 counts `NEW1` once, test 5 checks the status text `moved 1-3 after 4`, test 9 checks that `three` is still present after `2d`. None of them assert that highlights disappear after Enter. Those checks should keep passing. Test 1’s `+ NEW1` is the append-mode preview, which is parent against `Apply(parent, header plus body so far)`, not tip against parent.

Character-level substitute highlighting stays on `DiffRunes`. While the edit buffer is non-empty, `editIsSub` still looks at that buffer. At an empty fresh line the edit buffer is empty, so the test is the tip command’s text, not `currentEdit()`. A committed `s` keeps the character diff for as long as the tip-versus-parent line diff stays up. `overlayMove` recolors `m` / `t` from `Move` on the state being shown. `Engine.LastMove` is deleted. `TestOverlayMove` stays.

Deletion rows keep the parent’s line numbers. Other rows use the current state’s numbers. The dot highlight and the scroll anchor use that state’s `Dot`.

Status is one rule, in order:

1. The preview error, when the edit buffer differs from the committed text and the preview `Apply` returned an error. An empty fresh line does not differ. `appendMode` differs when the pending line is non-empty.
2. Otherwise `Msg` of the state being shown. While the edit differs, that state is the preview. Otherwise it is the cursor node, or the tip when the cursor is the fresh line. `m`’s `moved 1-3 after 4` is this `Msg`, which is why it survives Enter. `H`’s `error messages on` / `error messages off` is this `Msg`, not a separate channel.
3. Otherwise the filename summary (name, modified mark, counts), as `draw` builds today when `LastMsg` is empty.

The status is red when the text shown equals that state’s `StickyErr`, or when the committed node’s `Node.Err` is set. A preview error is red. `vedlog`’s draw line logs this same status text, plus the shown line count and dot.

A materialized `!` shows `ShellOut` because regenerate copied it into `Msg`. After an ancestor edit cleared `ShellOut`, the status is `not re-run`. The command pane still hides `Hidden` nodes and still renders a multi-line `Text` as a first line plus `>` body lines.

### Modified

`Saved` is the line slice last synced with the outside world: the file loaded at startup, the lines of a successful tail-commit `w` or `wq`, or the lines of a successful tail-commit `e` or `E`. `W` does not update it. `Modified` is true when the lines currently shown (the materialized cursor node, or the pending preview while typing) are not that slice. Comparison is length plus per-element string equality. It is not a walk of the command list.

`q` reads the flag. There is no `recomputeModified`. Consequences, stated so they are not surprises:

- Arrowing onto an old node whose lines differ from `Saved` makes `q` warn. The warning answers “do the lines on screen match what we last loaded or wrote?”
- A failed `w` does not update `Saved`. A successful `E` does, so it is clean. Today the prefix check in `recomputeModified` leaves a successful `E` dirty and clears the flag on a failed `e`. A failed `e`, `E`, or `r` leaves `Saved` alone. A successful `r` changes lines, so the comparison goes dirty, which matches the `r` arm. See Who performs effects.
- An uncommitted preview that changes lines shows modified, because those are the lines on screen. Committing or abandoning the edit moves the flag with the lines.

`Engine.Modified` as a bool updated inside individual command arms, then overwritten by a full replay, is deleted.

### Pruning

Pruning is a walk over the list. It runs after a tail commit (the moment `MaybeSnapshot` runs today: ordinary Enter, the `.` that finishes a body, and `u`) and after Up or Down, once the landing node and the diff parent have been materialized and are therefore exempt. On a tail commit the pass runs after the edit buffer has been reset to empty, so the fresh line is empty and `Nodes[len-2]` is exempt before the first `draw`. It does not run from `draw`. The same pass and the same exemptions run in all three places. A walk must not retain every visited node until the next Enter. That would be the “store every state” alternative for the rest of the process whenever the user stops committing. Dropping `State` on an `Open` node is forbidden: `Open` is in the exempt set, and `Open` is excluded from the pruned predicate, so a later arrow does not rebuild it.

Drop `State` on a node unless one of these holds:

- it is the tip
- it is the cursor node, when the cursor is on a node
- it is the diff parent `draw` will actually use. When the cursor is on node `i`, that is `i-1` (or the root). When the cursor is the fresh line and the edit is empty, the cursor is not a node; the pair is the tip and `Nodes[len-2]` (the root, when fewer than two nodes exist). `len-2` is not “the cursor’s neighbor.” The tip is `len-1`, which is already exempt, and the neighbor of a cursor at `len` is only that tip.
- either adjacent index of the cursor node, when the cursor is on a node, so one arrow step stays inside the exempt set
- its index is a multiple of `retainEvery`
- `Pin` is set
- `Open` is set (the body is not finished; there is nothing to rebuild from yet, and the text is still changing)

Never drop `Text`, `Hidden`, or `ShellOut`. Never drop the root. `retainEvery` defaults to 16, the current `snapEvery`. That number is an implementation default, not a product setting and not a flag.

`r`, `e`, and `E` are pinned only when a read effect succeeded during `perform`. The pinned lines are the `EditState` `perform` returned: the spliced inserts, or the file image after a successful `Replace`, not `Apply`’s pre-read slice. Those lines are not a function of the command text. A later prune must not force a regenerate that would either re-read (forbidden) or show the parent buffer (wrong). Editing the command marks the node stale and clears the pin; the stored file image is then discarded on purpose. Landing on it applies without performing, leaves the parent lines, and sets `Msg` to `not re-read`. Loading a file is done by committing `e` or `r` at the tail, or by the `.` that finishes a body whose command reads. `not re-run` is only the shell status, below.

`w`, `W`, `wq`, and `!` do not change lines. They are prunable. Regenerating them discards `EffectWrite` and `EffectShell`. `ShellOut` is not on `State`, so it survives, and materialize copies it into `Msg`. Editing the `!` text clears `ShellOut` with the stale state. The regenerated status is `not re-run`, not a second execution.

The pass at the end of Up or Down drops the landing states the arrow just stored, except the exempt set. That is what keeps the bound across navigation, not a later commit the user might never make.

### Memory and cost

Estimates, not measurements. `Clone` shares string bytes. A retained state costs the slice header (24 bytes on amd64) plus one string header per line (16 bytes). It also copies `map[byte]int`. The key is a byte, so the map is at most a few hundred entries and does not change the order of the line-header cost. A 1 MiB file of ~50-byte lines is about 20 000 lines, so one retained state is about 320 KiB of line headers, plus that small map. One thousand commands with every state retained is on the order of 320 MiB of headers, plus any line strings a substitute replaced. After the prune pass, what remains is every 16th node, the tip, the cursor node when there is one, the diff parent (`Nodes[len-2]` at an empty prompt), the cursor’s adjacent indexes, `Open` nodes, and pins. For the 20 000-line file that is on the order of 20 MiB of headers, and unreferenced line strings become collectable. The bound holds while the user only arrows. It does not wait for the next tail commit. That is why “store every state and never prune” is not the design even though Go’s string sharing makes a notes file look free.

Time: the steady state at an empty prompt is zero applies. Tail-commit prune runs after the edit buffer is reset to empty and exempts the tip and `Nodes[len-2]`, so the first `draw` after Enter does not rebuild the diff parent, and neither does the next paint. A keystroke in the edit buffer is one apply of the pending text, effects discarded. One arrow onto a retained non-stale node is zero applies, then a prune walk that only nils pointers. One arrow onto a pruned node is at most `retainEvery` applies, and the usual case (the parent was the node just shown, and it is exempt) is one. An edit does one apply of the edited command and none of the suffix. `DiffLine` is unchanged, including the cutoff at 4 000 000 cells (`diff.go`) past which it uses a common prefix and suffix. Two large buffers already take that path today.

## API and interface changes

Deleted, with their callers:

- `Engine.StateAt`, `Engine.StateAtPreview`, `Engine.MaybeSnapshot`, `Engine.Snapshots`, `Engine.Replay`, `Engine.CurLine`, `Engine.LastMove`, `Engine.PreviewErr`, `Engine.Base` as a replay origin (the root state replaces it)
- `UI.recomputeModified`, `UI.previewBuffer`’s two-replay body, `foldBodyEntries`
- the `live bool` on `ApplyCommand`, `doGlobal`, and `handleExCommand`
- the package-level `LastError` (moved to `StickyErr`; `h` and the status line read the state)

`MoveInfo` stays as a value on `EditState`. `overlayMove` stays. `DiffLine`, `DiffRunes`, `doSubstitute`, `doGlobal`, and `Buffer` stay. `addrParser` stays as a language. Its `*Engine` field becomes the `EditState` under construction, as Apply describes. `:set lightmode` / `darkmode` stay a global `theme` write inside `Apply`, not an `Effect`.

`UI.commit`, `historyUp`, `historyDown`, `loadCurrent`, and `draw` stay as the screen’s entry points and call the list operations above instead of the replays. `cmdTakesBody` stays as a collector heuristic. `appendMode` and `editingBody` stay, with the body-collection rules in Operations. `vedlog` stays.

External tests that call `ApplyCommand(b, e, text, live)` get a temporary adapter in PR 1 so they keep compiling. The adapter is deleted when the callers move to `Apply`. No exported API exists today (`package main`); this is an internal signature change. The adapter preserves the `live` split for top-level commands, dot write-back, shells, and the `e` / `E` history wipe. It does not preserve today’s `live=false` match loop for reads inside `g` / `G` / `v` / `V`, or the bytes a later `w` in that global writes. Those follow the pure `doGlobal` rule in Apply, which is the model PR 2 keeps. “`live=true` does not copy dot” is not the rule. Dot is copied on `live=true` exactly where today’s code calls `setDot` outside `if !live`. The write-back table is in PR 1 and is part of this interface.

## Data model changes

There is no file format and no migration. History lives in memory for one process. Startup still reads the file once into the root state, runs `-e` if given, then runs `~/.vedrc` as hidden tail commits.

In-session, the dual structures go away in one cut (PR 2), not by dual-writing. Old snapshots are not converted; they do not survive a restart today either.

`e` / `E` no longer replace that in-memory list with a new empty history. Sessions that depended on `e` discarding commands will still have those commands in the pane, above the `e` node. The buffer after `e` is the file that was read. That is a behavior change, called out again under Key Decisions. It is required by “the list is the state”: the current assignment deletes the list from inside the function that is walking it.

## Alternatives considered

### 1. Keep the Rool replay and fix the known bugs

The smaller diff. Make the `live=true` path update dot the way `live=false` already does, so `1d` then `a` agrees. Stop `!` (and `H`) from running on the display path. Save and restore `CurLine`, `Marks`, and `LastRegex` around `StateAt`. Fix the space-as-`+1` loop in `parseOne`. Those are real bugs and the patches are local.

This was rejected. After those patches there are still two walks: `StateAt` for the pane, `recomputeModified` for the flag and for actual file I/O. `LastError` is still a package global that every replay has to remember to put back. Marks are still one map. `e` can still replace `Hist` while `recomputeModified` ranges over it. Bodies are still two representations glued together by `foldBodyEntries`. And the next command is still free to update the buffer on both paths and dot on only one — that is how `a`, `i`, `c`, `d`, `m`, `t`, `s`, `j`, `k`, `p`, `n`, `l`, `=`, and `z` are written today. The `live` comment already does not match the `!` branch. A flag with two callers and three meanings will grow a fourth the next time a command needs to do something only sometimes. The bugs are structural. Patching them keeps the structure.

### 2. Store every state and never prune

Also a real design, and it is simpler than pruning. One apply, states stored on the nodes, no regenerate, no pin set, no “did prune drop the diff neighbor” bug. Go string sharing means a notes-sized file costs a slice header per command, which is nothing. The command tests would be easy to explain.

Rejected as the steady state. It is not the editor that was described, and it does not bound memory for the megabyte files the pruning was built for. The estimate above is hundreds of megabytes of slice headers after a long session on a 1 MiB file, and it grows without a limit for the life of the process. PR 2 may temporarily retain every node, because that is the simplest way to switch the pane over before prune exists. PR 3 is what makes the bound real. Stopping at PR 2 would be choosing this alternative; the plan does not stop there.

### 3. Eagerly replay the whole tail on every edit

On each committed edit, re-apply every following command immediately and refresh every stored state. The pane can then show any node without a stale case, and “what does the final buffer look like” is always known.

Rejected. The cost is proportional to the suffix on every edit, which is the cost `StateAt` already pays on every paint and the cost the discussion was trying to get rid of. It also puts effectful commands in the suffix on a path that runs constantly, which is how `!` ended up inside `draw`. The Perl editor applied the edited command to the previous state and rebuilt a later node only when you moved onto it. Lazy invalidation matches that. One-step navigation makes the lazy version one apply per arrow, not one apply per suffix.

## Security and privacy

This is a local single-user editor. There is no account, no daemon, and no authentication model, and this design does not add one.

The threat is `!`. The current display path runs every historical `!` through `/bin/sh` on every redraw, twice when both replays include it, and runs a `!` that is still only in the edit buffer because `StateAtPreview` applies that text with `live=true`. The mitigation is the effects rule: the shell runs only inside `perform`, and `perform` runs only for the first commit of a finished command at the tail (non-body Enter, or the `.` that closes an `Open` body). Walking back, regenerating a pruned node, previewing a keystroke, the header Enter of a body, and editing an old `!` do not call `exec`. The stored `ShellOut` is the record of the one run. A `!` in `~/.vedrc` or in `-e` runs once at startup because those are tail commits. That is existing startup behavior.

`w`, `W`, and `wq` write an arbitrary path the command names, with the process’s permissions. They already do. The same rule limits them to the first tail commit, so moving onto an old `w` cannot clobber the file a second time. A regenerate that called `Apply` and then ignored the “do not perform” rule would reintroduce both bugs. The risk section treats that as the highest-severity implementation hazard. `Apply` itself does not import `os/exec` or call `os.WriteFile`. The I/O stays in `perform`.

Command text, shell output, and file contents stay in the process. Prune drops line slices so the GC can reclaim them. Nothing is sent anywhere. `VEDLOG` still appends to a path the user chose; do not write shell command lines to it at a higher volume than today’s key log without thinking about what lands on disk. Logging the effect kind and the path, not the full shell script, is enough.

## Observability

`vedlog` in `main.go` already appends a line to the file in `$VEDLOG` when the variable is set. `draw` and `handleKey` already log through it. Keep that. Do not add a metrics package, a trace span, or a second logger.

Log, at one line each:

- `perform`: effect kind, path for file effects, and the error if any. For `EffectShell`, log that it ran, not the script.
- `materialize`: node index, whether the state was retained, and the gap length when it was not. A gap over `retainEvery` on a non-stale node means the kept-ancestor invariant broke.
- edit: the index that was marked stale and the length of the suffix that was invalidated, not every node.

The existing draw line (preview length, cursor, command count) is retargeted at the line count and dot of the state being shown, and at the status text chosen by the rule in What the pane shows. When something runs twice or a write happens on an arrow key, this log is how it is seen.

## Risks

| Risk | Severity | Mitigation |
|---|---|---|
| Regeneration, preview, header Enter, or edit calls `perform`, so an old `!` or `w` runs again. Data loss or repeated shell execution. | High | `Apply` returns effects and does no I/O. `perform` is called only for a finished tail commit: non-body Enter on the fresh line, and the `.` that closes an `Open` body. PR 3 test: build a list containing `!`, prune the node, materialize it, assert the shell was not executed. Same shape for `w` against a temp path. |
| An edit in the middle leaves a stale suffix, and the pane or `w` treats a cached tail as current. The user writes the wrong buffer. | High | Marking stale nils `State`. `draw` and tail-commit `w` materialize the node they use and refuse a nil state. There is no `Engine` buffer parallel to the list. The modified flag is computed from the lines just shown, not from a bool left by a previous replay. |
| Prune drops the parent the diff needs, or drops an `r`/`e`/`E` node whose lines cannot be rebuilt without reading. Wrong red/green marks, or a silent empty read. | Medium | Prune exempts the tip, the cursor node, the diff parent (`Nodes[len-2]` at an empty fresh line), the cursor node’s adjacent indexes, every 16th node, the root, `Open` nodes, and `Pin`. The same pass runs after Up, Down, and tail commit. Diff still materializes the parent if it is missing before calling `DiffLine`. Read nodes are pinned only after a successful read effect. A test rebuilds a pruned gap and compares lines, dot, and marks to the unpruned apply. |
| Command bodies drift back into two representations: newlines in one `Text`, and following history entries folded by a helper. Or header Enter performs an empty body and each typed line is parsed as its own command. That was the double-shown append and the `c` panic, and it is what a literal reading of “every Enter performs” would do. | Medium | One node, one string. Delete `foldBodyEntries`. Header Enter inserts one `Open` node and does not `perform`. Preview applies header plus body so far. `.` is the only `perform`. `editingBody` Enter does not splice, including lone `.`, which today calls `commit` and splices. Apply never looks at the next node for a body. Down clears `editingBody` only when the cursor leaves the node. A test commits `a` with a body as one node and checks that a following command is not absorbed. |
| `Apply` mutates `prev.Lines` or a shared marks map, so the parent node changes under the child. Later dots and diffs lie. | Medium | `Apply` clones the slice and copies the map before any edit, the same pattern as `Buffer.Clone`. A test holds the parent lines, applies a child, and checks the parent slice is unchanged. |

## Rollout

One branch, `grok`. No feature flag: there is no coherent half-replay to run beside the list, and a flag would keep `live` alive. Rollback is not merging the branch. The command interpreter and the screen stay, so the reviewable unit is the engine swap, not a UI rewrite.

The existing single-apply tests (`engine_test.go`, `sub_test.go`, `global_cmd_test.go`, `move_dest_test.go`, `emptybuf_test.go`, `long_test.go`, `commands_test.go`, `char_diff_test.go`, `ov_test.go`) stay green across the first PR via the adapter. The pty suite in `test/test_e2e.py` is the regression net for append preview, the line shown once after `.`, the move status text, `wq`, and `2d` still leaving `three` visible. It does not assert that diff marks clear after Enter. New tests cover the split those tests do not see.

Order is the PR plan below. Each PR compiles and passes tests on its own.

## Open questions

None. The choices in Key Decisions are closed. The items in Non-Goals are out of scope, not undecided, including the prune interval, lazy versus eager replay, and whether to rewrite.

## References

- `history.go` — `Command`, `History`, `Snapshot`, `Engine`, `StateAt`, `StateAtPreview`, `MaybeSnapshot`, `setDot`, package `LastError`
- `commands.go` — `addrParser.parseOne` (space suffix, `/` unterminated), `ApplyCommand` / `applyCommand`, the `live` arms, `doSubstitute`, `doGlobal`, `handleExCommand`
- `main.go` — `syntaxConf`, `vedlog`, Ctrl-Z, `cmdTakesBody`, `commit`, `foldBodyEntries`, `recomputeModified`, `previewBuffer`, `overlayMove`, `draw`, `drawCmdPane`
- `buffer.go` — `Buffer`, `Clone`, `Delete`, `InsertBefore`
- `diff.go` — `DiffLine`, `DiffRunes`, the 4 000 000 cell cutoff
- `theme.go` — `theme`, used from `drawCmdPane` only
- `syntax.go`, `syntax.conf` — highlighter; loaded via the absolute path in `main.go`
- `tty_pgrp.go` — `tcsetpgrpTo`
- `notes.txt` — dogfood journal; open items are `/foo`, wrapping, syntax highlighting, smart completion
- `replay_repro_test.go` — `TestReplayUsesOwnDot`, which does not assert the replayed text
- `test/test_e2e.py` — pty coverage of tail-of-history paint and `wq`
- `global_cmd_test.go` — `TestUndoPop`, `TestHelpH` (sticky error)
- `engine_test.go` — `TestWQ`

## Key Decisions

1. **Rewrite the state model. Do not keep patching the dual replay.** The `1d` / `a` split, the shell-on-paint, and the `e`-replaces-`Hist` loop are consequences of two walks and a `live` flag. A patch leaves the next command free to update one walk only.

2. **Keep the interpreter and the screen.** The address language, substitute, global, and buffer edits stay in `commands.go`. `addrParser` reads and writes `EditState` instead of `*Engine`. tcell and the readline command-pane keys stay in `main.go`. Throw out `StateAt`, `StateAtPreview`, snapshots, `recomputeModified`, `foldBodyEntries`, and `live`.

3. **One apply.** `Apply(prev, text)` returns lines, dot, marks, the threaded session fields, and effects. Preview, edit, regenerate, and a finished tail commit all call it. `doGlobal` calls it per match. Effects carry their payload. `EffectWrite.Lines` is the pure slice at the moment the inner command ran. It does not include earlier reads in the same global. A `w` after an earlier `r` or `e` writes that snapshot and can clobber a file `e` just loaded. That is accepted. `EffectRead.At` is the gap before `lines[At]` (`0` is the top; a read after 1-based line `n` records `At = n`). A delete-plus-insert of `[delStart, delEnd)` with `ins` lines at `delStart` remaps an already-recorded `At`: `At - (delEnd - delStart) + ins` when `At >= delEnd` (a pure insert, `delStart == delEnd`, shifts the gap at the insertion point by `ins`); unchanged when `At < delStart` and when `At == delStart` on a non-empty hole, including when `ins != 0` (that gap stays after the surviving predecessor, and `At == 0` stays at the top); `delStart + ins` only when `delStart < At < delEnd`. A scalar delta is the wrong map. `m` is two remaps: the deletion with `ins = 0`, then an insert of the block at the post-delete destination, using the same `dest` adjustment the `m` arm does today when `dest > l2`. `t` is a pure insert. `s` does not remap indexes. `j` remaps as the successive one-line deletes its loop already performs. Surviving insert addresses index `next.Lines`. `perform` splices a copy of that slice in descending `At`, equal `At` in reverse record order. A successful `Replace` discards earlier insert-reads. Reads recorded after a `Replace` set `StickyErr` and are not performed, because `Apply` cannot know the new file’s length. Inner reads are not inserted during the match loop, so later matches do not see them, and preview or regenerate of `g/r` inserts nothing. Global stays one pure `Apply`.

4. **Effects run only on the first commit of a finished command at the tail.** `Apply` does no file or shell I/O. `:set lightmode` / `darkmode` are the stated exception: they still assign the global `theme` and are not undone by walking upward. `perform` runs only for non-body Enter on the fresh line and for the `.` that closes an `Open` body. It returns the `EditState` that is stored. The caller assigns that value to `node.State` before the node is done. The value starts as `next` and then has successful read splices, the post-read dot, and, for a successful `Replace`, cleared marks and the filename. `Pin` refers to those lines. Top-level `r` / `e` / `E` take the table’s post-read dot (`At+len(inserted)`, or `0`). A read inside `g` / `G` / `v` / `V` does not override the dot `doGlobal`’s final `setDot` already put on `next`. Header Enter does not perform. A `!` or `w` inside a `g` / `G` / `v` / `V` body runs once, at that `.`. Regenerating, walking, previewing, and editing an already-committed node discard effects. Startup `-e` and `~/.vedrc` are tail commits, so they run once. Quit is three classes on the effect (`QuitWarn`, `QuitForce`, `QuitAfterWrite`), not a bool. A failed apply or a failed effect still appends the node; I/O or shell failure sets `Node.Err` and `StickyErr`, does not quit, and does not update `Saved` for the failed effect. A non-nil `Apply` error stores `next` and does not `perform`.

5. **Edits invalidate lazily.** Changing an already-performed node’s text marks that node and every descendant stale, drops their stored state, applies the node to the previous state, and stops. Descendants recompute when landed on. The tail is not replayed eagerly. Closing an `Open` body is a first commit, not an edit.

6. **Pruning is part of the model, and the bound holds across navigation.** Command text is kept on every node. Lines, dot, and marks are dropped on most nodes. Pruned means `State == nil && !Stale && !Open`. `materialize` and the arrow keys use that predicate and do not regenerate an `Open` node. `retainEvery` defaults to 16, aligned with today’s `snapEvery`, and is an implementation default rather than a product question. The exempt set is the tip, the cursor node, the diff parent `draw` will use (`Nodes[len-2]` when the cursor is the empty fresh line), the adjacent indexes of a cursor that is on a node, every 16th node, the root, `Open` nodes, and pins. Regeneration stores the landing node only. The same prune pass then runs after Up, after Down, and after tail commit, not from `draw`. Tail-commit prune runs after the edit buffer is reset to empty, so `Nodes[len-2]` is exempt before the first `draw`. The pass drops the landing states just stored except for that exempt set. The bound does not wait for another Enter.

7. **The pane diffs the state it is showing against that state’s parent.** `DiffLine` and `DiffRunes` stay. `MoveInfo` is produced by Apply from the command on the node and stored on that state. It is not an `Engine` field a later replay clears. An empty fresh line keeps showing tip against parent, unlike today’s cleared self-diff. A committed `s` stays on the `DiffRunes` path by testing the tip command text, not the empty edit buffer. Status is the single rule in What the pane shows: preview error while the edit differs, else the shown state’s `Msg`, else the filename summary.

8. **`u` pops the last non-hidden command and is not stored, wherever the cursor is.** Fresh-line `u` and `u` on an existing node are the same truncation. Neither calls `Apply`. Hidden `~/.vedrc` commands stay in the list, stay hidden in the pane, and still contribute state. Fresh-line empty text and a lone `.` return without appending. When the pop drops the `Open` node or the node `editingBody` is on, the same step clears `appendMode`, `editingBody`, and `appendIdx`.

9. **The list is a slice with index neighbors, plus a root sentinel for the loaded file.** Same previous/next semantics as the Perl linked list, matching the code that is already a slice.

10. **`e` and `E` do not wipe the list.** They are nodes. A tail commit of `e` or `E` reads the file once, pins the file image `perform` returns, and sets dot to 0 as the current code does. An `e` inside a global does not override that global’s dot. The PR 1 adapter follows that split: `setDot(0)` only for a top-level `e` or `E`, and an inner `Replace` writes `next.Dot`. History wipe and mark clear on that row stay until PR 2. Earlier commands stay in place so arrow-up still shows them. The current `e.Hist = History{}` assignment from inside the replay loop is a bug, not behavior to preserve.

11. **Read nodes are pinned; shell output is stored on the node and kept across prune.** `r` / `e` / `E` cannot be rebuilt from text without touching the filesystem. A successful read pins the lines `perform` returned; a failed read does not. Those lines are the spliced file bytes or the replaced file image, not `Apply`’s pre-read slice, so a following prune does not put the parent back. `!` can be rebuilt only if the shell is not run. Materialize copies `ShellOut` into `Msg`, including after a prune. If an ancestor edit cleared `ShellOut`, `Msg` is `not re-run`. Several shells in one global all run at the closing `.`; the status keeps the last trimmed line, and empty output is `!!`.

12. **Modified is a comparison against `Saved`, not a second replay.** `Saved` updates on startup load and on a successful `w`, `wq`, `e`, or `E`. Not on `W`. Not on a failed `w`, `e`, `E`, or `r`. A successful `E` is clean, which today’s prefix check gets wrong. `q` uses that comparison on the lines currently shown. A later successful command copies `StickyErr` and stores an empty `Node.Err`.

13. **A blank history splice happens only for Enter on a non-body command in the middle of the pane.** The inserted empty text is not a state transition and runs no effects. The suffix is marked stale and is not replayed. `editingBody` Enter inserts a newline, or commits on `.`, and does not splice. Lone `.` today calls `commit` and splices a blank command when `Cursor < len`; the new code applies the `Open` or edit rule and leaves the following node where it is. Down clears `editingBody` only when the cursor leaves the node. A Down that only changes `editRow` keeps the flag. Turning a non-body node into a body command does not set `Open` and never performs.

14. **Parser leftovers are not this rewrite.** `2 d` continues to mean address 3. `/foo` continues to be an unterminated regex. `/foo/a` continues not to open a body via `cmdTakesBody`. The address language stays; the parser reads and writes `EditState`, including `;` and `LastRegex` updates on the returned state even when the command returns an error. Syntax path and theme wiring are untouched, including the global `theme` write.

15. **Body collection is a mode around one node.** Header Enter inserts that node and does not perform. Keystrokes preview `Apply(parent, header plus body so far)` and discard effects. Up folds the in-progress line. The lone `.` stores the `EditState` `perform` returns and is the only `perform` for that node. The edit buffer is reset to empty before the tail-commit prune.

## PR Plan

### PR 1 — Make apply pure

**Title:** `Apply` returns state and effects; adapter keeps current callers green

**Files:** `commands.go` (`applyCommand`, `doGlobal`, `handleExCommand`), `history.go` (new `EditState` and `Effect` types only), new `apply_test.go`. No change to `main.go` source. Screen behavior for top-level commands stays. `live=false` reads inside a global, and the bytes a later `w` in that global writes, may change in this PR.

**Depends on:** nothing.

**Description:** Extract `Apply(prev EditState, text string) (EditState, []Effect, error)`. The existing command switch moves onto a cloned line slice and a copied marks map and returns effects instead of calling `os.WriteFile`, `os.ReadFile`, or `exec.Command`. `doGlobal` calls `Apply` for inner commands and appends their effects. `EffectWrite.Lines` is the pure slice at that iteration, with no earlier reads spliced in. `EffectRead.At` is remapped through later buffer edits as Apply specifies, and a `Replace` ends address translation. `Apply` itself always computes the post-command dot for non-read commands and for `doGlobal`’s final `setDot`. The post-read dot for a top-level `r` / `e` / `E` is applied by `perform`, on the state it returns. The adapter, not `Apply`, recreates today’s `live` gate for top-level commands, dot write-back, shells, and the `e` / `E` history wipe.

Pure `doGlobal` is allowed to change `live=false` global reads, and the bytes a later `w` in that global writes, in this same PR. That is the model PR 2 keeps. The rule is the Apply paragraph: reads are not inserted inside the match loop, `EffectWrite.Lines` is the snapshotted pure slice, and a `w` after an `r` or `e` in the same effect list can clobber the file `e` just loaded. Do not reintroduce a performing `doGlobal` to keep today’s `recomputeModified` bytes.

A thin `ApplyCommand(b, e, text, live bool)` remains the entry used by `main.go` and the existing tests, including `sub_test.go`, which builds `&Engine{}` and calls `setDot`. The adapter must tolerate a zero `Engine` (nil `Marks`, no snapshots). For `live=true`, copy `next.Lines` onto `b.Lines`. Reads are not performed, which is today’s early return, and the screen does not observe them. For `live=false`, copy the lines after the outer `perform` returns, including successful read splices. Those splices happen after `Apply` returns, not inside the match loop. Commands that do not read still match `next.Lines`, which is what the existing single-apply tests check. The adapter is temporary debt. It is not the design. PR 2 deletes it.

Write-back:

| Field or effect | `live=true` (what `StateAt` and `StateAtPreview` use) | `live=false` (what `recomputeModified` uses) |
|---|---|---|
| Lines | copy `next.Lines` onto `b.Lines`. Reads are not performed. | copy the lines after the outer `perform`, so a top-level read and a global’s recorded reads are in `b.Lines` only once that walk returns |
| Dot | write only where today’s code calls `setDot` outside `if !live`: the bare-address arm (`commands.go` around 287), one-line `j` (around 598), and `doGlobal`’s per-match and final `setDot` (around 998, 1028, and the set after each loop). No other command writes dot on this path, even though `next.Dot` holds the post-command value. When `e.Replay != nil`, the write goes through `setDot`, so the replay local moves. | For a top-level `r` / `e` / `E`, write the post-read dot `perform` returns (`At+len(inserted)`, or `0`). For a global, write `next.Dot` (the final `setDot`) and do not replace it from an inner read. Otherwise copy `next.Dot` through `setDot`. |
| `Marks`, `LastRegex`, `LastMove`, `LastMsg`, `HMode`, `ShowNumbers` | copy. `k` writes marks on both paths. `m` / `t` set `LastMove` outside the `!live` block. `H` and `:set nu` are ungated. Search writes `LastRegex` on both paths. | copy |
| `LastError` / `StickyErr` | copy, and a success does not clear a previous error (`TestHelpH`) | copy, same rule |
| `EffectShell` | perform, including the `!!` empty-output trim | do not run |
| Write, append, read, quit | do not perform | perform once, after `Apply` returns, on the concatenated effects. Do not insert a global read inside the match loop. |
| `e` / `E` | no history wipe; today’s `live=true` arm returns before it | after a successful read, still assign `e.Base`, `e.Hist = History{Cursor: 0}`, `e.Snapshots`, and clear marks; PR 2 deletes this wipe. `setDot(0)` only for a top-level `e` or `E`. When the `Replace` comes from an inner command of `g` / `G` / `v` / `V`, write `next.Dot` and do not also `setDot(0)`; the Dot row already owns that dot. |
| `:set lightmode` / `darkmode` | still assign the global `theme` | same |

Inner commands go through `Apply`. The outer adapter applies this table once to the concatenated effects. It must not call itself for each inner command. That would write dot twice and run a `live=true` shell twice.

Add an adapter test: buffer `one`, `two`, `three`, `NewEngine` (dot 3), `ApplyCommand(b, e, "1", true)` then `ApplyCommand(b, e, "a\nX\n.", true)`. After the bare address, `CurLine` is 1, and if `Replay` was set, `*Replay` is 1. The lines are `one`, `X`, `two`, `three`. If the unconditional `setDot` was dropped, `a` would append and the lines would be `one`, `two`, `three`, `X`.

Add an adapter test for `g/a/r` (a file whose bytes are known, a buffer containing `a`). `Apply` does not insert: `next.Lines` is unchanged and the call returns `EffectRead` values whose `At` indexes that pure slice. It does not read during `Apply`. `ApplyCommand(..., live=false)` performs those recorded reads only after the outer call’s `Apply` returns, in the one walk over the concatenated effects. After that call, `b.Lines` contains the inserts. During `Apply`, it does not.

Add direct `Apply` tests that do not go through the adapter: `1d` then `a` with body `X` on `one`/`two`/`three` yields `two`, `X`, `three` and dot 2; the parent slice is unchanged after the child apply; `h` still sees an error after a successful command; `Apply` of `!` returns `EffectShell` and does not execute; an inner `w` inside `g` stores the pure slice from that iteration, with no earlier read spliced in. The remap: lines `a b c d`, a read recorded at `At = 1`, then `2d` (`delStart = 1`, `delEnd = 2`, `ins = 0`), leaves `At = 1` because `At == delStart`. Next to it: lines `foo`, `bar`, a read at `At = 1`, then `2c` with body `BAR`, leaves `At = 1` (between `foo` and `BAR`) and does not become `2`. An `m` is two remaps, the deletion with `ins = 0` and then the insert at the post-delete destination (the `dest > l2` adjustment included), and the surviving `At` indexes `next.Lines`. `s` leaves every recorded `At` unchanged. `j` remaps once per one-line delete in its loop. A read recorded after a `Replace` is absent from the effect list and `StickyErr` is set. Existing tests stay on the adapter and stay green.

### PR 2 — Switch display and commit to the list

**Title:** Replace replay with the state list; delete `StateAt`, snapshots, and `live`

**Files:** `history.go` (list operations, root, commit, edit, materialize without pruning), `main.go` (`commit`, `historyUp`, `historyDown`, `draw`, delete `recomputeModified`, `previewBuffer`’s replays, `foldBodyEntries`), `commands.go` (delete the adapter and the `live` parameter), tests that call `ApplyCommand` or `StateAt` (`engine_test.go`, `sub_test.go`, `global_cmd_test.go`, `move_dest_test.go`, `emptybuf_test.go`, `long_test.go`, `commands_test.go`, `replay_repro_test.go`).

**Depends on:** PR 1.

**Description:** Introduce `StateList` and the body-collection state machine in Operations. Header Enter of `a` / `i` / `c` / `g` / `G` / `v` / `V` appends one `Open` node and does not `perform`. Keystrokes preview `Apply(parent, header plus body so far)` and discard effects. The lone `.` is the tail commit that stores the `EditState` `perform` returns and is the only `perform` for that node, so a `!` or `w` in the body runs once there. The caller assigns that state to `node.State` before the node is done. Up still folds the in-progress line. `editingBody` Enter inserts a newline or commits on `.` and does not splice. Lone `.` today calls `commit` and splices; this PR must not. Down clears `editingBody` only when the cursor leaves the node. A Down that only changes `editRow` keeps the flag. Turning a middle node into a body command does not set `Open` and never performs. A blank splice happens only for Enter on a non-body command in the middle. Non-body Enter at the fresh line is the other `perform` site. Fresh-line empty text and a lone `.` return without appending. `u` anywhere truncates and does not call `Apply`. When that pop drops the `Open` node or the node `editingBody` is on, clear `appendMode`, `editingBody`, and `appendIdx` in the same step. Commit and body `.` reset the edit buffer to empty before returning to `draw`. The tail-commit prune in PR 3 runs after that reset.

Preview of a non-body line calls `Apply` and discards effects. Editing an already-performed node marks the suffix stale, applies only that node, and stores `Apply`’s `next` (effects discarded, so no read splice). Down-arrow and up-arrow materialize the landing node. An `Open` node is not pruned and is not regenerated. Every finished node is retained in this PR (prune is PR 3), which is allowed as a stepping stone and is not the final memory behavior.

`draw` diffs the shown state against its parent, including tip against `Nodes[len-2]` at an empty prompt. A committed `s` uses `DiffRunes` based on the tip text. Status follows the single rule in What the pane shows. Scroll uses the shown dot. `overlayMove` reads `EditState.Move`. `e` / `E` no longer clear the list. Quit uses `QuitWarn` / `QuitForce` / `QuitAfterWrite`. Failure appends the node, sets `Node.Err` and `StickyErr` on I/O or shell error, does not update `Saved` for the failed effect, and does not quit. Hidden vedrc and `-e` go through tail commit. `perform` writes `Effect.Lines` (the pure slice from the inner command, which can clobber a file `e` just loaded) and splices surviving reads at `Effect.At` in descending `At`, equal `At` in reverse record order. A successful `Replace` discards earlier insert-reads. Top-level `r` / `e` / `E` take the table’s post-read dot. A read inside `g` / `G` / `v` / `V` leaves `doGlobal`’s dot.

Assert: a tail-commit `r` of a two-line file stores those two lines on the node, `Pin` is set, and a following prune does not replace them with the parent. The stored value is `perform`’s return. The prune half is the PR 3 pass; this PR’s failure is storing `Apply`’s pre-read lines or leaving `Pin` clear.

Delete `StateAt`, `StateAtPreview`, `MaybeSnapshot`, `Snapshots`, `Replay`, `CurLine`, `LastMove`, `PreviewErr`, `foldBodyEntries`, `recomputeModified`, and `live`.

Point existing single-apply tests at `Apply` plus, where they need I/O or quit, a test helper that calls `perform`. Replace `TestReplayUsesOwnDot` with an assertion that a sequence applied through the list equals the same sequence applied one `Apply` at a time, including dot. Add the screen-versus-write test: commit `1d` then append `X` through the list (header Enter does not write; `.` does), paint the tip, `w` that node, and assert the file contains `two`, `X`, `three`. Run `test/test_e2e.py` and keep tests 1–3, 5, 6, 7, and 9 green. Do not treat a cleared post-Enter diff as a requirement.

### PR 3 — Prune and regenerate

**Title:** Drop stored states on a bounded interval; regenerating a gap does not re-run effects

**Files:** `history.go` (prune, pin, `ShellOut`, regenerate storing the landing node only), `apply_test.go` or a new `prune_test.go`. No further UI surface.

**Depends on:** PR 2.

**Description:** Add the prune pass at the end of tail commit and at the end of Up and Down, after the landing node and the diff parent are materialized. On a tail commit, run it after the edit buffer is reset to empty, so `Nodes[len-2]` is exempt before the first `draw`. Not from `draw`. `retainEvery` is 16. Exempt the tip, the cursor node, the diff parent (`Nodes[len-2]` at an empty fresh line, not merely the neighbor of a cursor at `len`), the adjacent indexes of a cursor that sits on a node, the root, index multiples of 16, `Open` nodes, and `Pin`. Keep `Text` and `ShellOut` always. Pin only after a read effect succeeds, and the pinned lines are `perform`’s return. Pruned means `State == nil && !Stale && !Open`. Materialize uses that predicate. It replays at most 16 commands from the nearest kept ancestor, stores only the landing node, and discards effects. It does not regenerate an `Open` node. On a `!`, copy `ShellOut` into `Msg` when it is non-empty; when an ancestor edit cleared it, set `Msg` to `not re-run`.

Tests: a script long enough to prune (more than 16 commands, including `k` and a dot-changing `d`) rebuilds the same lines, dot, and marks as the unpruned list. A pruned `!` materialized again does not execute (the test supplies a shell double that fails the test if invoked) and the status text is the stored `ShellOut`, including `!!` when the original output was empty. A pruned `w` does not create or modify the target file. An edited command in the middle does not re-read a later pinned `e`; after the edit the pin is gone and landing on that node leaves the parent lines with `Msg` `not re-read`. Arrow from the tip through more nodes than `retainEvery` and, without another commit, assert that only the exempt set plus every 16th node still holds `State`. At an empty fresh line after commit, assert `Nodes[len-2]` is still retained so the idle prompt does not apply; the commit under test has already cleared the edit buffer. A parent used as a diff base is either retained or regenerated before `DiffLine`. The PR 2 assertion’s prune half: a tail-commit `r` of a two-line file keeps those two lines and `Pin` across this pass, and the parent’s lines do not replace them. An `Open` node (`State == nil`, `Stale` false) is not treated as pruned and is not regenerated.
