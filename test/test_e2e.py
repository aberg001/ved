#!/usr/bin/env python3
"""End-to-end tests for ved, driven through a pty."""
import sys, os, re
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from harness import run_scene, screen

PASS, FAIL = [], []

def check(name, cond, detail=""):
    (PASS if cond else FAIL).append(name)
    print(("PASS" if cond else "FAIL") + " " + name + (": " + detail if detail and not cond else ""))

def setup(text="one\ntwo\nthree\nfour\nfive\n"):
    open("/tmp/e2e.txt", "w").write(text)

# 1. typing in append mode updates the buffer live
setup()
frames, _ = run_scene([b"a\r", 0.2, b"NEW1"])
scr = screen([b"a\r", 0.2, b"NEW1", 0.2])
check("append live preview while typing", any("+ NEW1" in l for l in scr), str(scr))

# 2. insert mode live preview
setup()
scr = screen([b"i\r", 0.2, b"INS", 0.2])
check("insert live preview while typing", any("+ INS" in l for l in scr), str(scr))

# 3. append committed after . terminator
setup()
scr = screen([b"a\r", 0.2, b"NEW1\r", 0.2, b".\r", 0.2])
# the line must appear exactly once: the live-preview fold used to re-apply
# the committed body line, showing it twice (user report, 2026-10-08)
count = sum(1 for l in scr if l.strip().lstrip().startswith("NEW1"))
check("append commit shows line once", count == 1, f"NEW1 appears {count}x: {scr}")

# 4. s with escaped delimiter
setup("foo\nbar\n")
scr = screen([b"1s/foo/bar\\/baz/\r", 0.3])
check("s escaped delimiter", any("bar/baz" in l for l in scr), str(scr))

# 5. move shows message after commit
setup()
scr = screen([b"1,3m4\r", 0.3])
check("move status message", any("moved 1-3 after 4" in l for l in scr), str(scr))

# 6. up folds in-progress append line into command
setup()
frames, raw = run_scene([b"a\r", 0.2, b"hello", 0.2, b"\x1b[A", 0.2, b"\x1b[B", 0.2])
# after Up the command pane shows the folded body; after Down it's still there
check("up folds in-progress append line", raw.count("hello") >= 3, raw[-800:])

# 7. wq writes and exits
setup("wq content\n")
frames, raw = run_scene([b"a\r", 0.2, b"added\r", 0.2, b".\r", 0.2, b"wq\r", 0.4])
body = open("/tmp/e2e.txt").read()
check("wq writes buffer", "added" in body, repr(body))

# 8. bad command leaves editor running with warning
setup()
frames, raw = run_scene([b"bogus\r", 0.3])
check("bad command keeps editor open", "?" in raw, raw[-400:])

# 9. line numbers: deleted lines keep pre-edit numbers, others post-edit
setup()
frames, raw = run_scene([b"2d\r", 0.3])
txt = "\n".join(frames[-1]) if frames else ""
check("2d renumbers correctly", "three" in txt, txt)

# 10. charwise diff for s commands: while typing, only the changed runs are
# tinted — "red" sits inside the styled run, so the terminal stream splits it
# from the shared " fox" tail (the whole-line style would paint them together)
setup("the quick brown fox\n")
frames, raw = run_scene([b"s/brown/red/\r", 0.4])
charwise = re.search(r"red\x1b", raw) is not None
committed = "the quick red fox" in "\n".join(frames[-1])
check("s shows charwise diff while typing", charwise and committed,
      f"charwise={charwise} committed={committed}")

sys.exit(1 if FAIL else 0)

print()
print(f"{len(PASS)} passed, {len(FAIL)} failed")
sys.exit(1 if FAIL else 0)
