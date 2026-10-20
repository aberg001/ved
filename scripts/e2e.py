import os, pty, sys, time, fcntl, termios, struct, pyte

def run(scene, rows=24, cols=80):
    pid, fd = pty.fork()
    if pid == 0:
        os.chdir("/rool-drive/ved")
        env = dict(os.environ); env["TERM"] = "xterm"
        os.execvpe("./ved", ["./ved", "/tmp/e2e.txt"], env)
    fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))
    out = b""
    def pump(t=0.12):
        nonlocal out
        import select
        end = time.time() + t
        while time.time() < end:
            r, _, _ = select.select([fd], [], [], 0.02)
            if r:
                try:
                    out += os.read(fd, 65536)
                except OSError:
                    break
    pump(0.4)
    for step in scene:
        if isinstance(step, (int, float)):
            pump(step); continue
        os.write(fd, step if isinstance(step, bytes) else step.encode()); pump(0.12)
    os.write(fd, b"Q\r"); pump(0.3)
    try: os.close(fd)
    except OSError: pass
    screen = pyte.Screen(cols, rows)
    stream = pyte.Stream(screen)
    txt = out.decode("utf-8", "replace")
    txt = txt.replace("\x1b[?1049h", "").replace("\x1b[?1049l", "")
    stream.feed(txt)
    best = [l.rstrip() for l in screen.display]
    # re-feed without the trailing clear so the final frame survives
    import re
    cut = txt.rfind("\x1b[H\x1b[2J")
    if cut > 0:
        s2 = pyte.Screen(cols, rows)
        st2 = pyte.Stream(s2)
        st2.feed(txt[:cut])
        cand = [l.rstrip() for l in s2.display]
        if any(l.strip() for l in cand):
            best = cand
    return best, out.decode("utf-8", "replace")

open("/tmp/e2e.txt", "w").write("one\ntwo\nthree\nfour\nfive\n")
if __name__ == "__main__":
    scr, raw = run([b"\x1b[A", 0.1, b"\x1b[4~", 0.1])
    for l in scr: print(repr(l))
