# ReimV Studio：导出界面 PNG

`reimv-studio` 是独立的出片命令。它把指定场景、进度和时间交给 `app.RenderStudio`，不录制桌面，也不启动真实虚拟机。画面展示的是示例状态，不能用来证明系统已启动、应用已安装或已在前台运行。

## 显式构建

需在仓库根目录加 `studio` 构建标签。默认构建不包含此命令，不需要把它放入桌面发行包。

```powershell
$env:GOPROXY = 'off'
go build -mod=vendor -tags studio -o reimv-studio.exe ./cmd/reimv-studio
.\reimv-studio.exe -h
```

## 单帧

```powershell
.\reimv-studio.exe -scene install -progress 52 -at 3s -theme dark -out shot.png -width 1280 -height 820 -scale 2
```

这会按 1280 × 820 布局，输出一张 2560 × 1640 的 `shot.png`。切换到浅色界面、用默认尺寸导出另一张：

```powershell
.\reimv-studio.exe -scene library -theme light -at 750ms -out stills/library.png
```

## 序列帧

```powershell
.\reimv-studio.exe -scene install -progress 52 -at 3s -theme dark -out frames/install.png -frames 60 -fps 30 -end-progress 95
```

- 输出为 `frames/install-000001.png` 至 `frames/install-000060.png`，不写 `frames/install.png`。剪辑软件按 30 fps 导入图片序列，播放时长为 2 秒。
- 首帧场景时间为 3 秒，第 60 帧为 `3 + 59/30` 秒。时间从起点按帧下标计算，精度为纳秒，不按实际渲染耗时推进。`-fps` 不是导出限速。
- 进度从 52 到 95，包含首尾，线性插值后取最近整数；也可以从高到低。省略 `-end-progress` 时进度固定。静态场景的多帧画面可能相同。
- 命令只导出 PNG，不编码视频。可一次导出多个场景的单帧，例如：

```powershell
'install','deck','boot','library','scan','connect','checks','about','detail','empty' | ForEach-Object {
    .\reimv-studio.exe -scene $_ -theme light -out "gallery/$_.png"
    if ($LASTEXITCODE -ne 0) { throw "导出失败：$_" }
}
```

## 参数速查

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `-scene` | `install` | `install`、`deck`、`boot`、`library`、`scan`、`connect`、`checks`、`about`、`detail`、`empty` |
| `-theme` | `dark` | `light` 或 `dark` |
| `-out` | `shot.png` | PNG 文件路径；序列帧自动在扩展名前加六位编号，从 1 开始 |
| `-progress` | `52` | 0–100 的整数 |
| `-at` | `0s` | 非负 Go 时长，例如 `500ms`、`3s`、`1m2s` |
| `-width`、`-height` | `1280`、`820` | 逻辑尺寸，至少 580 × 680 |
| `-scale` | `1` | `1` 或 `2`；放大后的宽、高分别不超过 4096、2560 像素 |
| `-frames` | `1` | 1–999999 的整数，1 表示单帧 |
| `-fps` | `30` | 正整数，每秒最多 10⁹ 帧（纳秒精度） |
| `-end-progress` | 同 `-progress` | 仅多帧可指定，0–100 的整数 |

**保护已有文件：** 自动创建缺失的输出目录。渲染前检查所有目标文件名，只要一个已存在就拒绝整次导出。写入时也会拒绝覆盖，包括检查之后其他程序创建的文件。中途出错会停止并返回非零退出码，已成功导出的帧会保留。再次执行请改用新的目录或文件名。
