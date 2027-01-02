# Native Apple-PV renderer

The Apple-PV renderer stays pinned to `YahiaAngelo/reims-vgpu@3b74486` with its
matching `metal2vulkan@6adfad1`. The newer Windows renderer removes the Apple-PV
C entry points used by the iOS board, so substituting its library is not ABI
compatible. The existing `rvg_device_*`, `rvg_display_*`, `rvg_frame_*` and
`rvg_iosurface_device_*` call surface must remain available for this board.

## Build inputs

Run `python3 scripts/ios-engine/renderer/prepare.py WORK` from the repository.
The preparer checks both upstream revisions, applies the ordered patch series
and copies the platform overlays. Reusing a tree with a matching patch prefix
is supported. For a conflicting tree, use an empty build directory.

A new development tree leaves 1.41 GiB of upstream validation observations
in Git instead of writing them to the working directory. The renderer build,
fixtures and authored cases remain available. Use `--full-source` in a fresh
directory for upstream validation or source packaging. To expand an existing
development tree, run `git -C WORK/metal2vulkan sparse-checkout disable`
with enough space for the observations.

Build both the runtime and corresponding source archives with
`.github/workflows/ios-renderer.yml`. The Windows engine consumes the artifact
and hashes in `../windows-graphics.json`. Changing the patches alone does not
update that binary. Verify both archives before advancing the pin. Retain
upstream licensing and keep guest images, firmware and GPU captures out of Git.

## Reusable Vulkan readback

Patch `0011` in the metal2vulkan series lends a completed host-visible staging
buffer to the next image read on the same device. It is removed from the slot
while in use. Only a successful wait and copy can put it back; concurrent reads
use distinct leases. Neither the GPU wait nor the CPU consumer holds the slot
lock. The slot retains at most one buffer of up to 32 MiB, not one per target.
This removes repeated buffer creation and binding, not the GPU transfer or the
copy into the destination. The Apple-PV C ABI and the released DLL pin do not
change.

To check pixels on a Vulkan host, after preparing `WORK`, run from the repo
root (same Cargo toolchain and target as the renderer):

```sh
examples=WORK/reims-vgpu/crates/reims-vgpu-vulkan/examples
mkdir -p "$examples"
cp scripts/ios-engine/renderer/test-readback.rs "$examples/reimv_readback.rs"
(cd WORK/reims-vgpu && cargo +nightly-2026-11-03 run --release -p reims-vgpu-vulkan --example reimv_readback)
```

Use a development tree, not a source-packaging tree. The probe checks BGRA
pixels and padding over size changes and concurrent consumers, not iOS boot,
presentation rate or application performance.

## AMD Vulkan compatibility (#1)

