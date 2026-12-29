#!/usr/bin/env python3
"""Fetch pinned FastQVM or prepare the legacy Windows QEMU tree."""
import argparse
import json
import pathlib
import shutil
import subprocess


def run(*args, cwd=None):
    subprocess.run(args, cwd=cwd, check=True)


def apply_windows_overlay(repo, src):
    for patch in sorted((repo / 'scripts/ios-engine/patches').glob('*.patch')):
        data = patch.read_bytes().replace(b'\r\n', b'\n')
        check = subprocess.run(['git', 'apply', '--unidiff-zero', '--check', '-'], input=data, cwd=src, capture_output=True)
        if check.returncode == 0:
            subprocess.run(['git', 'apply', '--unidiff-zero', '-'], input=data, cwd=src, check=True)
        elif subprocess.run(['git', 'apply', '--unidiff-zero', '--reverse', '--check', '-'], input=data, cwd=src, capture_output=True).returncode:
            raise SystemExit(f'Patch does not apply cleanly: {patch.name}\n{check.stderr.decode(errors="replace")}')
    overlay = repo / 'engine/qemu'
    if overlay.is_dir():
        for source in overlay.rglob('*'):
            if source.is_file():
                target = src / source.relative_to(overlay)
                target.parent.mkdir(parents=True, exist_ok=True)
                shutil.copy2(source, target)
    shutil.copy2(repo / 'engine/include/sinapis_frames.h', src / 'include/ui/sinapis_frames.h')


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--repo', type=pathlib.Path, required=True)
    parser.add_argument('--work', type=pathlib.Path, required=True)
    parser.add_argument('--fastqvm', action='store_true', help='Use unmodified FastQVM for Linux')
    args = parser.parse_args()
    sources = json.loads((args.repo / 'scripts/ios-engine/sources.json').read_text(encoding='utf-8'))
    pin = sources['qemu']
    if args.fastqvm:
        pin = json.loads((args.repo / 'scripts/ios-engine/fastqvm.json').read_text(encoding='utf-8'))
    src = args.work / 'qemu'
    if not (src / '.git').exists():
        src.mkdir(parents=True, exist_ok=True)
        run('git', 'init', '-q', str(src))
        run('git', 'config', 'core.autocrlf', 'false', cwd=src)
        run('git', 'remote', 'add', 'origin', pin['url'], cwd=src)
        run('git', 'fetch', '--depth', '1', 'origin', pin['commit'], cwd=src)
        run('git', 'checkout', '--detach', pin['commit'], cwd=src)
    actual = subprocess.check_output(['git', 'rev-parse', 'HEAD'], cwd=src, text=True).strip()
    if actual != pin['commit']:
        raise SystemExit(f'Existing source is {actual}, expected {pin["commit"]}; use a fresh build directory.')
    if not args.fastqvm:
        apply_windows_overlay(args.repo, src)
    run('git', 'submodule', 'update', '--init', '--depth', '1', 'util/mlib', cwd=src)
    lzfse = args.work / 'lzfse'
    dependency = sources['lzfse']
    if not (lzfse / '.git').exists():
        lzfse.mkdir(parents=True, exist_ok=True)
        run('git', 'init', '-q', str(lzfse))
        run('git', 'config', 'core.autocrlf', 'false', cwd=lzfse)
        run('git', 'remote', 'add', 'origin', dependency['url'], cwd=lzfse)
        run('git', 'fetch', '--depth', '1', 'origin', dependency['commit'], cwd=lzfse)
        run('git', 'checkout', '--detach', dependency['commit'], cwd=lzfse)
    actual = subprocess.check_output(['git', 'rev-parse', 'HEAD'], cwd=lzfse, text=True).strip()
    if actual != dependency['commit']:
        raise SystemExit('LZFSE source does not match its pinned revision.')


if __name__ == '__main__':
    main()
