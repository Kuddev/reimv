#!/usr/bin/env python3
"""Collect portable Linux FastQVM libraries and their exact distro sources."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess


def owner_of(path):
    # ldd often names a symlink, and dpkg may record a pre-usrmerge path.
    path = path.resolve()
    candidates = [str(path)]
    if str(path).startswith('/usr/lib/'):
        candidates.append(str(path)[4:])
    for candidate in candidates:
        result = subprocess.run(['dpkg-query', '-S', candidate], text=True, capture_output=True)
        for line in result.stdout.splitlines():
            package, _, installed = line.partition(': ')
            if installed == candidate:
                return package
    raise SystemExit(f'Cannot identify distro package for {path}')


def collect(runtime, source_dir):
    licenses = runtime / 'licenses'
    licenses.mkdir(exist_ok=True)
    lib = runtime / 'lib'
    renderer = 'libreims_vgpu_c.so'
    host = re.compile(r'^(?:ld-linux|linux-vdso|libc\.|libm\.|libdl\.|libpthread\.|librt\.|libresolv\.|libvulkan\.so(?:\.|$))')
    # restore-tools is already relocated and hashed by its own file manifest.
    queue = [runtime / 'fastqvm', runtime / 'qemu-img', lib / renderer]
    seen = {renderer}
    packages = {}
    env = dict(os.environ, LD_LIBRARY_PATH=str(lib))
    while queue:
        binary = queue.pop()
        # Meson can link the renderer by absolute path when it has no SONAME.
        needed = subprocess.check_output(['patchelf', '--print-needed', str(binary)], text=True)
        for name in needed.splitlines():
            if '/' in name:
                if Path(name).name != renderer:
                    raise SystemExit(f'Nonportable dependency of {binary}: {name}')
                subprocess.run(['patchelf', '--replace-needed', name, renderer, str(binary)], check=True)
        rpath = '$ORIGIN' if binary.parent == lib else '$ORIGIN/lib'
        subprocess.run(['patchelf', '--set-rpath', rpath, str(binary)], check=True)
        output = subprocess.check_output(['ldd', str(binary)], text=True, env=env)
        if 'not found' in output:
            raise SystemExit('Missing dependency of ' + str(binary) + '\n' + output)
        for name, path in re.findall(r'^\s*(\S+)\s+=>\s+(/\S+)\s', output, re.M):
            if name in seen or host.match(name):
                continue
            seen.add(name)
            target = lib / name
            path = Path(path)
            package = owner_of(path)
            shutil.copy2(path, target)
            queue.append(target)
            source = subprocess.check_output(['dpkg-query', '-W', '-f=${source:Package}=${source:Version}', package], text=True)
            packages[package] = source
            notice = Path('/usr/share/doc') / package.split(':')[0] / 'copyright'
            if notice.is_file():
                shutil.copy2(notice, licenses / (package.replace(':', '-') + '-copyright'))
    for source in sorted(set(packages.values())):
        subprocess.run(['apt-get', 'source', '--download-only', source], cwd=source_dir, check=True)
    return packages


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--runtime', type=Path, required=True)
    parser.add_argument('--sources', type=Path, required=True)
    args = parser.parse_args()
    runtime = args.runtime.resolve()
    source_dir = args.sources.resolve()
    source_dir.mkdir(parents=True, exist_ok=True)
    output = runtime / 'manifest.json'
    output.unlink(missing_ok=True)
    for name in ('QEMU-COPYING', 'NOTICE', 'renderer-manifest.json', 'restore-tools/sinapis-restore-core',
                 'restore-tools/manifest.json'):
        if not (runtime / name).is_file():
            raise SystemExit(f'Missing runtime file: {name}')
    if any((runtime / 'lib').glob('libvulkan.so*')):
        raise SystemExit('Do not bundle the host Vulkan loader')
    packages = collect(runtime, source_dir)
    scripts = Path(__file__).resolve().parent
    manifest = json.loads((scripts / 'sources.json').read_text(encoding='utf-8'))
    del manifest['qemu'], manifest['vphone_linux_reference']
    manifest.update(name='fastqvm', platform='linux-amd64', executable='fastqvm',
                    fastqvm=json.loads((scripts / 'fastqvm.json').read_text(encoding='utf-8')),
                    system_libraries=packages)
    manifest['capabilities'].update(
        graphics=True,
        frames_shm=True,
        input_touch=True,
        input_keyboard=True,
        memory_snapshot=True,
        ios_boot_verified=False,
    )
    manifest['capability_status']['graphics'] = {
        'state': 'implemented',
        'verification': 'Synthetic FastQVM frame publisher gate only; host Vulkan and guest display not verified by packaging.',
    }
    manifest['capability_status']['input_touch'] = {
        'state': 'implemented',
        'verification': 'QMP absolute touch through the built-in USB touchscreen; guest input not verified by packaging.',
    }
    manifest['capability_status']['input_keyboard'] = {
        'state': 'implemented',
        'verification': 'QMP keyboard events through the built-in USB keyboard; guest input not verified by packaging.',
    }
    manifest['capability_status']['memory_snapshot'] = {
        'state': 'implemented',
        'verification': 'FastQVM qcow2 VM state snapshot support enabled; Linux iOS guest resume requires host acceptance.',
    }
    manifest['files'] = {}
    for p in sorted(runtime.rglob('*')):
        if p.is_file():
            with p.open('rb') as file:
                manifest['files'][p.relative_to(runtime).as_posix()] = hashlib.file_digest(file, 'sha256').hexdigest()
    output.write_text(json.dumps(manifest, indent=2) + '\n', encoding='utf-8')


if __name__ == '__main__':
    main()
