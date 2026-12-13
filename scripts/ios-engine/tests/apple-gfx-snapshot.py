#!/usr/bin/env python3
"""Exercise the 0010 snapshot callbacks against the pinned reims-vgpu root lifecycle."""
import os
from pathlib import Path
import subprocess
import tempfile


HERE = Path(__file__).resolve().parent
PATCH = HERE.parent / "patches" / "0010-apple-gfx-live-snapshot.patch"


def main():
    patch = PATCH.read_text(encoding="utf-8")
    start = patch.index("+void apple_gfx_drain(")
    end = patch.index("+static const VMStateDescription vmstate_apple_display", start)
    callbacks = "".join(line[1:] for line in patch[start:end].splitlines(keepends=True))
    with tempfile.TemporaryDirectory() as tmp:
        inc = Path(tmp) / "callbacks.inc"
        inc.write_text(callbacks, encoding="utf-8")
        binary = Path(tmp) / "apple-gfx-snapshot"
        subprocess.run([os.environ.get("CC", "cc"), "-std=c11", "-Wall", "-Werror",
                        "-I", tmp, HERE / "apple-gfx-snapshot.c", "-o", binary], check=True)
        subprocess.run([binary], check=True)


if __name__ == "__main__":
    main()
