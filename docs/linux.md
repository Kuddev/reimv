# Linux x86-64 preview / Linux 预览版

**Launcher only / 仅启动器**: run the desktop, manage registered VMs, or download an IPSW. Native iOS setup also needs the matching FastQVM archive. A window opening or a successful QMP check is not evidence of an iOS boot. No guest image or Apple firmware is included.

## 安装与使用 / Install

建议 Ubuntu 24.04 x86-64 或同等环境。图形界面使用 X11 或 XWayland、Vulkan 和 Pango/Cairo。WSL2 需 WSLg；命令行不需要图形桌面。请在 Linux 本地文件系统解压，避免 `noexec` 目录。使用发行版的 GPU 驱动。Mesa 软件渲染可用于检查窗口，不代表虚拟机的图形性能。

```sh
sudo apt install libxcb1 libxcb-cursor0 libxcb-randr0 libxcb-shape0 libxcb-sync1 libpangocairo-1.0-0 libvulkan1 mesa-vulkan-drivers fonts-noto-cjk
# Verify the files you downloaded before extraction.
sha256sum --check --ignore-missing SHA256SUMS-linux-amd64.txt
mkdir -p reimv-linux
tar -xzf reimv-0.1.9-rc.5-linux-amd64.tar.gz -C reimv-linux
cd reimv-linux
./reimv doctor
./reimv ios images
./reimv
```

**Native setup / 原生安装**：配套发布版的创建向导按启动器内置 SHA-256 和大小下载 `reimv-engine-0.1.9-rc.5-linux-amd64.tar.gz`。独立构建的启动器不信任未固定摘要的下载地址。手动安装时，在启动器目录执行：

```sh
mkdir -p engine
tar -xzf ../reimv-engine-0.1.9-rc.5-linux-amd64.tar.gz -C engine
./engine/fastqvm --version
./engine/restore-tools/sinapis-restore-core --help
```

不要将旧 QEMU 重命名，也不要覆盖设备原有的引擎目录。固件助手、引导文件和所选固件仍需联网获取。仅在许可范围内使用；iOS 27 仅支持镜像下载。若已有上游 `vphone-linux` 环境，登记时请显式使用 `--engine vphone-linux`，见 README。

## 发布 / Release

1. **独立启动器**：Go 1.26+、Python 3.11+，在仓库根目录运行 `python3 scripts/build.py --target linux-amd64`。产物及校验文件在 `build/`。可从 Windows 交叉编译，不会下载虚拟机引擎。
2. **配套发布包**：将审核后的改动放到 GitHub 默认分支，打开 Actions → **Linux x64 release candidate** → Run workflow。该流程从同一版本构建渲染器、恢复工具、FastQVM 和启动器，不再依赖过去的 run ID。流程执行合成固件、QMP、vsock、组件安装、CLI、IPC 和 Xvfb 窗口检查，不会发布 Release。
3. 下载 `reimv-linux-amd64-release`，解开 Actions 外层 ZIP，执行 `sha256sum -c SHA256SUMS-linux-amd64.txt`。将其中的启动器、引擎、相应源码归档及校验文件**原名**附到 `v0.1.9-rc.5` 预发布。不要把独立构建的启动器和另一次构建的引擎混发。构建其他版本时，标签和文件名必须对应 `scripts/build.py` 的 `VERSION`。
4. 正式发布前，在干净 Linux 主机验证首次下载、恢复、开机、解锁、触摸和正常关机。预览阶段请分开报告引擎进程启动、客体就绪及前台应用状态。
