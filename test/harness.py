"""pty harness for ved end-to-end tests.

run_scene(scene) spawns ./ved on /tmp/e2e.txt, feeds the scene (bytes =
keystrokes, numbers = seconds to wait), and returns (frames, raw):
  frames: list of decoded 24x80 screens, one per full-repaint chunk
  raw:    the whole pty output stream (for escape-code level checks)
"""
import os, pty, time, select, fcntl, termios, struct, pyte

ROWS, COLS = 24, 80

def run_scene(scene):
    pid, fd = pty.fork()
    if pid == 0:
        os.chdir(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
        env = dict(os.environ)
        env["TERM"] = "xterm"
        env.pop("VEDLOG", None)
        os.execvpe("./ved", ["./ved", "/tmp/e2e.txt"], env)
    fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", ROWS, COLS, 0, 0))
    out = b""
    def pump(t=0.25):
        nonlocal out
        end = time.time() + t
        while time.time() < end:
            r, _, _ = select.select([fd], [], [], 0.02)
            if r:
                try:
                    out += os.read(fd, 65536)
                except OSError:
                    break
    try:
        pump(0.4)
        for step in scene:
            if isinstance(step, (int, float)):
                pump(step)
            else:
                os.write(fd, step)
                pump(0.25)
        pump(0.2)
    finally:
        # do not send further keys in teardown: any keystroke typed after
        # the scene ends (e.g. "Q" in append mode) would pollute the captured
        # frames. Kill the process outright instead.
        try:
            os.close(fd)
        except OSError:
            pass
        try:
            os.kill(pid, 9)
        except OSError:
            pass
    txt = out.decode("utf-8", "replace").replace("\x1b[?1049h", "").replace("\x1b[?1049l", "")
    frames = []
    for chunk in txt.split("\x1b[H\x1b[2J"):
        s = pyte.Screen(COLS, ROWS)
        pyte.Stream(s).feed(chunk)
        disp = [l.rstrip() for l in s.display]
        if any(l.strip() for l in disp):
            frames.append(disp)
    return frames, txt

def screen(scene):
    """Return just the final non-empty frame."""
    frames, _ = run_scene(scene)
    if not frames:
        raise AssertionError("no frames rendered")
    return frames[-1]

def shown(lines, expected):
    """True if every expected string appears on some screen row."""
    return all(exp in l for exp in expected for l in ["\n".join(lines)])
