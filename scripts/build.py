#!/usr/bin/env python3
"""Build native launchers and a portable archive; never download guest OS assets."""
import argparse
import hashlib
import io
import json
import os
from pathlib import Path
import plistlib
import shutil
import stat
import subprocess
import sys
import tarfile
import zipfile

ROOT = Path(__file__).resolve().parents[1]
VERSION = "0.1.9-rc.5"


def linux_engine_pin(path):
    expected = f"reimv-engine-{VERSION}-linux-amd64.tar.gz"
    if path.name != expected:
        raise ValueError(f"expected filename {expected}")
    executables = {"fastqvm", "qemu-img", "restore-tools/sinapis-restore-core"}
    required = executables | {"manifest.json", "lib/libreims_vgpu_c.so", "NOTICE",
                              "QEMU-COPYING", "restore-tools/manifest.json"}
    if not 0 < path.stat().st_size <= 1 << 30:
        raise ValueError("engine archive must be non-empty and at most 1 GiB")
    seen = set()
    with path.open("rb") as source:
        with tarfile.open(fileobj=source, mode="r:gz") as engine:
            for member in engine:
                name = member.name.removeprefix("./")
                if name not in required:
                    continue
                if name in seen or not member.isfile():
                    raise ValueError(f"expected a single regular file: {name}")
                seen.add(name)
                if name in executables and not member.mode & 0o111:
                    raise ValueError(f"not executable: {name}")
                if name == "manifest.json":
                    manifest = json.load(engine.extractfile(member))
                    if (not isinstance(manifest, dict) or type(manifest.get("schema")) is not int
                            or manifest["schema"] != 1 or manifest.get("platform") != "linux-amd64"):
                        raise ValueError("expected manifest.json schema 1, platform linux-amd64")
        if required - seen:
            raise ValueError("missing files: " + ", ".join(sorted(required - seen)))
        source.seek(0)
        digest = hashlib.sha256()
        for chunk in iter(lambda: source.read(1024 * 1024), b""):
            digest.update(chunk)
        return {"version": VERSION, "bytes": source.tell(), "sha256": digest.hexdigest()}


def write_linux_archives(archive, files, extra):
    # Host permissions (especially on Windows) do not describe the Linux package.
    with zipfile.ZipFile(archive, "w") as z, tarfile.open(archive.with_suffix(".tar.gz"), "w:gz") as tar:
        def add(name, data):
            mode = 0o755 if name in ("reimv", "reimv-frame-capture") else 0o644
            entry = zipfile.ZipInfo(name)
            entry.create_system = 3  # Unix
            entry.external_attr = (stat.S_IFREG | mode) << 16
            z.writestr(entry, data, compress_type=zipfile.ZIP_DEFLATED, compresslevel=9)
            info = tarfile.TarInfo(name)
            info.mode = mode
            info.size = len(data)
            tar.addfile(info, io.BytesIO(data))

        for source, name in files:
            add(name, source.read_bytes())
        for name, data in extra:
            add(name, data)


def checksum(archive):
    size = archive.stat().st_size
    if size > 40_000_000:
        raise SystemExit(f"Portable archive exceeds the 40 MB acceptance target: {archive.name}")
    digest = hashlib.sha256(archive.read_bytes()).hexdigest()
    archive.with_name(archive.name + ".sha256").write_bytes(f"{digest}  {archive.name}\n".encode())
    return {"archive": str(archive), "bytes": size, "sha256": digest}


