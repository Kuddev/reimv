#!/usr/bin/env python3
"""Offline Linux packaging and source-selection checks; no engine build or downloads."""
import hashlib
import importlib.util
import json
from pathlib import Path
import sys
import subprocess
import tempfile
import unittest
from unittest.mock import patch

SCRIPTS = Path(__file__).resolve().parent
PIN = json.loads((SCRIPTS / 'fastqvm.json').read_text())


def load(name):
    spec = importlib.util.spec_from_file_location(name, SCRIPTS / (name + '.py'))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


class FastQVMTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)

    def test_prepare_only_applies_overlay_to_windows(self):
        prepare = load('prepare')
        sources = json.loads((SCRIPTS / 'sources.json').read_text())
        for options, pin in [(['--fastqvm'], PIN), ([], sources['qemu'])]:
            with self.subTest(options=options), \
                    patch.object(sys, 'argv', ['prepare', '--repo', str(SCRIPTS.parents[1]), '--work', str(self.root), *options]), \
                    patch.object(prepare, 'apply_windows_overlay') as overlay, \
                    patch.object(prepare, 'run') as run, \
                    patch.object(prepare.subprocess, 'check_output', side_effect=[pin['commit'], sources['lzfse']['commit']]):
                prepare.main()
                run.assert_any_call('git', 'remote', 'add', 'origin', pin['url'], cwd=self.root / 'qemu')
                run.assert_any_call('git', 'checkout', '--detach', pin['commit'], cwd=self.root / 'qemu')
                self.assertEqual(overlay.called, not options)

    def test_display_uses_fastqvm_and_failure_removes_stale_evidence(self):
        build = self.root / 'build'
        build.mkdir()
        src = self.root / 'qemu'
        for name in ('ui/sinapis-display.c', 'ui/sinapis-direct.h', 'ui/sinapis-damage.h',
                     'ui/sinapis-pixels.h', 'include/ui/sinapis-display.h', 'include/ui/sinapis_frames.h'):
            (src / name).parent.mkdir(parents=True, exist_ok=True)
            (src / name).write_bytes(b'fixture')
        report = self.root / 'display-smoke.json'
        file = '../qemu/ui/sinapis-display.c'
        command = {'file': file, 'directory': str(build), 'arguments': ['cc', '-DG_DISABLE_ASSERT', '-c', file]}
        (build / 'compile_commands.json').write_text(json.dumps([command]))
        with patch.object(sys, 'argv', ['display', '--build', str(build), '--out', str(report)]), \
                patch.object(sys, 'platform', 'linux'), patch.object(subprocess, 'check_output', return_value=''), \
                patch.object(subprocess, 'run') as run:
            load('display-test')
            compile_args = run.call_args_list[0].args[0]
            self.assertIn(str(src), compile_args)
            self.assertIn('-UG_DISABLE_ASSERT', compile_args)
            self.assertIn('--packed', run.call_args.args[0])
            inputs = json.loads(report.read_text())['sources']
            self.assertEqual(inputs['fastqvm/ui/sinapis-display.c'], hashlib.sha256(b'fixture').hexdigest())
            self.assertNotIn('engine/qemu/ui/sinapis-display.c', inputs)
            run.side_effect = [None, None, subprocess.CalledProcessError(1, 'packed')]
            with self.assertRaises(subprocess.CalledProcessError):
                load('display-test')
            self.assertFalse(report.exists())

    def test_package_nested_manifest_host_vulkan_and_transitive_libs(self):
        package = load('package-linux')
        runtime = self.root / 'runtime'
        renderer = 'libreims_vgpu_c.so'
        for name in ('fastqvm', 'qemu-img', 'lib/' + renderer, 'NOTICE', 'QEMU-COPYING',
                     'renderer-manifest.json', 'restore-tools/manifest.json', 'restore-tools/sinapis-restore-core'):
            target = runtime / name
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_bytes(b'original')
        for name in ('a.so', 'b.so'):
            (self.root / name).write_bytes(b'library')

        def output(cmd, **kwargs):
            tool, binary = cmd[0], Path(cmd[-1]).name
            if tool == 'patchelf':
                return '/build/' + renderer if binary == 'fastqvm' else ''
            if tool == 'dpkg-query':
                return 'example=1.2'
            self.assertEqual(tool, 'ldd')
            dep = {renderer: 'a.so', 'a.so': 'b.so'}.get(binary)
            return 'libvulkan.so.1 => /host/libvulkan.so.1 (0x1)\n' + (
                f'{dep} => /host/{dep} (0x2)\n' if dep else '')

        def copy(path, target):
            target.write_bytes((self.root / path.name).read_bytes())

        with patch.object(sys, 'argv', ['package', '--runtime', str(runtime), '--sources', str(self.root / 'sources')]), \
                patch.object(package, 'owner_of', return_value='example:amd64'), \
                patch.object(package.shutil, 'copy2', side_effect=copy), \
                patch.object(package.subprocess, 'check_output', side_effect=output), \
                patch.object(package.subprocess, 'run') as run:
            package.main()
        manifest = json.loads((runtime / 'manifest.json').read_text())
        self.assertEqual(manifest['fastqvm'], PIN)
        self.assertNotIn('qemu', manifest)
        self.assertEqual(manifest['platform'], 'linux-amd64')
        self.assertFalse(manifest['capabilities']['ios_boot_verified'])
        self.assertEqual(manifest['files']['restore-tools/manifest.json'], hashlib.sha256(b'original').hexdigest())
        self.assertNotIn('manifest.json', manifest['files'])
        self.assertNotIn('lib/libvulkan.so.1', manifest['files'])
        self.assertIn('lib/b.so', manifest['files'])
        calls = [call.args[0] for call in run.call_args_list]
        self.assertFalse(any('restore-tools' in str(cmd) for cmd in calls))
        self.assertIn(['patchelf', '--replace-needed', '/build/' + renderer, renderer, str(runtime / 'fastqvm')], calls)
        self.assertIn(['patchelf', '--set-rpath', '$ORIGIN/lib', str(runtime / 'fastqvm')], calls)
        self.assertIn(['patchelf', '--set-rpath', '$ORIGIN', str(runtime / 'lib/b.so')], calls)
        self.assertEqual(calls.count(['apt-get', 'source', '--download-only', 'example=1.2']), 1)


if __name__ == '__main__':
    unittest.main()
