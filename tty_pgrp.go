package main

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// tcsetpgrpTo sets the terminal's foreground process group, the same thing
// the shell does when it takes back a stopped job.
func tcsetpgrpTo(fd int, pgrp int) error {
	return unix.IoctlSetPointerInt(fd, unix.TIOCSPGRP, pgrp)
}

// shellPgrp is the process group of our parent. An interactive shell's
// pid is not always its process group, and TIOCSPGRP rejects a pid that
// is not a group id.
func shellPgrp() int {
	ppid := os.Getppid()
	if pg, err := unix.Getpgid(ppid); err == nil && pg > 0 {
		return pg
	}
	return ppid
}

// setForeground, raiseStop, and restoreShellTTY are replaced in tests.
// raiseStop must not run during go test: it stops the process.
// restoreShellTTY must not run either: it changes the terminal mode.
var setForeground = tcsetpgrpTo

var raiseStop = func() {
	signalNotifyReset()
	_ = syscall.Kill(syscall.Getpid(), syscall.SIGTSTP)
}

// restoreShellTTY turns output processing back on. tcell's raw mode clears
// OPOST, and a newline then stays in the same column. zsh treats that as a
// partial line and draws an inverse % (PROMPT_EOL_MARK) before the prompt.
var restoreShellTTY = func(fd int) error {
	tio, err := unix.IoctlGetTermios(fd, ioctlReadTermios)
	if err != nil {
		return err
	}
	tio.Iflag |= unix.BRKINT | unix.ICRNL | unix.IXON
	tio.Oflag |= unix.OPOST | unix.ONLCR
	tio.Lflag |= unix.ISIG | unix.ICANON | unix.ECHO | unix.IEXTEN
	return unix.IoctlSetTermios(fd, ioctlWriteTermios, tio)
}

// parkCursor leaves the cursor in column 0 and turns line wrap back on.
// tcell disables wrap while it owns the screen.
var parkCursor = func() {
	_, _ = unix.Write(int(os.Stdin.Fd()), []byte("\033[?7h\r"))
}
