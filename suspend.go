package main

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/sys/unix"
)

// suspender is the part of the screen used to leave and re-enter the
// terminal. Fini is not part of this: it runs only once.
type suspender interface {
	Suspend() error
	Resume() error
	Clear()
	Sync()
}

// suspendProcess leaves the screen and stops the process so the shell can
// take the terminal. A second Ctrl-Z has to be able to do this again.
// tcell's Fini runs only once, so the old path left the second stop in raw
// mode and the following Init returned "already engaged".
// The tty goes to the shell's process group before the stop. zsh can miss
// a self-raised SIGTSTP and then block with a stopped foreground group.
func suspendProcess(screen suspender) {
	vedlog("ctrl-z: suspending")
	if err := screen.Suspend(); err != nil {
		vedlog(fmt.Sprintf("ctrl-z: suspend: %v", err))
		return
	}
	vedlog("ctrl-z: screen suspended")
	fd := int(os.Stdin.Fd())
	// Cooked output has to be back before the shell prints. Otherwise its
	// "suspended" line feeds without a carriage return, and the next prompt
	// draws an inverse % on that column.
	if err := restoreShellTTY(fd); err != nil {
		vedlog(fmt.Sprintf("ctrl-z: restore tty: %v", err))
	}
	parkCursor()
	if err := setForeground(fd, shellPgrp()); err != nil {
		vedlog(fmt.Sprintf("ctrl-z: tcsetpgrp to shell failed: %v", err))
	} else {
		vedlog("ctrl-z: tty handed back to shell pgrp")
	}
	vedlog("ctrl-z: SIGTSTP reset to default, raising now")
	raiseStop()
	vedlog("ctrl-z: returned from stop")
	if err := setForeground(fd, unix.Getpgrp()); err != nil {
		vedlog(fmt.Sprintf("resume: tcsetpgrp to self failed: %v", err))
	} else {
		vedlog("resume: tty reclaimed")
	}
	if err := screen.Resume(); err != nil {
		vedlog(fmt.Sprintf("resume: %v", err))
	}
	screen.Clear()
	screen.Sync()
}

func signalNotifyReset() {
	// Default disposition is what makes the kernel stop us. A caught or
	// ignored SIGTSTP returns from Kill and the shell waits forever.
	signal.Reset(syscall.SIGTSTP)
}
