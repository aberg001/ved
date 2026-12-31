# Using ved

ved is a visual editor built around the command language of `ed`. You type a command, press Enter, and the buffer above shows what that command did. The commands stay in a list, so you can walk back, change one, and see the result again.

This page is a first tour. `:help` lists the command names, and `:help s` (or any other name) prints a one-line reminder on the status line.

## Start

Build the editor and open a file:

```
go build
./ved notes.txt
```

`ved` with no file starts an empty buffer. `ved -e script` runs the lines of `script` as commands, then leaves you in the editor unless the script quit.

The screen has three parts:

- The **buffer** fills the top. The current line, called **dot**, is highlighted.
- The **status line** shows the filename, whether the buffer differs from the last load or write, the size, and which command you are looking at.
- The **command pane** is at the bottom. You type here. Each finished command stays in the list.

You never type into the buffer directly. A command names the lines to change, and the buffer shows the change.

## A first session

Open an empty file and add three lines. Type `a`, press Enter, then type the text. A line containing only `.` ends the insert:

```
a
one
two
three
.
```

The buffer now shows those lines, and dot is on `three`.

Change a word on line 2:

```
2s/two/second/
```

While you type, the buffer previews the substitute: the old text in red, the new text in green. Enter commits it.

Delete line 1, write the file, and leave:

```
1d
w
q
```

If the buffer has unsaved changes, the first `q` warns. A second `q` right after that quits anyway. `Q` quits without the warning. `wq` writes and then quits.

## Addresses

Most commands act on dot when you give no address. An address in front of the command chooses the lines.

| Address | Meaning |
| --- | --- |
| `3` | line 3 |
| `.` | the current line |
| `$` | the last line |
| `+2` or `-1` | that many lines away from dot |
| `/text` | the next line matching `text`, wrapping around |
| `?text` | the previous match, wrapping around |
| `'a` | the line marked with `ka` |
| `%` or `1,$` | every line |
| `2,5` | lines 2 through 5 |
| `2;5` | like `2,5`, and dot moves to line 2 before the second address is read |

A search address may omit the closing slash when the pattern ends the address, so `/second` moves to that line. Put the closing slash back when a command follows: `/second/d`.

A bare number, or a bare `/text`, moves dot and shows that line. `=` prints the line number.

Write the command immediately after the address. A space is read as `+1`, so `2 d` deletes line 3.

Patterns use Go syntax. `(` starts a group, and `\(` is a literal parenthesis.

## What the buffer shows

The pane follows the command under the cursor.

- On the empty line at the end of the list, the buffer is the result of every command so far.
- While you type, the buffer previews that command against the commands before it.
- On an earlier command, the buffer is the result of that command. The preview is a diff against the buffer just before it.

In a diff, `-` marks a removed line, `+` an added line, and `↕` a moved or copied line. A substitute stays on one row: the match is red and the replacement is green. When a change is taller than the window, the pane shows the first and last changed lines and a note for the lines in between.

`:set nu` turns line numbers on. `:set nonu` turns them off. Long lines wrap at spaces. `:set nowrap` turns wrapping off, and `:set wrap` turns it back on.

An addressed `:name` command, while you type it, highlights the lines the address names.

## Adding and changing text

`a`, `i`, and `c` take the following lines as text. End that text with a line that contains only `.`. The `.` stays visible in the command pane and is left out of the buffer.

| Command | Effect |
| --- | --- |
| `[addr] a` | Insert the text after the addressed line. |
| `[addr] i` | Insert the text before the addressed line. |
| `[addr] c` | Replace the addressed lines with the text. |
| `[addr] d` | Delete the addressed lines. Dot moves to the line that followed them. |
| `[addr] m dest` | Move the addressed lines to just after `dest`. `0` means the top of the buffer. |
| `[addr] t dest` | Copy the addressed lines to just after `dest`. |
| `[addr] j` | Join the addressed lines. With no address, join dot and the next line. A space is added when both sides need one. |

On an empty buffer, `a` and `i` both start the file.

Example: move lines 1 through 3 to the end.

```
1,3m$
```

## Substitute and split

`s` replaces text on each addressed line. The first character after `s` is the delimiter, so `s/old/new/` and `s,old,new,` both work.

```
s/old/new/      replace the first match on dot
2,5s/old/new/g  replace every match on lines 2 through 5
%s/old/new/g    replace every match in the buffer
s/old/new/2     replace the second match
s/old/new/i     ignore case
```

`g` and a count cannot be used together. Flags may be written in any order, so `3i` and `i3` both mean the third match, ignoring case.

In the replacement:

- `&` is the whole match, and `\&` is a literal `&`.
- `\1` through `\9` are groups.
- A bare `$` is a literal dollar sign. `\$` passes a `$` through to the pattern engine, which is how a named group such as `$foo` is written.
- `\n` becomes a line break, so `s/ /\n/` splits a line at each space.
- `\t` stays the two characters `\` and `t`.

`S` splits lines around a match and keeps the match as its own line. `S/ /` on `a b` produces `a`, a line containing the space, and `b`. `S/ /g` splits at every match. `i` ignores case.

## Global commands

`g` runs a command on every line that matches a pattern. `v` runs it on every line that does not. With no command after the pattern, the matching lines are printed.

```
g/todo/d
g/^#/s/^#/ /
v/keep/d
```

The command after the pattern may be `a`, `i`, or `c`. The text follows on the next lines, ended by `.`.

`G` and `V` are the interactive forms. After the pattern, type one command for each match. An empty line skips that match. A line containing only `.` stops.

```
G/todo
d
.
p
.
```

## Marks and printing

| Command | Effect |
| --- | --- |
| `[addr] kx` | Mark the addressed line with the letter `x`. Later, `'x` is that line. |
| `[addr] p` | Show the addressed lines on the status line. |
| `[addr] n` | Like `p`, with line numbers. |
| `[addr] l` | Like `p`, with special characters escaped and a `$` at the end of the line. |
| `[addr] =` | Show the line number. With no address, show the last line. |
| `[addr] z n` | Move dot forward `n` lines, or 22 lines when `n` is omitted, and show the new dot. |

