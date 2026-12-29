# Windows 原生运行与验收

Windows 启动器、后台服务、FastQVM 和渲染器均运行在本机。控制使用命名管道和
回环 QMP，画面使用共享内存，IPA 经本机转发的客体通道安装。默认流程不需要 WSL。
本次 Windows x64 测试范围与结果见[验证记录](validation.md)。

## 解压开发包

启动器 ZIP 包含 `reimv.exe`、终端入口 `reimvctl.exe`、`BUILD.json` 和许可证。
完整解压到可写目录，例如 `D:\Apps\ReimV`。将兼容的 [FastQVM](https://github.com/Kuddev/fastqvm) 构建（或 [v0.1.8 的 Windows 完整引擎包](https://github.com/Kuddev/reimv/releases/download/v0.1.8/reimv-engine-0.1.8-windows-amd64.zip)）解压到
`D:\Apps\ReimV\engine`（或 `<data_dir>\engines\sinapis-ios`），保留其 DLL、`manifest.json`、来源及许可证。
引擎目录包含 `fastqvm.exe`、`qemu-img.exe`、`reims_vgpu_c.dll` 和 Vulkan loader；
显卡的 Vulkan 驱动由宿主提供。

如需手动放置其他开源宿主组件，请保持目录隔离，避免互相覆盖 `manifest.json`：

- 恢复工具（`reimv-restore-windows-amd64.zip`）：在线新建会自动下载校验；离线自编译可解压到 `<data_dir>\engines\ios-restore\`（保留 `sinapis-restore-core.exe`、`manifest.json` 及全部 DLL）。
- 固件助手（`reimv-firmware-windows-amd64.zip`）：请解压到 `D:\Apps\ReimV\engine\firmware-tools\` 或 `<data_dir>\engines\sinapis-firmware\`，**切勿直接覆盖引擎根目录的 `manifest.json`**（否则会丢失 `graphics` 能力字段导致无法启动显示组件）。
- ReimV 仅分发上述开源宿主组件，不托管或分发含 Apple 专有文件的 SSH 恢复树、CFW payload 或预装系统镜像。

在 PowerShell 中核对 ZIP 与随包 SHA-256 清单，再运行环境检查：

```powershell
Get-FileHash .\reimv-0.1.8-windows-amd64.zip -Algorithm SHA256
Set-Location D:\Apps\ReimV
$env:REIMV_DATA_DIR = 'D:\ReimVData'
.\reimvctl.exe doctor
.\reimv.exe
```

两个入口使用同一个数据目录。关闭主窗口时可以选择如何处理仍在运行的设备。
开发包未签名，版本和源提交以各自的 `BUILD.json`、引擎清单为准。

<a id="setup-retry"></a>

## 继续旧版新建任务

先正常关闭运行中的设备，退出旧启动器及后台服务。若不确定后台是否已退出，可重启 Windows。解压新版启动器，使用原来的数据目录和下载缓存，打开「任务」。不要删除设备、任务或 `preparation` 目录。

- **第 2 步，固件分片超时**：新版只重试中断的范围，恢复后会清除原任务的失败通知。仍失败时检查「设置 → 网络」的代理配置，保留原缓存，在原任务重试。若确有另一个进程占用目录，请先正常退出该进程，不要删锁文件。
- **第 5 步，`Unsupported iPhone/cloudOS build pairing`**：iOS 27.0、27.0.1、27.2 仅供下载，不能和当前 cloudOS 自动安装。请另建 iPhone 16 / iOS 26.6.2（23G90）任务，不要改写旧任务的构建号。
- **第 7 步，只读提取报 `APFS Sealed`**：使用 v0.1.8 在原任务重试。提取原件允许只读打开密封卷，离线写入仍受限，不要移除密封或删除磁盘。
- **第 9 步，图形引擎退出**：如果 `engine.log` 出现 `Vulkan device was lost` 或 `guest_display.present.texture_refused`，保留任务和磁盘，先核对显卡驱动、完整引擎版本与渲染器。不要把已有迁移记录当成解锁成功，也无需修改 `boot.json`。再次反馈请附脱敏的错误行及显卡、驱动版本。
  - **v0.1.9-rc.4 复测方法**：正常退出旧启动器和后台服务。若此前手动设置过引擎目录或复制模式，请先清除 `REIMV_IOS_ENGINE_DIR`、`REIMV_VULKAN_COPY_GUEST_MEMORY` 和对应的 `SINAPIS_` 变量。用新启动器打开原数据目录，直接在原任务重试，不要先从设备列表手动开机。
  - RC4 在 Windows x64 上为新任务和兼容重试提供[配套完整引擎](https://github.com/Kuddev/reimv/releases/tag/v0.1.9-rc.4)。FastQVM 仍是 `fb2001c`，**渲染器来源已更新到 `17a4735`**，请勿混用 RC1–3 的 DLL。如果驱动拒绝创建共享的映射显示纹理，新渲染器会尝试独立上传可见像素。仅适用于未受保护的单平面 BGRA、RGBA 和 RGhA 画面，不改变客体可写纹理的共享语义。
  - 受管设备异常中断后，如果最后一次启动的日志尾部有上述致命错误，重试通过磁盘检查后会请求复制模式，并在本次准备期间的迁移看门狗重启后沿用该模式。已知旧引擎（`native-components`、v0.1.8 或 RC1–3）会按需下载并校验新版，独立存放在 `engines\components\ios-engine` 下。已校验的安装可离线复用。不会改写旧设备的登记或自定义引擎。
  - **如何判断生效**：在 `engine.log` 最新的 `] start ` 后查找 `with mapped display upload for this setup only`（已选择替代引擎）。`Windows Vulkan guest memory copy mode enabled` 表示强制复制已启用；`mapped display using a private upload` 表示至少有一帧使用了独立上传。迁移期间的标记计数见 `preparation\任务ID\migration-attempt-*.json` 的 `log_mentions`。以上标记均不代表解锁完成。
  - **手动复测**：若只有 `0xC0000005`、缺少 fatal 行或日志已轮转，退出虚拟机、启动器和后台服务，在同一 PowerShell 中执行 `$env:REIMV_VULKAN_COPY_GUEST_MEMORY = '1'` 再启动 RC4，重试原任务。显式 `1` 也能触发受管旧引擎的升级选择，不要求旧日志。`0` 关闭强制复制和自动选择，但不禁止渲染器在无法共享时按帧回退。手动指定 `REIMV_IOS_ENGINE_DIR` 时，始终使用指定的完整引擎。关闭服务后用 `Remove-Item Env:REIMV_VULKAN_COPY_GUEST_MEMORY -ErrorAction SilentlyContinue` 取消设置。
  - 复制模式可能增加内存占用并降低帧率，不能恢复已经丢失的 Vulkan 设备。请记录实际解锁结果、能否持续滑动和引擎退出码；不要上传磁盘、凭据或固件。
- **第 5 步，`native firmware patch: exit status 5`**：点「重试」。启动器会复核托管工具及 DLL，遇到退出码 5 或访问被拒时，会从本地原件重新合并后再试一次。退出码本身不能确定原因。若再次失败，请核对数据目录可写、固件工具及同目录 DLL 完整，并查看 Windows 安全中心的保护历史记录。反馈时请提供任务日志末尾的具体错误，不要上传凭据或固件。
- **第 7 步，等待 SSH 恢复树、CFW 文件清单和凭据**：对内置 iPhone 16（iOS 26.6.2 / 23G90）任务点「继续」，让启动器在本机准备输入。首次准备需要联网获取缺少的开源组件。已手动绑定的输入不会被替换。
- **第 7 步，`prepared CFW payload is missing /mnt1/sbin/launchd`**：点「重试」。新版可从旧版保存的代理清单继续，复核来源后生成完整清单。无需重新恢复已完成的系统。大文件校验和安装可能耗时数分钟。
- **第 7 步，非 ASCII / 中文数据目录或大文件 SFTP 中断**：v0.1.6 起 Windows 引擎与伴生盘命令自动在 `cmd.Dir` 下传递纯 ASCII 相对文件名，固件收据改用路径无关摘要；对 APFS Sealed 系统卷自动跳过离线直写并走 SSH ramdisk SFTP 流水线，支持大文件 `.partial` 断点续传与同 ramdisk 会话内断连自动重连。若使用 `sinapis-restore-core.exe` 且系统非 Unicode 代码页无法映射目录字符且卷禁用了 8.3 短路径，请改用纯 ASCII 数据目录或 NTFS junction。

<a id="storage-cleanup"></a>

## 已完成安装的磁盘回收

内置 iPhone 16（23G90 / 23E5207q）首次准备成功并写入最终任务后，后台会核验并移除任务内可重新下载的 IPSW、部分原版恢复镜像和自动安装的流式卷。只处理已知相对路径、字节数和 SHA-256 均相符的文件。保留虚拟磁盘、写层、快照、恢复凭据、日志与自备输入。此操作降低安装**完成后**的占用，不降低安装预检要求，也不清理失败、暂停或尚可重试的任务。

旧版已完成任务可以手动回收。`TASK_ID` 是 `数据目录\tasks\` 中 JSON 的文件名（不含 `.json`），不是设备 UUID。先预览，再执行：

```powershell
.\reimvctl.exe cache prune-ios --data-dir 'D:\ReimVData' TASK_ID
.\reimvctl.exe cache prune-ios --data-dir 'D:\ReimVData' --apply TASK_ID
```

`files` 是通过校验的相对路径，`kept` 是不匹配而保留的候选项。`unique_file_bytes` 对硬链接只计一次，不代表实际增加的可用空间。若中途退出或文件正在使用，退出占用程序后重跑即可。不影响已有设备启动，但重新制作安装包时可能需要再次下载。需要保留离线安装材料时，请将独立副本放在任务目录外。

<a id="renderer-update"></a>

## 更新 FastQVM 与渲染器

v0.1.8 的新任务在没有指定本地引擎时可自动获取并验证对应的完整引擎。已有设备和未完成任务可能仍固定使用旧路径。手动维护时，正常关机并退出后台服务后，把 `reimv-engine-0.1.8-windows-amd64.zip` 完整解压至独立目录，保留旧版以便回退。不要在运行中替换 DLL，也不要直接改写受托管的组件缓存。

### 已有托管设备：临时使用另一套完整引擎（v0.1.8 之后的启动器）

无需新建任务。保留原数据目录、旧引擎、写层和 `boot.json`。从可信发布页核对完整引擎 ZIP 的 SHA-256 后，解压至独立目录。先正常关闭设备、启动器和后台服务，再从同一个 PowerShell 窗口运行含此改动的启动器：

```powershell
$env:REIMV_IOS_ENGINE_DIR = 'D:\Apps\ReimV\engine-018'  # 直接包含 manifest.json 和 fastqvm.exe
.\reimv.exe
```

在原任务点「重试」。此设置仅影响该后台服务随后启动的 Windows x64 托管 iOS 设备（`engines\components\ios-engine\<64 位哈希>`），不替换自定义引擎、运行中的进程或资料库登记。启动前检查平台、设备布局、图形能力和文件清单；校验失败会阻止启动，不会悄悄改用旧引擎。清单校验不替代核对发布包。运行时用 `.\reimvctl.exe vm status 设备ID` 核对 `runtime`；关机后显示的是登记路径。要恢复，正常退出设备和后台服务，执行 `Remove-Item Env:REIMV_IOS_ENGINE_DIR -ErrorAction SilentlyContinue` 后重新启动。v0.1.8 启动器本身不识别这个变量。

启动器不内置渲染器。针对 [#1](https://github.com/Kuddev/reimv/issues/1)，请在虚拟机正常关机、引擎完全退出后核对同一版本的渲染器压缩包与 `SHA256SUMS.txt`。仅使用与现有 Apple-PV 接口兼容的 Windows x64 引擎。使用引擎清单管理的安装应更新整套配套引擎，不要单独改写已校验的文件。

对手动维护的兼容引擎，先在独立目录备份原文件及清单，解压渲染器包，将 `bin/reims_vgpu_c.dll` 放在对应的引擎可执行文件旁，并保留随附的许可和来源说明。不兼容时恢复备份。只更新启动器不会应用此修复。实际显卡和驱动的验证范围见[验证记录](validation.md)。

## 登记准备好的 VM

当前 Windows 固件助手支持内置配方的 `patch-firmware`。下文是导入已有 VM 的独立流程，并非继续第 7 步的前提。
本轮原生画面与 IPA 验收使用准备好的 iOS VM bundle。系统镜像不随启动器分发。

把 bundle 放在本机可写目录，例如 `D:\ReimVVMs\iPhone16`。从其他系统转移时，须带齐
引导固件、NVRAM、ECID、磁盘及 backing 文件，并消除 Linux 符号链接和绝对 backing 路径。
使用引擎自带的 `qemu-img.exe info --backing-chain` 检查实际磁盘链。

```powershell
.\reimvctl.exe vm create --engine reimv-ios --name 'iPhone 16' `
  --directory 'D:\ReimVVMs\iPhone16' --runtime 'D:\Apps\ReimV\engine' `
  --cpus 6 --memory-gib 4 --disk-gib 32 --cid 3
