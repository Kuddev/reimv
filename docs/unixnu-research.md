# UniXNU 架构对照与 ReimV 可借鉴点记录

本文基于对 [UniXNU](https://github.com/UniXNU/UniXNU) 组织下 10 个核心仓库（`UniXNU`、`UniXNU-marble` `os27` 分支、`ArmVirtPlatform`、`AdrenoMetal`、`GopFramebuffer`、`VerifiedRoot`、`XnuPrelink`、`AppleKeyStoreState`、`DarwinBoot`、`SoftwareAES`）的源码级分析，整理与 ReimV 迭代（Issue #11 图形兼容、iOS 27 适配、Linux/QEMU 虚拟化演进）直接相关的工程实践。

## 1. 针对 Issue #11（Intel Vulkan `device lost` 与 Copy Mode 花屏/灰图标）

虽然 UniXNU 真机主线已演进到 `NativeMetal`（AIR→NIR→IR3→PM4），但其 `AdrenoMetal` 仓库完整保留了 `metal2vulkan` 渲染桥及其 15 项生产级运行时补丁（`AdrenoMetal/bridge/patches/`）与 Turnip/Mesa 补丁（`UniXNU/patches/mesa/`），对 `reims-vgpu` 具有直接参考价值：

1. **Copy Mode 脏检测必须双因子校验（直指 Settings 灰图标与 Calendar 花屏）**
   - 参考：`AdrenoMetal/bridge/patches/0010-runtime-m4-8-impw-seed-skip-and-over-gpu-gen.patch`、`0013-runtime-m49-over-seed-audit-fixes.patch`、`UniXNU/patches/mesa/turnip-m48-impw-seed-skip-and-surface-gen.patch`
   - 根因：在 copy mode（独立 shadow `VkImage` + 使用前上传）下，跨进程 GPU 写入共享 `IOSurface` **不会递增 `IOSurfaceGetSeed()`**；仅靠 seed 判断跳过上传会导致只读采样纹理停留在旧帧或空帧。
   - 实践：同时校验 `IOSurfaceGetSeed()` 与跨进程 `gpu_write_gen`；将状态收敛到单个 `Mutex` 防 ABA；仅在 `vkQueueSubmit2` 成功返回后、仍在提交锁内标记已上传，失败立即 `invalidate()`；进程内 `replaceRegion` 后显式 `IOSurfaceLock`/`Unlock` 推进全局 seed。
2. **显式关闭 Apple 私有 IOSurface / Framebuffer 压缩**
   - 参考：`AdrenoMetal/NativeAdrenoMetalPlugin.mm`、`UniXNU-marble/package/MarbleSystemOS.c`
   - 在客体注入 `CAEnableIOSurfaceCompression=false`、`CA_DISABLE_FRAMEBUFFER_COMPRESSION=1`、`CA_FORCE_FP16_FRAMEBUFFER=0`，避免 copy mode 读到非线性私有压缩块。
3. **Intel 集显友好的紧凑描述符池与 4 MiB Slab**
   - 参考：`AdrenoMetal/bridge/patches/0014-runtime-m65-compact-descriptor-pool-and-slabs.patch`、`0012-runtime-m6-wired-memory-reclaim.patch`
   - 将 bindless 描述符数组从 65536 压缩到 16384、Sampler 上限压至 2000、内存池/staging slab 从 16 MiB 压至 4 MiB 并按低水位异步回收，可显著降低 Intel Vulkan 驱动因资源/碎片触发 `VK_ERROR_DEVICE_LOST` 的概率。
4. **生命周期强租约与错误码语义**
   - 参考：`AdrenoMetal/bridge/NativeMetalOwnership.rs`、`NativeBridgeMetalFrontend.mm`、`UniXNU/patches/mesa/turnip-darwin-bo-finish-clears-under-lock.patch`
   - `IOSurfaceIncrementUseCount` / `DecrementUseCount` 必须绑定到在途 CommandBuffer 而非 Texture 对象（防止 `CAImageQueue` 死锁）；释放槽位须在锁内清零防 GPU 0 地址 fault；不可恢复的 `DeviceLost` 映射到 iOS `MTLCommandBufferErrorAccessRevoked (4)` 且仍严格按 `scheduled` → `completed` 顺序回调。

## 2. 针对 iOS 27（24A446 / 24B119 / 24C101）的系统级差异

对比 `UniXNU/profiles/os/ipados-27.0.1-24A446` 与 `UniXNU-marble` (`os27` 分支)：

- **Shared Region 扩容与 ASLR 钳位**：iOS 27 `dyld_shared_cache_arm64e` 超过旧 6 GiB 上限，需要 8 GiB 区域（`0x200000000`）与 `maxSlide` 钳位（ReimV 侧对应 `sinapis-firmware patch-dyld --target-os 27.0.1` 的 `maxslide` 等 5 项补丁）。
- **Display / Liquid Glass / 2× 分辨率**：iOS 27 最低 2× 分辨率；render server 在接入 Metal 后可能默认输出 `RGBA16F` 且 Liquid Glass 区域 alpha 非 0xFF（需扫描输出转码或强制不透明 alpha）；需警惕 `IOMFBDisplay` `free_pages == 1` 的 2-frame latch-up。
- **DeviceTree & 安全契约**：`/chosen/random-seed` 需 256 字节；补齐 `board-id` 与 `security-domain = 1`；若涉及 Launch Constraints 或守护进程兼容注入，注意 `no-lc` 与 `AMFI` syscall 90 策略位；`24B119` 的 `locationd` 存在 `CoreLocation/CLAutoCohort` 活锁风险。
- **内核 ABI 演进（面向未来自编译/混合内核路线）**：Darwin 26 引入 8 个新 syscall（`pipe2`/`dup3`/`fchflagsat`/`getumask`/`aio_readv`/`aio_writev`/`fsctlat`/`guarded_ftruncate_np`）、AMFI TrustCache v5 偏移漂移、64 字节变长 CDHash KPI、Image4 v2、`EVFILT_WORKLOOP` `NOTE_WL_DISCOVER_ONLY (0x200)`（防 `locationd` 死锁）、`IOCryptoAccelerator::getAlgorithmName()` PAC 槽位提升、以及 AKS selector `105 (0x69)`。

## 3. 工程化与虚拟化基础设施借鉴

- **配置与补丁管理**（`UniXNU/scripts/unixnu/{profiles,patches}.py`）：四层可合并配置模型（`arch` → `soc` → `os` → `device` + `os_overrides`）和基于输入哈希的增量工作树复用（未变更文件保留 `mtime` 避免全量重编）。
- **QEMU 轻量平台与可信根卷**（`ArmVirtPlatform`、`VerifiedRoot`、`XnuPrelink`）：`ArmVirtPlatform` 通过 `/defaults/vmm-present = 1` 跳过 PMGR 等待；`VerifiedRoot` 以 ~110 行零依赖 C 代码实现 RSA-3072 + 4 KiB 逐块校验与防回滚；`XnuPrelink` 提供了无符号 `MH_FILESET` 归一化匹配与符号回归门禁范式。