def run(argv, env=None):
    subprocess.run(argv, cwd=ROOT, env=env, check=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--go", default=shutil.which("go"), help="Go executable")
    parser.add_argument("--target", choices=[f"{osname}-{arch}" for osname in
                        ("windows", "linux", "darwin") for arch in ("amd64", "arm64")])
    parser.add_argument("--acceptance-tools", action="store_true", help="Include native acceptance scripts and frame capture")
    parser.add_argument("--linux-engine", type=Path, metavar="PATH",
                        help="Pin a separate Linux amd64 engine tarball without bundling it")
    args = parser.parse_args()
    if not args.go:
        parser.error("Go is required; use --go /path/to/go")
    go = str(Path(args.go).resolve())
    target = args.target or subprocess.check_output(
        [go, "env", "GOOS", "GOARCH"], cwd=ROOT, text=True).strip().replace("\n", "-")
    osname, arch = target.split("-")
    pin = None
    if args.linux_engine:
        if target != "linux-amd64":
            parser.error("--linux-engine requires target linux-amd64")
        try:
            pin = linux_engine_pin(args.linux_engine)
        except (OSError, EOFError, tarfile.TarError, ValueError) as exc:
            parser.error(f"--linux-engine: {exc}")
    env = dict(os.environ, GOOS=osname, GOARCH=arch, GOWORK="off",
               CGO_ENABLED="1" if osname == "darwin" else "0")
    output = ROOT / "build" / target
    output.mkdir(parents=True, exist_ok=True)
    ext = ".exe" if osname == "windows" else ""
    gui = output / ("reimv" + ext)
    flags = f"-s -w -X github.com/Kuddev/reimv/internal/app.ReleaseVersion={VERSION}" + (" -H=windowsgui" if osname == "windows" else "")
    if pin:
        flags += (" -X github.com/Kuddev/reimv/internal/nativecomponents.linuxEnginePin="
                  f"{pin['version']}:{pin['bytes']}:{pin['sha256']}")
    run([go, "build", "-mod=vendor", "-trimpath", "-ldflags=" + flags,
         "-o", str(gui), "./cmd/reimv"], env)
    if osname == "windows":
        host_env = dict(os.environ, GOWORK="off")
        run([go, "run", "-mod=vendor", "scripts/iconpack.go", "--exe", str(gui),
             "--version", VERSION.split("-")[0]], host_env)
    files = []
    extra = []
    commit = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT, text=True).strip()
    if osname == "darwin":
        files.append((gui, "ReimV.app/Contents/MacOS/ReimV"))
        files.append((ROOT / "assets/icons/icon.icns", "ReimV.app/Contents/Resources/icon.icns"))
        files.append((gui, "reimv"))
        extra.append(("ReimV.app/Contents/Info.plist", plistlib.dumps({
            "CFBundleIdentifier": "dev.reimv.launcher", "CFBundleName": "ReimV",
            "CFBundleDisplayName": "ReimV", "CFBundleExecutable": "ReimV",
            "CFBundlePackageType": "APPL", "CFBundleIconFile": "icon.icns",
            "CFBundleShortVersionString": VERSION.split("-")[0],
            "CFBundleVersion": "1", "NSHighResolutionCapable": True,
        })))
    else:
        files.append((gui, gui.name))
    if osname == "linux":
        files.append((ROOT / "docs/linux.md", "docs/linux.md"))
        files.append((ROOT / "assets/icons/icon.png", "icons/reimv.png"))
        desktop_entry = (
            "[Desktop Entry]\n"
            "Type=Application\n"
            "Name=ReimV\n"
            "Comment=Native virtual machine launcher for iOS\n"
            "Exec=reimv\n"
            "Icon=reimv\n"
            "Terminal=false\n"
            "Categories=Development;System;Emulator;\n"
        ).encode("utf-8")
        extra.append(("share/applications/reimv.desktop", desktop_entry))
    if osname == "windows":
        helper = output / "reimvctl.exe"
        run([go, "build", "-mod=vendor", "-trimpath", "-ldflags=-s -w",
             "-o", str(helper), "./cmd/reimvctl"], env)
        files.append((helper, helper.name))
    if args.acceptance_tools:
        capture = output / ("reimv-frame-capture" + ext)
        run([go, "build", "-mod=vendor", "-trimpath", "-ldflags=-s -w",
             "-o", str(capture), "./scripts/ios-engine/capture"], env)
        files.extend([(capture, capture.name),
                      (ROOT / "scripts/accept_native.py", "scripts/accept_native.py"),
                      (ROOT / "internal/nativeios/README.md", "internal/nativeios/README.md"),
                      (ROOT / "scripts/ios-engine/README.md", "scripts/ios-engine/README.md")])
    doc_names = ["README.md", "README.zh-CN.md", "DISCLAIMER.md", "LICENSE", "NOTICE", "THIRD_PARTY_NOTICES.md", "docs/studio.md"]
    if osname != "linux":
        doc_names.extend(["docs/windows-test.md", "docs/windows-ios-devloop.md"])
    for name in doc_names:
        source = ROOT / name
        if source.is_file():
            files.append((source, name))
    # Every vendored module carries its own notices, including API and keychain
    # dependencies added after the initial launcher package.
    modules = []
    for line in (ROOT / "vendor/modules.txt").read_text(encoding="utf-8").splitlines():
        if line.startswith("# ") and " => " not in line:
            modules.append(line.split()[1])
    for module in modules:
        for name in ("LICENSE", "LICENSE.txt", "LICENSE.md", "COPYING", "NOTICE", "PATENTS"):
            source = ROOT / "vendor" / module / name
            if source.is_file():
                files.append((source, f"licenses/{module}/{name}"))
    files.extend([(ROOT / "assets/icons/LICENSE", "licenses/lucide/LICENSE"),
                  (ROOT / "third_party/mujica/THIRD_PARTY_NOTICES.md",
                   "licenses/mujica/THIRD_PARTY_NOTICES.md"),
                  (ROOT / "third_party/go/LICENSE", "licenses/go/LICENSE"),
                  (ROOT / "third_party/go/PATENTS", "licenses/go/PATENTS")])
    for source in (ROOT / "third_party/firmware-catalog").glob("*.LICENSE"):
        files.append((source, f"licenses/firmware-catalog/{source.name}"))
    manifest = {"version": VERSION, "commit": commit, "target": target, "contains_guest_images": False,
                "source_dirty": bool(subprocess.check_output(["git", "status", "--porcelain"], cwd=ROOT, text=True).strip()),
                "acceptance_tools": args.acceptance_tools,
                "go": subprocess.check_output([go, "version"], text=True).strip(),
                "files": {name: {"bytes": source.stat().st_size,
                                   "sha256": hashlib.sha256(source.read_bytes()).hexdigest()}
                          for source, name in files}}
    if osname == "linux":
        manifest["linux_engine"] = pin
    extra.append(("BUILD.json", json.dumps(manifest, ensure_ascii=False, indent=2).encode()))
    suffix = f"-acceptance-{commit[:8]}" if args.acceptance_tools else ""
    archive = ROOT / "build" / f"reimv-{VERSION}-{target}{suffix}.zip"
    if osname == "linux":
        write_linux_archives(archive, files, extra)
    else:
        with zipfile.ZipFile(archive, "w", zipfile.ZIP_DEFLATED, compresslevel=9) as z:
            for source, name in files:
                z.write(source, name)
            for name, data in extra:
                z.writestr(name, data)
    result = checksum(archive)
    if osname == "linux":
        result["tar_gz"] = checksum(archive.with_suffix(".tar.gz"))
    print(json.dumps(result, ensure_ascii=False))


if __name__ == "__main__":
    main()
