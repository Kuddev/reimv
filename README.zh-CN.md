<div align="center">

<img src="assets/reimv-icon.svg" width="128" height="128" alt="ReimV" />

# ReimV

**基于 Go 与 Mujica UI 的原生虚拟机启动器**

Windows x64 正式版 · [下载 ReimV v0.1.8](https://github.com/Kuddev/reimv/releases/tag/v0.1.8) · [FastQVM 引擎源码](https://github.com/Kuddev/fastqvm)

<p>
  <a href="https://reimv.ketty.ccwu.cc/?lang=zh"><img src="https://img.shields.io/badge/%E5%AE%98%E7%BD%91-reimv.ketty.ccwu.cc-0023FB?style=for-the-badge" alt="官方网站" /></a>
  <img src="https://img.shields.io/badge/QQ%E7%BE%A4-1138533006-1677FF?style=for-the-badge&logo=qq&logoColor=white" alt="QQ群 1138533006" />
  <a href="assets/wechat-group-qr.jpg"><img src="https://img.shields.io/badge/%E5%BE%AE%E4%BF%A1%E4%BA%A4%E6%B5%81%E7%BE%A4-%E6%89%AB%E7%A0%81%E5%8A%A0%E5%85%A5-07C160?style=for-the-badge&logo=wechat&logoColor=white" alt="微信交流群" /></a>
  <a href="https://linux.do"><img src="https://img.shields.io/badge/%E5%8F%8B%E9%93%BE-linux.do-FFB003?style=for-the-badge&logo=discourse&logoColor=white" alt="linux.do" /></a>
</p>

<p>
  <a href="https://github.com/Kuddev/reimv/stargazers"><img src="https://img.shields.io/github/stars/Kuddev/reimv?style=flat-square&logo=github&color=060E31" alt="GitHub Stars" /></a>
  <a href="https://github.com/Kuddev/reimv/releases"><img src="https://img.shields.io/github/v/release/Kuddev/reimv?style=flat-square&label=Release&color=0023FB" alt="最新版本" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/Kuddev/reimv?style=flat-square&color=060E31" alt="许可证" /></a>
</p>

<details>
  <summary>微信交流群二维码（点击展开扫码，12 月 27 日前有效）</summary>
  <br />
  <img src="assets/wechat-group-qr.jpg" width="220" alt="ReimV 微信交流群二维码" />
</details>

[English](README.md) · **简体中文**

</div>

---

<p align="center">
  <img src="docs/screenshots/preview/workspace.jpg" width="1040" alt="Windows 上的 ReimV 设备概览和 iPhone 16 独立竖屏窗口" />
</p>

**在独立窗口里操作已有的 iOS 设备。** 从设备页启动手机，从屏幕底部上滑解锁，在侧边工具栏截屏或管理快照。切回主窗口，设备概览会同步显示当前画面。

[**下载 Windows x64 启动器**](https://github.com/Kuddev/reimv/releases/download/v0.1.8/reimv-0.1.8-windows-amd64.zip) · [安装与验收](docs/windows-test.md) · [IPA 开发指南](docs/windows-ios-devloop.md)

**引擎更新：** [v0.1.8 的完整引擎包](https://github.com/Kuddev/reimv/releases/download/v0.1.8/reimv-engine-0.1.8-windows-amd64.zip)包含本次 FastQVM 和渲染器优化。只替换启动器不会更新旧设备已绑定的引擎。见[更新步骤](docs/windows-test.md#renderer-update)。

> **下载前请确认：** Windows x64 启动器未签名。恢复工具、固件助手等宿主组件仍由 [`native-components`](https://github.com/Kuddev/reimv/releases/tag/native-components) 提供。发布包不含 Apple 系统镜像、固件或凭据。
>
> **免责声明：** ReimV 是独立项目，与 Apple Inc. 无隶属关系。项目不托管、不镜像、不分发 Apple 专有源代码、系统镜像、固件、ROM 或预装系统。需要获取 Apple 固件时，由用户的电脑直接向 Apple 请求。请仅在适用许可允许的设备和用途范围内使用。[完整声明](DISCLAIMER.md)

## 安装过程

<p align="center">
  <img src="docs/screenshots/preview/install.gif" width="918" alt="安装进度从 0% 到 100%，手机随步骤逐层组装" />
</p>

最前面的卡片显示当前步骤、百分比和传输速度，其他设备叠放在后面。动图由 [ReimV Studio](docs/studio.md) 使用示例进度渲染，不代表实际固件安装耗时。

<details>
  <summary>查看开机、解锁桌面及深浅色界面</summary>
  <p><img src="docs/screenshots/preview/boot-to-home.jpg" width="1040" alt="iPhone 16 从白苹果、锁屏到上滑进入桌面的真实画面" /></p>
  <p>开机与桌面图来自 Windows x64 上同一台已配置的 iOS 26.6.2 虚拟机，按不同时间点的实际截图排版。下方两张界面图使用示例数据。</p>
  <p><img src="docs/screenshots/preview/device-dark.jpg" width="1040" alt="深色设备概览，关机后可调整硬件和显示设置" /></p>
  <p><img src="docs/screenshots/preview/queue.jpg" width="1040" alt="浅色安装界面，设备名右侧和叠层任务卡片同步显示进度" /></p>
</details>

## 核心能力

- **原生桌面与命令行：** 在设备页管理手机，创建前检查磁盘空间，关机后直接调整分辨率与刷新率。基于 Go 和 [Mujica UI](https://github.com/Kuddev/mujica-ui)，支持深浅色主题、中英文和减少动态效果。
- **高密度虚拟化界面：** 1000 设备资料库在预热后的原生渲染帧耗时约 0.50 ms 且零堆分配，配备有界命令搜索、日志抽屉、可取消任务与诊断包导出。
- **关机保护：** 关闭主窗口时可以选择如何处理运行中的设备。引擎退出前保留磁盘锁，只有正常关机超时且用户再次确认后，才能执行强制关机。
- **低延迟设备输入与音频：** 120 Hz 输入调度队列，保留双指末次位移并处理滚轮续接与输入目标切换；搭配签名客体 HAL 支持经 DirectSound 的 VirtIO 音频与欠载恢复。
- **IPA 开发闭环：** 支持 XML/binary plist 校验、流式上传安装、启动与崩溃日志收集，分别回报安装状态、进程 PID 与 RunningBoard 前台确认。
- **基线快照与 AI MCP 自动化：** 基于 `qcow2` 外部写层与 SHA-256 校验管理快拆快照；内置基于 `virtio-vsock` 的 stdio MCP JSON-RPC 2.0 服务（`reimv mcp`），提供 `ios_ui_snapshot`、`ios_ui_query`、`ios_ui_click`、`ios_ui_fill`、`ios_ui_wait_for`、`ios_ui_assert`、`ios_ui_diff` 等语义元素树工具。
- **可核验运行时缓存：** 固定 TOML 运行时配方、SHA-256 内容缓存、断点续传、单文件镜像源、HTTP(S)/SOCKS5 代理与缓存清理。

> **恢复 Windows 安装：** 先正常退出旧版启动器和后台服务。iPhone 16 / iOS 26.6.2（23G90）在 v0.1.8 中使用原数据目录，选择原任务的「继续」或「重试」。旧版选错配方的 iOS 27 任务不要反复重试，请另建 26.6.2 任务。见[恢复步骤](docs/windows-test.md#setup-retry)。

## FastQVM 引擎性能对照（对比 QEMU / `qemu-vphone`）

在 Windows 11 x64 同机环境（AMD Ryzen 9 8940HX，16 核 32 线程）下，通过 `scripts/ios-engine/tests/tcg-compare.py` 运行相同裸机 AArch64（`apple-gxf`）工作负载（64 MiB 翻译缓存，每项 8 对交替先后，校验操作次数与校验和一致），将当前 [FastQVM](https://github.com/Kuddev/fastqvm)（`2ee6f5a`）与 `vphone-windows v0.5.43` 内置 `qemu-vphone`（`43f3f0a`）及此前 FastQVM 基线（`12280ec`）对照如下（耗时中位数，ms，越低越好）：

| 测试项目 | `qemu-vphone` (`43f3f0a`) | FastQVM 基线 (`12280ec`) | FastQVM 当前 (`2ee6f5a`) | 较 `qemu-vphone` 耗时变化 | 胜出对数 |
| --- | ---: | ---: | ---: | ---: | ---: |
| 冷翻译 (`cold`) | 97.878 | 67.852 | **59.813** (对照旧版 58.547) | **-38.89%** | 8/8 |
| 间接分支 (`branch`) | 72.385 | 56.326 | **56.237** | **-22.31%** | 8/8 |
| 直接跳转 (`direct`，默认配置) | 2.197 | 5.932 | **2.127** | **-3.23%** | 8/8 |
| 分支切换 (`switches`) | 133.162 | 90.442 | **91.756** | **-31.09%** | 8/8 |
| 2 核直接重映射 (`direct-remap`) | 126.340 | 44.063 | **45.225** | **-64.20%** | 8/8 |
| 2 核返回重映射 (`return-remap`) | 175.966 | 133.407 | **132.642** | **-24.62%** | 8/8 |

- **iOS 26.6.2 冷启与退页实测：** 同机 iOS 26.6.2（3 GiB / 4 vCPU）冷启至 `health_ok` 三轮实测为 `151.62 s`、`144.20 s`、`134.98 s`（此前同规格记录 `185.10 s`）；启用独立 `tb_arena`（192 B 紧凑 TB，较上游 320 B 5 出口布局缩减 40%）后，`1536 MiB` 纯代码区可装入约 301–304 万个翻译块，就绪前 0 次缓存全清，flush 时自动退页归还约 551–584 MiB 宿主机内存（耗时 111–120 ms）。
- **启动器默认策略：** 启动器已默认启用 `REIMV_TCG_LONG_TB=3`、`REIMV_TCG_TB_ARENA=1`（均支持 `=0` 回退），并补齐物理核 / P-core vCPU 上限钳位与混合核少 P 核 `tiered` 线程级分层绑核。
- **实测边界：** 以上裸机微基准仅度量 CPU 翻译与分支执行，不包含 GPU 渲染、磁盘 I/O 与客体后台服务负载。

## 快速开始

### Windows 原生启动

将 Windows 启动器解压到可写目录，将原生引擎 FastQVM（`fastqvm.exe`、配套 DLL 与清单）解压到其中的 `engine` 子目录。原生 iOS 设备需要 FastQVM，旧版 QEMU 包需更新引擎后才能启动。在启动器目录打开 PowerShell，按实际路径与容量登记设备，并将 `VM_ID` 替换为返回标识（已登记设备跳过 `vm create`）：

```powershell
.\reimvctl.exe doctor
.\reimvctl.exe vm create --engine reimv-ios --name iPhone16 --directory 'D:\ReimVVMs\iPhone16' --runtime "$PWD\engine" --cpus 4 --memory-gib 4 --disk-gib 32 --cid 3
.\reimvctl.exe vm list
.\reimvctl.exe vm start VM_ID
.\reimvctl.exe vm status VM_ID
.\reimv.exe
```

在设备视图中解锁客体，待代理就绪后即可安装 IPA；使用 `.\reimvctl.exe vm stop VM_ID` 正常关机。关闭主窗口时，可选择关闭设备或让它继续在后台运行。详见 [Windows 安装与验收](docs/windows-test.md) 与 [Windows iOS 开发循环](docs/windows-ios-devloop.md)。

### Linux x64 预览版

[安装、验证和发布步骤](docs/linux.md) · 将 `reimv-*-linux-amd64.tar.gz` 解压到可执行的目录，运行 `./reimv` 打开图形界面，或用 `./reimv doctor` 检查环境。启动器不含引擎和系统镜像；原生恢复需要配套的 Linux FastQVM 完整引擎。尚未完成本版本 Linux iOS 开机验收。

### Linux / WSL CLI

登记并操作已置备的 `vphone-linux` bundle：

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

标志参数写在位置参数之前。结构化结果输出到 stdout，阶段与错误输出到 stderr，取消或失败返回非零退出码；若安装完成而启动失败，结果仍保留 `installed: true`。

macOS 使用 [vphone-cli](https://github.com/Lakr233/vphone-cli) 准备研究模式和 bundle，登记时指定 `--engine vphone-cli --runtime /absolute/path/to/vphone-cli`，客体 HTTP 通道需按上游方式显式转发到回环端口。

### 下载与缓存

在「新建设备 → 配置 → 系统版本」选择「仅下载镜像」，可直接从 Apple 下载 iPhone 16 的 iOS 26.x 和 27.0、27.0.1、27.2 正式版 IPSW。可更改保存位置，默认在数据目录的 `IPSW` 子目录。暂停后选择同一版本与目录即可续传。网络代理在「设置 → 网络」中配置。**下载镜像不会创建设备，也不代表 Apple 仍在签名或该版本可以启动。** Windows 原生自动安装仍限 iOS 26.6.2（23G90）。

```powershell
.\reimvctl.exe ios images
.\reimvctl.exe ios download --version 27.2 --directory D:\IPSW
```

每个新版本的更新日志在引导完成后显示一次，可在「设置 → 关于 → 更新日志」重新打开。请同时更新后台服务，避免旧版服务不识别新操作。

```sh
reimv recipe list
reimv runtime fetch --proxy http://127.0.0.1:7890 ios-vphone-macos
reimv cache list
reimv cache remove SHA256
reimv cache prune-ios --data-dir DIR TASK_ID
```

内置 iPhone 16（23G90）任务成功完成后，后台会核验并回收可重建的安装镜像。旧版已完成任务可用 `prune-ios` 预览，确认后在任务 ID 前加 `--apply`。不会清理未完成任务、虚拟磁盘或快照。详见[安装缓存回收](docs/windows-test.md#storage-cleanup)。

下载中断后重跑相同命令即可自动续传。`--cache DIR` 指定缓存目录；`--mirror URL` 为单文件配方添加镜像地址，同时仍严格校验原配方的 SHA-256 摘要；省略 `--proxy` 时自动读取标准代理环境变量。

## 从源码构建

需要 Go 1.26+，打包另需 Python 3。Linux 默认启动器可用纯 Go 交叉编译，图形界面运行时需要 X11/XCB、Vulkan、Pango/Cairo；macOS GUI 需在 Mac 上使用 Apple SDK 与 CGO 构建。

```sh
go test -mod=vendor ./...
go vet -mod=vendor ./...
go run -mod=vendor ./cmd/reimv
python3 scripts/build.py
```

- 构建产物附带 `BUILD.json` 和 SHA-256 清单，便携包超过 40 MB 时打包脚本会主动报错拦截。
- 当前开发预览包未配置代码签名，macOS `.app` 未公证；实际下载地址、目标架构与校验值以 GitHub Release 附件为准。
- Mujica 固定在 `reimv-polish` 提交 `a9b3347` 并已 vendor 源码，构建不需要任何私有访问令牌。

## 文档与许可

- [系统架构](docs/architecture.md) · [UI 标准实施表](docs/ui-spec.md) · [Mujica 集成](docs/mujica-ui.md)
- [AI 接口契约草案](docs/ai-api.md) · [验证记录](docs/validation.md) · [上游版本记录](docs/upstream.md) · [第三方声明](THIRD_PARTY_NOTICES.md)

ReimV 源码采用 [Apache-2.0](LICENSE) 许可。运行时组件与 [FastQVM](https://github.com/Kuddev/fastqvm) 按各自上游许可执行；ReimV 安装包不包含任何 guest 系统镜像。
