#!/usr/bin/env python3
"""Exercise the Linux desktop under Xvfb or an existing X11/XWayland display."""
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import time
from contextlib import contextmanager


@contextmanager
def running(args, env):
    process = subprocess.Popen(args, env=env, stdout=subprocess.DEVNULL)
    try:
        yield process
    finally:
        process.terminate()
        try:
            process.wait(timeout=5)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait()


def windows():
    tree = subprocess.check_output(['xwininfo', '-root', '-tree'], text=True, timeout=5)
    return set(re.findall(r'^\s*(0x[\da-f]+) "ReimV"', tree, re.MULTILINE))


def main(binary):
    exe = str(Path(binary).resolve())
    with tempfile.TemporaryDirectory(prefix='reimv-desktop-') as data:
        env = dict(os.environ, REIMV_DATA_DIR=data, SINAPIS_DATA_DIR=data, XDG_CACHE_HOME=data)
        with running([exe, 'daemon', '--data-dir', data], env) as daemon:
            for _ in range(60):
                result = subprocess.run([exe, 'vm', 'list', '--no-start', '--data-dir', data],
                                        env=env, capture_output=True, timeout=5)
                if not result.returncode:
                    break
                if daemon.poll() is not None:
                    raise RuntimeError('test daemon exited')
                time.sleep(.1)
            else:
                raise RuntimeError('test daemon not ready')
            before = windows()
            with running([exe], env) as desktop:
                for _ in range(100):
                    if desktop.poll() is not None:
                        raise RuntimeError(f'desktop exited with status {desktop.returncode}')
                    for wid in windows() - before:
                        info = subprocess.check_output(['xwininfo', '-id', wid], text=True, timeout=5)
                        if 'Map State: IsViewable' in info:
                            time.sleep(1)
                            if desktop.poll() is None and wid in windows():
                                print('Linux ReimV window mapped and stayed open')
                                return
                    time.sleep(.2)
                raise RuntimeError('no visible ReimV window')


if __name__ == '__main__':
    main(sys.argv[1])
