<div align="center">

<img src="assets/reimv-icon.svg" width="128" height="128" alt="ReimV" />

# ReimV

**A lightweight, native cross-platform virtual machine launcher built with Go and Mujica UI**

Windows x64 release · [Download ReimV v0.1.8](https://github.com/Kuddev/reimv/releases/tag/v0.1.8) · [FastQVM engine source](https://github.com/Kuddev/fastqvm)

<p>
  <a href="https://reimv.ketty.ccwu.cc"><img src="https://img.shields.io/badge/Website-reimv.ketty.ccwu.cc-0023FB?style=for-the-badge" alt="Website" /></a>
  <img src="https://img.shields.io/badge/QQ%20Group-1138533006-1677FF?style=for-the-badge&logo=qq&logoColor=white" alt="QQ Group 1138533006" />
  <a href="assets/wechat-group-qr.jpg"><img src="https://img.shields.io/badge/WeChat-Join%20Group-07C160?style=for-the-badge&logo=wechat&logoColor=white" alt="WeChat Group" /></a>
  <a href="https://linux.do"><img src="https://img.shields.io/badge/Community-linux.do-FFB003?style=for-the-badge&logo=discourse&logoColor=white" alt="linux.do" /></a>
</p>

<p>
  <a href="https://github.com/Kuddev/reimv/stargazers"><img src="https://img.shields.io/github/stars/Kuddev/reimv?style=flat-square&logo=github&color=060E31" alt="GitHub Stars" /></a>
  <a href="https://github.com/Kuddev/reimv/releases"><img src="https://img.shields.io/github/v/release/Kuddev/reimv?style=flat-square&label=Release&color=0023FB" alt="Release" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/Kuddev/reimv?style=flat-square&color=060E31" alt="License" /></a>
</p>

<details>
  <summary>WeChat Group QR Code (valid until Dec 27)</summary>
  <br />
  <img src="assets/wechat-group-qr.jpg" width="220" alt="ReimV WeChat Group QR Code" />
</details>

**English** · [简体中文](README.zh-CN.md)

</div>

---

<p align="center">
  <img src="docs/screenshots/preview/workspace.jpg" width="1040" alt="ReimV on Windows with an iPhone 16 in the library and a separate portrait window" />
</p>

**Run an existing iOS device in its own window.** Start it from the library, swipe up from the bottom of the screen, and use the side toolbar for screenshots and other controls. The overview stays in sync with the device window.

[**Download the Windows x64 launcher**](https://github.com/Kuddev/reimv/releases/download/v0.1.8/reimv-0.1.8-windows-amd64.zip) · [Setup guide](docs/windows-test.md) · [IPA development](docs/windows-ios-devloop.md)

**Engine update:** The [v0.1.8 engine package](https://github.com/Kuddev/reimv/releases/download/v0.1.8/reimv-engine-0.1.8-windows-amd64.zip) includes the FastQVM and renderer changes. Updating the launcher alone does not change an existing VM’s runtime. See [upgrade instructions](docs/windows-test.md#renderer-update).

> **Before you download:** The Windows x64 launcher is unsigned. Restore and firmware helpers remain available under [`native-components`](https://github.com/Kuddev/reimv/releases/tag/native-components). No Apple firmware, images or credentials are bundled.
>
> **Apple software disclaimer:** ReimV is independent of Apple Inc. It does not host, mirror or distribute Apple proprietary source code, OS images, firmware, ROMs or preinstalled systems. When requested, your computer retrieves Apple firmware directly from Apple. Use only software and hardware authorized by the applicable licenses. [Full disclaimer](DISCLAIMER.md)

## Installation progress

<p align="center">
  <img src="docs/screenshots/preview/install.gif" width="918" alt="A phone assembles in layers as the active task advances from 0% to 100%" />
</p>

The front card shows the active step, progress and transfer speed. The remaining devices wait behind it. This animation uses sample data rendered by [ReimV Studio](docs/studio.md), not a recording of a firmware installation.

<details>
  <summary>See boot, lock screen, home screen and both themes</summary>
  <p><img src="docs/screenshots/preview/boot-to-home.jpg" width="1040" alt="Three real captures from a prepared iPhone 16 running iOS 26.6.2 on Windows: boot, lock screen and home screen" /></p>
  <p>The boot and desktop images are captures from different moments of a Windows x64 test with a prepared iOS 26.6.2 device. The layouts below use sample data.</p>
  <p><img src="docs/screenshots/preview/device-dark.jpg" width="1040" alt="Dark device overview with display and hardware controls" /></p>
  <p><img src="docs/screenshots/preview/queue.jpg" width="1040" alt="Light theme with a stacked installation queue and progress beside the device name" /></p>
</details>

## Key Capabilities

- **Native desktop and CLI:** Manage devices, check available storage before creating a device, and adjust resolution and refresh rate after shutdown. Built with Go and [Mujica UI](https://github.com/Kuddev/mujica-ui), with light and dark themes, English and Chinese, and reduced motion.
- **Virtualized Performance:** 1,000-device library paints in ~0.50 ms with zero heap allocations on the warmed Linux arm64 reference host, alongside bounded command search, log drawer, cancellable tasks, and diagnostic export.
- **Shutdown protection:** Choose what to do with running devices when closing the launcher. ReimV keeps the disk locked until the engine exits. Forced shutdown requires confirmation after a normal shutdown times out.
- **Interactive Device Input & Audio:** 120 Hz device input queue with two-finger scroll continuation, wheel merging, and target switching; VirtIO audio support over DirectSound with underrun/buffer-loss recovery when paired with the signed guest HAL.
- **IPA Development Loop:** XML/binary plist inspection, streaming upload, installation, launch, crash log retrieval, and separate receipts for installation status, process PID, and RunningBoard foreground verification.
- **Baseline Snapshots & AI Automation (MCP):** External `qcow2` baseline snapshots with SHA-256 verification and a native stdio MCP JSON-RPC 2.0 server (`reimv mcp`) over `virtio-vsock` offering semantic UI tree tools (`ios_ui_snapshot`, `ios_ui_query`, `ios_ui_click`, `ios_ui_fill`, `ios_ui_wait_for`, `ios_ui_assert`, `ios_ui_diff`).
- **Verifiable Runtime Cache:** Pinned TOML runtime recipes, SHA-256 content cache, resumable range downloads, single-file mirror overrides, HTTP(S)/SOCKS5 proxies, and cache cleanup.

> **Resuming Windows setup:** Exit the old launcher and its background service. For iPhone 16 / iOS 26.6.2 (23G90), open the same data directory in v0.1.8 and resume or retry the existing task. For older unsupported iOS 27 tasks, start a separate 26.6.2 setup instead. See the [recovery guide](docs/windows-test.md#setup-retry).

## FastQVM Engine Benchmarks (vs. QEMU / `qemu-vphone`)

Measured on the same Windows 11 x64 host (AMD Ryzen 9 8940HX, 16 cores / 32 threads) using `scripts/ios-engine/tests/tcg-compare.py` with identical bare-metal AArch64 (`apple-gxf`) workloads, 64 MiB TB buffer, 8 alternating pairs per test, and verified operation counts and checksums. Compares current [FastQVM](https://github.com/Kuddev/fastqvm) (`2ee6f5a`) against `qemu-vphone` (`43f3f0a`, bundled with `vphone-windows v0.5.43`) and the previous FastQVM baseline (`12280ec`). Values are median execution times in milliseconds (lower is better):

| Workload | `qemu-vphone` (`43f3f0a`) | FastQVM baseline (`12280ec`) | FastQVM current (`2ee6f5a`) | vs. `qemu-vphone` | Pair wins |
| --- | ---: | ---: | ---: | ---: | ---: |
| Cold translation (`cold`) | 97.878 | 67.852 | **59.813** (58.547 vs. baseline) | **-38.89%** | 8/8 |
| Indirect branch (`branch`) | 72.385 | 56.326 | **56.237** | **-22.31%** | 8/8 |
| Direct jump (`direct`, default) | 2.197 | 5.932 | **2.127** | **-3.23%** | 8/8 |
| Switch dispatch (`switches`) | 133.162 | 90.442 | **91.756** | **-31.09%** | 8/8 |
| 2-CPU direct remap (`direct-remap`) | 126.340 | 44.063 | **45.225** | **-64.20%** | 8/8 |
| 2-CPU return remap (`return-remap`) | 175.966 | 133.407 | **132.642** | **-24.62%** | 8/8 |

- **iOS 26.6.2 Cold Boot & Memory Decommit:** On the same host (3 GiB RAM, 4 vCPUs), cold boot to `health_ok` measured `151.62 s`, `144.20 s`, and `134.98 s` across three runs (down from `185.10 s` previously). With the separated `tb_arena` (192 B compact TB, 40% smaller than upstream's 320 B 5-exit layout), a `1536 MiB` pure code buffer holds ~3.01–3.04M translated blocks with zero full flushes prior to readiness and decommits ~551–584 MiB back to Windows on flush (111–120 ms).
- **Default Launcher Policy:** ReimV enables `REIMV_TCG_LONG_TB=3` and `REIMV_TCG_TB_ARENA=1` by default (both overridable with `=0`), clamps default vCPUs to physical / P-core counts, and uses `tiered` P-core thread pinning on hybrid CPUs with limited P-cores.
- **Measurement Boundary:** Bare-metal microbenchmarks measure CPU translation and branch execution only; end-to-end frame rate remains subject to host GPU drivers, memory headroom, and guest background activity.

## Quickstart

### Windows Native

Extract the ReimV launcher to a writable directory and place the native FastQVM engine (`fastqvm.exe` with its DLLs and manifest) inside the `engine` subdirectory. Older QEMU bundles must be updated to FastQVM before starting a native iOS device. Open PowerShell in the launcher directory, adjust paths and capacity as needed, and replace `VM_ID` with the identifier returned by `vm create` (skip `vm create` for an already registered device):

```powershell
.\reimvctl.exe doctor
.\reimvctl.exe vm create --engine reimv-ios --name iPhone16 --directory 'D:\ReimVVMs\iPhone16' --runtime "$PWD\engine" --cpus 4 --memory-gib 4 --disk-gib 32 --cid 3
.\reimvctl.exe vm list
.\reimvctl.exe vm start VM_ID
.\reimvctl.exe vm status VM_ID
.\reimv.exe
```

Unlock the guest in the device viewport, install IPAs once the guest agent is ready, and use `.\reimvctl.exe vm stop VM_ID` for a graceful shutdown. The close dialog lets you choose whether to shut down active devices or leave them running. See [docs/windows-test.md](docs/windows-test.md) and [docs/windows-ios-devloop.md](docs/windows-ios-devloop.md).

### Linux x64 preview

[Installation, checks and release instructions](docs/linux.md) · Extract `reimv-*-linux-amd64.tar.gz` on an executable filesystem. Run `./reimv` for the desktop or `./reimv doctor` to check the host. The launcher contains no engine or guest images. Native restore requires the matching Linux FastQVM package. Linux iOS boot has not yet been verified for this release.

### Linux / WSL CLI

Register and control an existing `vphone-linux` bundle:

```sh
reimv doctor
reimv vm create --engine vphone-linux --name myphone --directory /absolute/path/to/vm --runtime /absolute/path/to/vphone-linux --cid 3 --endpoint vsock://3:1339
reimv vm list
reimv vm start VM_ID
reimv ios health --endpoint vsock://3:1339
reimv ipa inspect ./Example.ipa
reimv ios install --endpoint vsock://3:1339 --launch ./Example.ipa
reimv ios launch --endpoint vsock://3:1339 dev.example.app
reimv vm log VM_ID
reimv vm stop VM_ID
```

Put flags before positional arguments. Structured results go to stdout, stage progress and errors go to stderr, and failed or cancelled commands exit nonzero. When installation succeeds before launch fails, the result retains `installed: true`.

On macOS, prepare research mode and a bundle with [vphone-cli](https://github.com/Lakr233/vphone-cli), then register it using `--engine vphone-cli --runtime /absolute/path/to/vphone-cli`. Guest HTTP forwarding must be explicitly configured on loopback upstream.

### Downloads and Cache

In the new device wizard, select an **Image only** version to save a stock iPhone 16 IPSW from Apple (iOS 26.x, 27.0, 27.0.1 or 27.2). Browse for a folder or use `IPSW` under your data directory. Select the same version and destination to resume. Configure proxies in Settings → Network. Downloading does not create a VM or imply signing or boot support. Windows automatic setup still requires iOS 26.6.2 (23G90).

```powershell
.\reimvctl.exe ios images
.\reimvctl.exe ios download --version 27.2 --directory D:\IPSW
```

Release notes appear once per version after onboarding and can be reopened from Settings → About. Update the daemon along with the launcher to use the new commands.

```sh
reimv recipe list
reimv runtime fetch --proxy http://127.0.0.1:7890 ios-vphone-macos
reimv cache list
reimv cache remove SHA256
reimv cache prune-ios --data-dir DIR TASK_ID
```

Completed built-in iPhone 16 (23G90) setups automatically retire verified, reproducible staging images. For an older completed task, `prune-ios` previews the files; add `--apply` before the task ID to remove them. Supply the absolute data directory and the ID from `tasks/<ID>.json`. This does not compact VM disks, remove snapshots, or discard resumable installations. Rebuilding installation media can require a fresh download.

Rerun an interrupted download to resume automatically. Use `--cache DIR` to select a cache directory and `--mirror URL` to supply an alternate download URL for a single-file recipe while keeping its pinned SHA-256 check. Standard proxy environment variables apply when `--proxy` is omitted.

## Build from Source

Requires Go 1.26+ and Python 3 (for packaging). The default Linux launcher cross-compiles with pure Go and loads X11/XCB, Vulkan and Pango/Cairo at runtime; macOS GUI builds require CGO and the Apple SDK on macOS.

```sh
go test -mod=vendor ./...
go vet -mod=vendor ./...
go run -mod=vendor ./cmd/reimv
python3 scripts/build.py
```

- Portable archives include `BUILD.json` and SHA-256 manifests; packaging fails if an archive exceeds 40 MB.
- Development preview packages are unsigned and macOS `.app` bundles are not notarized. Check actual GitHub Release attachments for download URLs, architectures, and SHA-256 checksums.
- Mujica UI is vendored at `reimv-polish` commit `a9b3347`, requiring no private tokens to build.

## Documentation and Licenses

- [Architecture](docs/architecture.md) · [UI Specification](docs/ui-spec.md) · [Mujica Integration](docs/mujica-ui.md)
- [AI API Contract Draft](docs/ai-api.md) · [Validation Record](docs/validation.md) · [Upstream Versions](docs/upstream.md) · [Third-Party Notices](THIRD_PARTY_NOTICES.md)

ReimV source code is licensed under [Apache-2.0](LICENSE). Runtime components and [FastQVM](https://github.com/Kuddev/fastqvm) retain their respective upstream licenses. ReimV packages contain no guest OS images.
