# ReimV v0.1.3-preview · Windows x64 validation

The AMD compatibility change is in the separately packaged Apple-PV renderer, not the launcher. The pinned Rust toolchain passed the patched device-selection matrix (six driver classes, 816 combinations). A Windows build of the renderer loaded the DLL and verified all eight required exports. The [native engine run](https://github.com/Kuddev/reimv/actions/runs/51482511679) passed the Windows graphics and relocated `fastqvm.exe` checks with the software test driver. These checks do not exercise a physical AMD card.

The Windows launcher validation also resolved the elevated-host `0xc0000142` (`STATUS_DLL_INIT_FAILED`) failure by updating `TokenOwner` and `TokenDefaultDacl` on the restricted engine token, fixed UI task `Engine` population for `task attach-install`, aligned packaged engine naming to `fastqvm.exe`, isolated firmware helper lookup to avoid overwriting the engine `manifest.json`, and made TCG Auto-Lock Never polling/retrying non-blocking.

The [issue reporter](https://github.com/Kuddev/reimv/issues/1) verified the driver workaround on an RX 6900 XT with 26.11.2. A physical-device retest of the packaged preview, cold boot, and IPA launch are not claimed for this revision.

## Previous v0.1.2-preview observations

The launcher and the engine are separate. This test used a locally prepared iPhone 16 VM with iOS 26.6.2, 4 virtual CPUs, 4 GiB RAM and a compatible FastQVM build. It did not create or redistribute a guest system.

| Check | Observed result |
| --- | --- |
| First run, empty data directory | Welcome, environment checks, storage selection and empty library rendered. The wizard loaded the version catalog and fetched size metadata. The confirmation screen blocked creation on insufficient space. The wizard was cancelled without starting installation. |
| Existing VM | A cold boot reached the Apple boot screen and lock screen. The guest service subsequently reported ready. A swipe from the bottom edge in the independent device window reached the home screen. The overview showed the same desktop. |
| Shutdown | After a normal shutdown the engine exited, the VM reported `stopped` and its run marker was absent. |
| Failed boot | An earlier attempt could not mount the root device. A normal shutdown timed out; a separately confirmed shutdown of that instance completed. The successful retry used the legacy device layout, without introducing a new PCI audio device. This single retry does not establish the cause for every possible boot failure. |
| New installation | **Not verified.** Some engine and restore package endpoints returned HTTP 404. No full firmware download or new installation was performed. |

[Actual boot, lock screen and home screen captures](screenshots/preview/boot-to-home.jpg) · [Native installation animation with sample data](screenshots/preview/install.gif)

## Reproduce the software checks

```sh
go test -mod=vendor ./...
go vet -mod=vendor ./...
go test -mod=vendor -tags studio ./cmd/reimv-studio ./internal/app
```

The test suite uses fixtures for application states. Frame delivery is not proof of guest service readiness; reaching the home screen is not proof of IPA installation or foreground execution. See [Windows setup](windows-test.md) and [the distribution disclaimer](../DISCLAIMER.md).
