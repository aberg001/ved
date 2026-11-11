package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

type suspendLog struct {
	events     []string
	suspendErr error
	resumeErr  error
}

func (s *suspendLog) Suspend() error {
	s.events = append(s.events, "suspend")
	return s.suspendErr
}

func (s *suspendLog) Resume() error {
	s.events = append(s.events, "resume")
	return s.resumeErr
}

func (s *suspendLog) Clear() { s.events = append(s.events, "clear") }
func (s *suspendLog) Sync()  { s.events = append(s.events, "sync") }

// stubStop replaces the process-stopping hooks for the duration of the test.
// The real raiseStop sends SIGTSTP to this process. The real setForeground
// can change the terminal's foreground group.
func stubStop(t *testing.T, scr *suspendLog) {
	t.Helper()
	origFG := setForeground
	origStop := raiseStop
	origTTY := restoreShellTTY
	origPark := parkCursor
	t.Cleanup(func() {
		setForeground = origFG
		raiseStop = origStop
		restoreShellTTY = origTTY
		parkCursor = origPark
	})
	setForeground = func(fd int, pgrp int) error {
		if fd != int(os.Stdin.Fd()) {
			t.Errorf("foreground fd %d, stdin %d", fd, int(os.Stdin.Fd()))
		}
		scr.events = append(scr.events, fmt.Sprintf("fg %d", pgrp))
		return nil
	}
	raiseStop = func() { scr.events = append(scr.events, "stop") }
	restoreShellTTY = func(fd int) error {
		if fd != int(os.Stdin.Fd()) {
			t.Errorf("tty fd %d, stdin %d", fd, int(os.Stdin.Fd()))
		}
		scr.events = append(scr.events, "cooked")
		return nil
	}
	parkCursor = func() { scr.events = append(scr.events, "park") }
}

func TestSuspendRepeats(t *testing.T) {
	scr := &suspendLog{}
	stubStop(t, scr)
	suspendProcess(scr)
	suspendProcess(scr)

	shell := shellPgrp()
	self := unix.Getpgrp()
	step := []string{
		"suspend",
		"cooked",
		"park",
		fmt.Sprintf("fg %d", shell),
		"stop",
		fmt.Sprintf("fg %d", self),
		"resume",
		"clear",
		"sync",
	}
	want := strings.Join(append(append([]string{}, step...), step...), ",")
	if got := strings.Join(scr.events, ","); got != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
}

func TestSuspendErrorDoesNotStop(t *testing.T) {
	scr := &suspendLog{suspendErr: errors.New("already engaged")}
	stubStop(t, scr)
	suspendProcess(scr)
	if got := strings.Join(scr.events, ","); got != "suspend" {
		t.Fatalf("got %q", got)
	}
}

func TestSuspendResumeErrorStillRepaints(t *testing.T) {
	scr := &suspendLog{resumeErr: errors.New("resume failed")}
	stubStop(t, scr)
	suspendProcess(scr)
	want := strings.Join([]string{
		"suspend",
		"cooked",
		"park",
		fmt.Sprintf("fg %d", shellPgrp()),
		"stop",
		fmt.Sprintf("fg %d", unix.Getpgrp()),
		"resume",
		"clear",
		"sync",
	}, ",")
	if got := strings.Join(scr.events, ","); got != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
}

func TestSuspendStopsWhenHandoffFails(t *testing.T) {
	scr := &suspendLog{}
	stubStop(t, scr)
	setForeground = func(int, int) error {
		scr.events = append(scr.events, "fg")
		return errors.New("not a tty")
	}
	suspendProcess(scr)
	if got := strings.Join(scr.events, ","); got != "suspend,cooked,park,fg,stop,fg,resume,clear,sync" {
		t.Fatalf("got %q", got)
	}
}

func TestShellPgrp(t *testing.T) {
	got := shellPgrp()
	if got <= 0 {
		t.Fatalf("shell pgrp %d", got)
	}
	pg, err := unix.Getpgid(os.Getppid())
	if err == nil && pg > 0 && got != pg {
		t.Fatalf("shellPgrp %d, parent pgid %d", got, pg)
	}
}
