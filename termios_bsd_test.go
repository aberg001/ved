//go:build darwin

package main

import (
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

func TestRestoreShellTTYSetsOutputProcessing(t *testing.T) {
	master, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = unix.Close(master) })
	if err := unix.IoctlSetPointerInt(master, unix.TIOCPTYGRANT, 0); err != nil {
		t.Fatal(err)
	}
	if err := unix.IoctlSetPointerInt(master, unix.TIOCPTYUNLK, 0); err != nil {
		t.Fatal(err)
	}
	var name [128]byte
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(master), uintptr(unix.TIOCPTYGNAME), uintptr(unsafe.Pointer(&name[0])))
	if errno != 0 {
		t.Fatal(errno)
	}
	n := 0
	for n < len(name) && name[n] != 0 {
		n++
	}
	fd, err := unix.Open(string(name[:n]), unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unix.Close(fd) })

	tio, err := unix.IoctlGetTermios(fd, ioctlReadTermios)
	if err != nil {
		t.Fatal(err)
	}
	tio.Oflag &^= unix.OPOST | unix.ONLCR
	tio.Lflag &^= unix.ECHO | unix.ICANON | unix.ISIG | unix.IEXTEN
	if err := unix.IoctlSetTermios(fd, ioctlWriteTermios, tio); err != nil {
		t.Fatal(err)
	}
	if err := restoreShellTTY(fd); err != nil {
		t.Fatal(err)
	}
	got, err := unix.IoctlGetTermios(fd, ioctlReadTermios)
	if err != nil {
		t.Fatal(err)
	}
	if got.Oflag&unix.OPOST == 0 || got.Oflag&unix.ONLCR == 0 {
		t.Fatalf("oflag %#x", got.Oflag)
	}
	if got.Lflag&(unix.ICANON|unix.ECHO|unix.ISIG|unix.IEXTEN) != unix.ICANON|unix.ECHO|unix.ISIG|unix.IEXTEN {
		t.Fatalf("lflag %#x", got.Lflag)
	}
}