Patch `0010` selects features by Vulkan `driverID`, not the PCI vendor or OS.
[Issue #1](https://github.com/Kuddev/reimv/issues/1) reports that AMD's
proprietary driver 26.11.2 rejected the generated execution-set/dispatch
layout during device initialization on an RX 6900 XT (`VK_ERROR_UNKNOWN`, -13).
On `AMD_PROPRIETARY` the runtime now leaves
`VK_EXT_device_generated_commands` disabled and uses its existing host step.
Vulkan rendering stays enabled. This does not suppress other Vulkan errors.

Following [metal2vulkan #65](https://github.com/steelbrain/metal2vulkan/pull/65),
`AMD_PROPRIETARY` and `AMD_OPEN_SOURCE` (AMDVLK) build whole graphics pipelines
instead of fast-linking libraries. This avoids the path implicated in multi-pass
queue hangs and AMDVLK fragment errors. AMDVLK retains normal generated-command
selection. RADV, other drivers and missing driver IDs keep both capability checks.

From the repository root, test with Git, Python 3 and Rust (no GPU or Cargo build):

```sh
mkdir -p tmp
curl -fsS https://raw.githubusercontent.com/YahiaAngelo/metal2vulkan/6adfad109541dcfe2a103569eabdfb34bc7c4cf0/crates/metal2vulkan-runtime/src/device/create.rs -o tmp/create.rs
RUSTUP_TOOLCHAIN=nightly-2026-11-03 python3 scripts/ios-engine/renderer/test-driver-policy.py tmp/create.rs
```

The test checks the pristine file digest, applies and reverse-checks the patch
in a temporary directory, then compiles the patched Rust selectors with fake
device capabilities. It checks generated commands and pipeline libraries for
AMD proprietary, AMDVLK, RADV, NVIDIA, an unknown ID and no ID. Earlier patches
do not touch `create.rs`.

This test does not verify a DLL or hardware. `package-windows.py` loads the DLL
and checks all eight required exports. The Windows engine workflow verifies both
same-run archives and packages the DLL with the **engine**, not the launcher.
Its lavapipe smoke test cannot verify AMD hardware. On an affected system,
separately check device creation and sustained multi-pass rendering with the
rebuilt engine.

## Windows mapped-display recovery (#11)

Patch `0015` in the reims-vgpu series separates mapped presentation from ordinary
Metal texture creation. On Windows a refused surface alias (`Ok(None)`) can use
an independent, read-only snapshot. `SINAPIS_VULKAN_COPY_GUEST_MEMORY=1` tries
this upload first for mapped presents. It does not force ordinary guest textures
onto detached images. Successful direct presents stay on the original path by
default. The snapshot covers unprotected single-plane BGRA, RGBA and RGhA pixels
only, strips row padding, and retains the surface for the GPU lifetime. An absent
device, protected content or a Vulkan device loss is not a successful upload.

The first successful upload logs `reims-vgpu: mapped display using a private upload`.
The Windows `test-mapped-display.rs` probe checks exact pixels after overwriting
the original surface, including offset, padded and short-final-row layouts. Run
it in separate processes with the copy switch set to `0` and `1`. A successful
probe is not a guest unlock or sustained rendering test.

## Pipeline cache

For graphical launches the daemon derives a directory from the VM identity
and bundle path under the host user's cache root, `sinapis/pipeline-v1/`.
The renderer uses up to 4 GiB of shader and driver data plus 64 MiB of
pipeline replay records per VM. A full hint queue drops new replay hints
without stalling the render thread. Driver cache data is specific to the
adapter, driver version and pipeline cache UUID.

Set `SINAPIS_PIPELINE_CACHE_DIR=off` in the daemon environment to disable
renderer disk caching. An unusable cache directory also selects in-memory
caching. This setting is independent of the graphics driver's own disk cache.
For a cold-cache measurement, stop the VM and clear only its pipeline cache
subdirectory under `sinapis/pipeline-v1/`.

## Asynchronous pipeline predictions

Set `SINAPIS_PIPELINE_ASYNC=1` in the engine environment before launch to let
the guest continue encoding while Vulkan compiles predicted graphics and
compute pipelines. Predictions use background compiler slots until a draw,
dispatch or submission needs them. Because creation no longer uses the 4.5 s
slice of the 10 s guest FIFO budget, the submission wait deadline widens to
8.0 s to avoid dropping cold first-frame draws (such as cached UI icons on
Intel iGPUs). Strict mode and `REIMS_VGPU_EXACT=pipeline_waits` or `all` keep
their synchronous behavior.

## Windows Intel / AMD host memory and fault reporting

On Windows hosts, `metal2vulkan-runtime` selects its host-memory mode from
the active Vulkan device's PCI vendor ID when no explicit override is set:
Intel (`0x8086`) defaults to synchronized copies (`Copy`, also bypassing
direct `HostRam` chunk imports and mapped display surface aliasing), AMD
(`0x1002`) defaults to `Fallback`, and other adapters keep direct `Import`.
Set `SINAPIS_VULKAN_COPY_GUEST_MEMORY=0` or `REIMV_VULKAN_HOST_MEMORY=import`
to override. When the driver exposes `VK_EXT_device_fault`, the first
`VK_ERROR_DEVICE_LOST` writes the driver's fault addresses and vendor codes
to stderr.

The setting is off by default. Rebuild the renderer for Linux or Windows
before using it. Compare cold and warm launches separately and check for
`draw-dropped-still-making` and `dispatch-dropped-still-making` when a cold
compile misses its deadline.

## IOSurface snapshots

Build QEMU against the matching renderer headers and deploy the library with
the engine. Apple-PV MMIO snapshot version 2 restores the mapper registers,
cached page addresses, live surface descriptors and CPU-visible host pixels
before restarting the graphics FIFO. Version 1 lacks this state. Create a
fresh snapshot after upgrading. A protected host-only surface or mapper state
larger than 64 MiB prevents saving.

On Linux Vulkan, the mapper image also records the upper bound of GPU virtual
addresses allocated before suspend. Display buffers allocated during resume
stay above that bound so guest tasks can reclaim their original addresses
when their queues restart. The renderer reads earlier version 2 images by
reserving the first 1 TiB of the allocation region. Images with the new
`SNIVA001` header require a renderer with this change.

Run `scripts/ios-engine/tests/vresearch-snapshot.py` with `--qemu PATH` and
`--qemu-img PATH` on Linux. The default ROM checks active scanout, AP and SEP
progress and the vsock stream. Repeat with `--iosurface` to check DMA through
the first and last valid slots after save, in-process load and process restart.