## Files

| Command | Effect |
| --- | --- |
| `w [file]` | Write the buffer. With no name, write the current file. |
| `W [file]` | Append the buffer to the file. |
| `wq [file]` | Write, then quit if the write succeeded. |
| `r [file]` | Insert the file after dot. Dot moves to the last line read. |
| `e [file]` | Replace the buffer with the file. |
| `E [file]` | Replace the buffer with the file, same as `e`. |
| `f [file]` | Show the current filename, or set it. |
| `q` | Quit. If the buffer has changed, the first `q` warns and a second `q` quits. |
| `Q` or `q!` | Quit even when the buffer has changed. |

After `e` or `E`, no line is current. Type a line number, or a search such as `/text`, before a command that needs dot.

A write with no filename and no current name is an error. Set the name first with `f notes.txt`.

## The shell and external commands

`!cmd` runs `cmd` with the shell. The last line of its output appears on the status line. The buffer stays as it was.

A command that starts with `:` is either built in or an external filter. `:set` and `:help` are built in. Any other name runs the program `ved-name` from your `PATH`.

```
:fmt
2,5:sort -r
```

ved passes the whole buffer to that program on standard input and replaces the buffer with the program's output. The rest of the line is split on spaces and passed as arguments. `VED_DOT` is the current line number. When the command had an address, `VED_START` and `VED_END` are the first and last addressed lines. A missing program or a nonzero exit leaves the buffer unchanged. Dot stays on the same line number when that line still exists, and otherwise moves to the last line.

While you type an addressed filter, the addressed lines are highlighted.

## Walking the command list

Up and Down, or Ctrl-P and Ctrl-N, move through the command list. The buffer shows the result of the command you land on.

You can edit an earlier command. Leaving that line stores the new text. The buffer is recomputed from that command forward. File reads, writes, shell commands, and `:name` filters run when the command is first committed at the end of the list. Looking at an old `w`, `e`, `!`, or `:name` shows the stored result. If that command has not been run in this pass, the command pane says `not written`, `not re-read`, or `not re-run`.

`u`, followed by Enter, removes the last command from the list.

Commands that reach outside the buffer are marked `!` in the gutter. Ordinary commands are marked `>`. The text lines of `a`, `i`, and `c` are marked `"`. An error, or a skipped file command, is noted at the right of that command's first line.

## Keys

These edit the command line. They follow the usual readline keys.

| Key | Action |
| --- | --- |
| Left, Right, Ctrl-B, Ctrl-F | Move by one character |
| Ctrl-A, Home | Start of the line |
| Ctrl-E, End | End of the line |
| Alt-B, Alt-F | Move by one word |
| Backspace, Ctrl-H | Delete the character before the cursor |
| Delete, Ctrl-D | Delete the character under the cursor |
| Ctrl-W, Alt-Backspace | Delete the word before the cursor |
| Alt-D | Delete the word after the cursor |
| Ctrl-U | Delete from the cursor to the start of the line |
| Ctrl-K | Delete from the cursor to the end of the line |
| Ctrl-Y | Insert the last deleted text |
| Ctrl-T | Swap the two characters around the cursor |
| Enter | Split the line. At the end of a finished command, commit it. |
| Ctrl-Z | Suspend ved and return to the shell. `fg` resumes. |

Enter in the middle of a line splits it. A one-line command is committed when Enter is pressed at its end. An `a`, `i`, or `c` command is committed when Enter is pressed at the end of its `.` line.

## Startup and themes

ved reads `~/.ved/startup` at launch. Each line is a command, run quietly, so it does not appear in the command list. A typical file is:

```
:set nu
:set theme=dark
```

The built-in themes are `dark` and `light`. `:set darkmode` and `:set lightmode` select them. `:set theme=name` selects any theme, and `:set theme` shows the current name.

User themes live in `~/.ved/themes.json`. The file maps a theme name to an object. `base` must be `light` or `dark`. Any other key is a color from the palette, written as a name or as `#rgb` or `#rrggbb`. A theme named `light` or `dark` replaces the built-in theme of that name. `sample-themes.json` in this directory is a starting file: copy it to `~/.ved/themes.json`.

Palette keys are `bg`, `fg`, `numFg`, `delFg`, `addFg`, `modFg`, `moveFg`, `dotBg`, `rangeBg`, `gapFg`, `statusBg`, `statusFg`, `errBg`, `errFg`, `histCur`, `histBody`, and `histHint`.

Color names are `black`, `red`, `green`, `yellow`, `blue`, `magenta`, `cyan`, `white`, `gray`, `grey`, `orange`, `darkred`, `darkgreen`, `darkblue`, `darkcyan`, `darkmagenta`, `darkyellow`, `brown`, `navy`, `teal`, `silver`, `maroon`, `olive`, `lime`, `aqua`, `fuchsia`, `purple`, `steelblue`, `royalblue`, `darkslategray`, `darkslategrey`, `lightgray`, `lightgrey`, `darkgray`, `darkgrey`, and `lightcyan`.

## Help

`:help` lists the command names on the status line. `:help d` shows the usage line for `d`. The same reminder exists for each command in this tutorial.