.\reimvctl.exe vm list
```

资源值须与实际 bundle 相符。把返回的设备 ID 保存为 `$vmId`，然后启动：

```powershell
$vmId = '替换为返回的设备 ID'
.\reimvctl.exe vm start $vmId
.\reimvctl.exe vm list
.\reimvctl.exe vm log $vmId
```

`starting` 表示引擎已启动，`running` 和“客体代理已确认就绪”来自实际客体响应。
`vm list` 中的 `endpoint` 是本次启动的本机地址；重启后重新读取。不要同时通过其他
脚本打开同一磁盘。桌面资料库中的设备进入运行状态后，打开设备视图检查真实画面。
重启后若显示锁屏，先从客体屏幕底部上滑解锁，确认出现主屏，再安装或启动应用。
锁屏期间的启动和前台查询可能超时；客体健康响应确认的是代理可访问。

## IPA 和调试

将 `vm list` 返回的地址赋给 `$endpoint`。以下命令使用随仓库构建的 Hello 样例，
实际应用替换 IPA 路径和 bundle ID。

```powershell
$endpoint = '替换为本次启动的 endpoint'
.\reimvctl.exe ios health --endpoint $endpoint
.\reimvctl.exe ipa inspect .\ReimVHello.ipa
.\reimvctl.exe ios install --endpoint $endpoint --launch --timeout 10m .\ReimVHello.ipa
.\reimvctl.exe ios foreground --endpoint $endpoint
.\reimvctl.exe ios apps --endpoint $endpoint --filter running
.\reimvctl.exe ios screenshot --endpoint $endpoint --output .\hello.jpg
.\reimvctl.exe ios logs --endpoint $endpoint --process ReimVHello --seconds 10
.\reimvctl.exe ios crashes --endpoint $endpoint --bundle-id dev.reimv.hello
.\reimvctl.exe ios terminate --endpoint $endpoint dev.reimv.hello
.\reimvctl.exe ios launch --endpoint $endpoint --timeout 2m dev.reimv.hello
```

截图输出需为新文件。也可把 IPA 拖到运行中的设备卡片或设备视图，安装卡分别显示上传、
安装和启动结果。安装成功、进程启动、前台确认分别核对；前台确认需要客体的实际响应。

## 实机验收记录

记录 Windows 版本、CPU/GPU、Vulkan 驱动、启动器和引擎提交、客体版本及 IPA 版本。

- 打开桌面后不移动鼠标，设备列表正常出现；打开设备视图可以看到真实 iOS。
- Hello 点击三次，计数从 0 变成 3；设置页上滑、下滑均改变实际画面。
- IPA 拖入后完成上传、安装、启动；命令行可查询前台、停止应用、重新启动及导出截图和日志。
- 关闭窗口后 VM 继续运行，重新打开能连接同一设备；正常停止后可再次启动。
- 分别记录冷启动、热启动、输入到首个可见变化的延迟，以及持续滑动的实际内容变化率。
- 分开记录启动器和 QEMU 的 CPU、内存；静止画面、最小化后的呈现和订阅行为另测。

显示器声明 120 Hz、订阅上限 120 FPS 与真实应用达到 120 FPS 是三个不同的测量项。
帧采集工具及统计口径见 [原生引擎说明](../scripts/ios-engine/README.md#capture-a-running-guest-frame)。

## 故障定位

| 现象 | 检查 |
| --- | --- |
| 原生引擎显示组件尚未就绪 | 核对是否使用同批引擎及其完整 capability 清单；若曾将固件助手解压到引擎根目录，请恢复引擎原 `manifest.json` 并将固件助手移至 `firmware-tools` 子目录 |
| 缺少 DLL 或 Vulkan 初始化失败（含旧 NVIDIA 驱动 `out of Device memory`） | 保留引擎全部文件，核对宿主显卡驱动并更新至受支持版本（例如 Pascal 架构 GTX 10 系列需升级至 582.x 安全分支驱动，勿使用不支持 Pascal 的新 Game Ready）；查看引擎日志 |
| 有画面但点击无效 | 查看客体触屏枚举与重连错误；启动器会恢复原内置 USB 端口 |
| 启动后仍为 starting | 查看串口/引擎日志和客体健康响应，确认不是磁盘写满 |
| 安装完成但启动未确认 | 单独查询前台，再使用 launch 重试，保留安装成功状态 |
| 设备被占用 | 确认旧引擎是否仍在运行，避免同一磁盘被重复打开 |

“高级 → 查看日志”读取引擎日志；日志抽屉可导出诊断包。
