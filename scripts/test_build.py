import hashlib
import io
import json
from pathlib import Path
import stat
import tarfile
import tempfile
import unittest
from unittest.mock import patch
import zipfile

import build


class LinuxBuildTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.engine = self.root / f"reimv-engine-{build.VERSION}-linux-amd64.tar.gz"
        for name in ("docs/linux.md", "README.md", "LICENSE", "assets/icons/icon.png",
                     "assets/icons/LICENSE", "third_party/mujica/THIRD_PARTY_NOTICES.md",
                     "third_party/go/LICENSE", "third_party/go/PATENTS", "vendor/modules.txt"):
            path = self.root / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(name)

    def make_engine(self, schema=1, platform="linux-amd64", omit=None, no_exec=None):
        executables = ("fastqvm", "qemu-img", "restore-tools/sinapis-restore-core")
        with tarfile.open(self.engine, "w:gz") as archive:
            for name in (*executables, "manifest.json", "NOTICE", "QEMU-COPYING",
                         "restore-tools/manifest.json", "lib/libreims_vgpu_c.so"):
                if name == omit:
                    continue
                entry = tarfile.TarInfo("./" + name)
                if name in executables and name != no_exec:
                    entry.mode = 0o755
                data = (json.dumps({"schema": schema, "platform": platform}).encode()
                        if name == "manifest.json" else b"engine-only")
                entry.size = len(data)
                archive.addfile(entry, io.BytesIO(data))

    def package(self, *options, target="linux-amd64"):
        def fake_go(argv, env):
            Path(argv[argv.index("-o") + 1]).write_bytes(b"launcher")

        argv = ["build.py", "--go", "fake-go", "--target", target, *options]
        with patch.object(build, "ROOT", self.root), patch("sys.argv", argv), \
                patch.object(build, "run", side_effect=fake_go) as run, \
                patch.object(build.subprocess, "check_output", return_value="mock"), \
                patch("sys.stdout", io.StringIO()), patch("sys.stderr", io.StringIO()):
            build.main()
        return next(arg for arg in run.call_args.args[0] if arg.startswith("-ldflags="))

    def test_pinned_linux_packages(self):
        self.make_engine()
        flags = self.package("--linux-engine", str(self.engine))
        size = self.engine.stat().st_size
        digest = hashlib.sha256(self.engine.read_bytes()).hexdigest()
        self.assertIn(" -X github.com/Kuddev/reimv/internal/nativecomponents.linuxEnginePin="
                      f"{build.VERSION}:{size}:{digest}", flags)
        base = self.root / "build" / f"reimv-{build.VERSION}-linux-amd64"
        zip_path, tar_path = Path(str(base) + ".zip"), Path(str(base) + ".tar.gz")
        for path in (zip_path, tar_path):
            expected = hashlib.sha256(path.read_bytes()).hexdigest()
            self.assertEqual(Path(str(path) + ".sha256").read_text(), f"{expected}  {path.name}\n")
        with zipfile.ZipFile(zip_path) as z, tarfile.open(tar_path) as tar:
            self.assertEqual(set(z.namelist()), set(tar.getnames()))
            self.assertTrue({"reimv", "docs/linux.md", "LICENSE", "README.md", "licenses/go/LICENSE"}
                            <= set(z.namelist()))
            for entry in z.infolist():
                name = entry.filename
                mode = 0o755 if name == "reimv" else 0o644
                self.assertEqual(entry.create_system, 3)
                self.assertEqual(entry.external_attr >> 16, stat.S_IFREG | mode)
                self.assertEqual(tar.getmember(name).mode, mode)
                self.assertEqual(z.read(name), tar.extractfile(name).read())
                self.assertNotIn(b"engine-only", z.read(name))
            self.assertNotIn(self.engine.name, z.namelist())
            self.assertEqual(json.loads(z.read("BUILD.json"))["linux_engine"],
                             {"version": build.VERSION, "bytes": size, "sha256": digest})

    def test_standalone(self):
        self.assertNotIn("linuxEnginePin", self.package())
        with zipfile.ZipFile(next((self.root / "build").glob("*.zip"))) as z:
            self.assertIsNone(json.loads(z.read("BUILD.json"))["linux_engine"])

    def test_invalid_engine(self):
        with self.assertRaisesRegex(ValueError, "filename"):
            build.linux_engine_pin(self.root / "other.tar.gz")
        for options in ({"schema": 2}, {"platform": "linux-arm64"}, {"omit": "NOTICE"},
                        {"omit": "restore-tools/manifest.json"}, {"no_exec": "fastqvm"},
                        {"no_exec": "qemu-img"}, {"no_exec": "restore-tools/sinapis-restore-core"}):
            with self.subTest(options=options), self.assertRaises(ValueError):
                self.make_engine(**options)
                build.linux_engine_pin(self.engine)

    def test_wrong_target(self):
        self.make_engine()
        with self.assertRaises(SystemExit) as error:
            self.package("--linux-engine", str(self.engine), target="linux-arm64")
        self.assertEqual(error.exception.code, 2)

    def test_archive_size_limit(self):
        path = self.root / "large.tar.gz"
        with path.open("wb") as out:
            out.truncate(40_000_001)
        with self.assertRaisesRegex(SystemExit, "40 MB"):
            build.checksum(path)


if __name__ == "__main__":
    unittest.main()
