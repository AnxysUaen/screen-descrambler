# 屏幕解混淆（screen-descrambler）

Windows 托盘小程序。它周期截取屏幕，识别屏幕上以「小番茄图片混淆」方式处理的图片，并在原位置叠加显示解混淆后的原图。叠加层只负责显示：不抢焦点、不接收鼠标事件（点击穿透），并且自身不会出现在屏幕截图里。

- 无主窗口，启动后只显示右下角托盘图标
- 右键托盘图标：**启动监测 / 停止监测 / 退出**
- 配置文件在 `%USERPROFILE%\.config\screen-descrambler\config.json`，不存在时自动创建
- 解混淆轮次可配置，对应页面里多次点击「混淆」后的逆向次数
- 能近似处理被缩小展示的缩略图（约一半大小等），自动尝试若干缩放倍率并选最优结果
- 背景分割除主背景色外，还会尝试白底、黑底、常见深色背景（例如 Chrome 直接打开 blob 图片时的深色查看器背景）以及屏幕中出现频率较高的其它纯色
- 纯色背景无法得到高置信结果时，会启用不依赖背景色的矩形边缘回退，处理渐变、杂色和网格/图案背景
- 结果按指纹置信度优先排序，避免把包裹真实图片的更大色块误认为目标
- 支持多显示器（整个虚拟桌面）与 Per-Monitor DPI v2

## 构建

要求：Windows、Go 1.22 或更高版本。只用 Go 标准库，不需要 CGO，也没有第三方依赖。

```powershell
# 在项目根目录执行
.\build.ps1
# 或手动：
go build -trimpath -ldflags "-H=windowsgui -s -w" -o dist\screen-descrambler.exe .
```

`build.ps1` 支持 `-GoExe` 指定 Go 可执行文件、`-OutFile` 指定输出路径：

```powershell
.\build.ps1 -GoExe "C:\Program Files\Go\bin\go.exe" -OutFile "dist\screen-descrambler.exe"
```

已发布的预编译程序见 GitHub Releases：
<https://github.com/AnxysUaen/screen-descrambler/releases>

`dist/` 只是本地构建输出，已被 `.gitignore` 忽略，不包含在源码仓库中。

## 运行

从 GitHub Releases 下载 `screen-descrambler.exe`，或本地构建后双击 `dist\screen-descrambler.exe`。

> Windows 11 默认可能把新安装程序的托盘图标收在「^」溢出区域里。若没看到图标，右键任务栏 → 任务栏设置 → 其他系统托盘图标，把「屏幕解混淆」打开即可。也可以点击托盘区域的「显示隐藏的图标」找到它。

右键托盘图标弹出菜单：

| 菜单项 | 行为 |
| --- | --- |
| 启动监测 | 开始周期截屏和识别；监测中时此项为灰 |
| 停止监测 | 停止监测并隐藏叠加层；未监测时此项为灰 |
| 退出 | 停止监测、移除托盘图标并退出程序 |

第一次启动会自动创建配置目录和 `config.json`，并立即开始监测（`auto_start` 默认 `true`）。运行日志在：

```
%USERPROFILE%\.config\screen-descrambler\screen-descrambler.log
```

## 配置

路径：`%USERPROFILE%\.config\screen-descrambler\config.json`

首次运行生成的默认值：

```json
{
  "monitor_interval_ms": 1000,
  "decrypt_rounds": 1,
  "auto_start": true,
  "detect_threshold": 1.7,
  "seam_rank_gap": 16,
  "min_image_width": 64,
  "min_image_height": 64,
  "background_tolerance": 24,
  "min_background_coverage": 0,
  "scale_candidates": [1, 1.5, 2, 2.5, 3]
}
```

| 字段 | 默认 | 说明 |
| --- | --- | --- |
| `monitor_interval_ms` | `1000` | 两次屏幕扫描之间的间隔（毫秒），最小 50 |
| `decrypt_rounds` | `1` | 解混淆次数。页面里点了几次「混淆」，这里就填几；内部会把多次旋转合并为 `rounds * offset mod N` |
| `auto_start` | `true` | 启动后是否自动开始监测 |
| `detect_threshold` | `1.7` | 接缝边（Hilbert 秩差 ≥ `seam_rank_gap`）平均色差与曲线邻边平均色差之比的最低阈值；小于等于 1 或大于 50 会被重置 |
| `seam_rank_gap` | `16` | 秩差达到多少才算接缝边；调大有助抗 JPEG 振铃 |
| `min_image_width` / `min_image_height` | `64` | 小于该尺寸的区域不当作候选图片 |
| `background_tolerance` | `24` | 判定页面背景色时允许的 RGB 三通道绝对差之和上限（0–765） |
| `min_background_coverage` | `0` | 若 >0，则主背景色（截图中最常见的颜色）在全屏采样中的占比低于此值时，不使用该背景色做候选搜索；白底回退不受此限制；0 为不限制 |
| `scale_candidates` | `[1, 1.5, 2, 2.5, 3]` | 候选的「原始尺寸 / 屏幕显示尺寸」线性倍率。`2` 表示图片按一半大小展示。程序会对每个倍率解密并选出二维持度（TV）最小的结果；`1` 始终会被包含。有效范围 1.0–4.0（不含 1.0 的额外值），最多 8 个额外值。空数组表示只做原生尺寸解密。缺省或非法值会被剔除 |

修改配置后需要右键退出并重新启动程序才会生效（当前版本不会热重载）。配置缺字段时用默认值补齐，未知字段会被忽略。若旧版本配置文件里没有 `scale_candidates`，会使用默认候选列表；若显式写成空数组，则只做原生尺寸解密。文件不是合法 JSON 时，程序会弹窗报错并退出，不会覆盖原文件。

## 工作原理

1. **截屏**：用 GDI 把整个虚拟桌面按物理像素拷进一个可复用的 32 位自顶向下 DIB 区域（`BitBlt(..., SRCCOPY)`）。DIB 内存直接被 Go 当作 BGRA 像素缓冲区使用，不需要每次截屏再 `GetDIBits` 拷贝或重新分配。
2. **找候选矩形**：纯色背景时，把图片周围的一块纯色当作背景，提取与背景不同的连通域，取包围盒较大的矩形。候选背景色包括：截图中出现最多的颜色、纯白、纯黑、截图中最常见的深色中性色（例如 Chrome 图片查看器的背景约为 RGB 14,14,14，浏览器深色主题页面也类似），以及出现频率较高的其它纯色。常见背景没有高置信结果时，再尝试额外纯色；多路搜索并行执行，背景色按容差去重。若纯色背景仍无高置信结果，则启用不依赖背景色的边缘回退：寻找长水平边缘，配对上下边，检查两侧竖边，并过滤与背景网格线相连的候选矩形，最后把候选交给指纹识别。
3. **识别**：这类混淆是沿着广义 Hilbert 曲线顺序的循环位移。它保留曲线相邻像素的空间相关性，但会把曲线上相距很远的二维邻边拼到一起。因此对候选矩形：
   - 用 `gilbert2d` 生成该尺寸的曲线，得到每个像素的曲线序号（rank）；
   - 把水平、垂直二维邻边分成「曲线邻边」（秩差 1）和「接缝边」（秩差 ≥ `seam_rank_gap`）；
   - 混淆图中接缝边的平均色差远大于曲线邻边的平均色差，正常图片则两者接近。比值超过 `detect_threshold` 且接缝对比度足够高时判定为混淆图；高置信结果优先于其它候选。
4. **解混淆与缩放补偿**：对识别到的矩形取 BGRA 像素：
   - 先在屏幕尺寸网格上按 `round((sqrt(5)-1)/2 * W * H)` 偏移做逆向循环位移（执行 `decrypt_rounds` 次）。这一步自身就能让 1:1 显示的图完全还原；对于缩小展示的缩略图，由于 Hilbert 曲线的自相似性，也能得到一个大致可辨的近似结果。
   - 如果这一步的二维总变差（TV）没有明显下降，再按 `scale_candidates` 中的每个倍率 `k`：把矩形重采样到 `Wc=round(w*k)`、`Hc=round(h*k)`，用该网格的曲线和偏移解密，再缩放回屏幕上的 `w×h`。取 TV 最小的候选作为叠加内容。对于恰好缩小一半的图，`k=2` 会命中原始网格，恢复质量最好（测试样例中 PSNR 从 17.3 dB 提升到 23.7 dB）。
   - 如果某个倍率比真实原始尺寸的近似程度不够，退化结果仍是可用的近似，不会比原生网格差太多；具体效果取决于原图内容和显示倍率。
5. **叠加显示**：创建一个 `WS_EX_LAYERED | WS_EX_TRANSPARENT | WS_EX_NOACTIVATE | WS_EX_TOOLWINDOW | WS_EX_TOPMOST` 的顶层窗口，用 `UpdateLayeredWindow` 把解混淆图贴在与原图完全相同的位置。窗口会返回 `HTTRANSPARENT`，因此鼠标点击会穿透到下面的窗口；它也不会激活或出现在任务栏。
6. **持续监测**：为了让检测能一直看到原图，叠加窗口通过 `SetWindowDisplayAffinity(WDA_EXCLUDEFROMCAPTURE)` 从截屏中排除（需要 Windows 10 2004 及以上版本；在旧系统上会退化为可见，并可能出现反复显示/隐藏）。若整帧像素与上一帧完全相同，会跳过昂贵的识别；只有画面变化时才重新分析。若只有图片之外的区域发生变化，而检测到的图片矩形与像素都没变，也不会重复做解混淆。

叠加层只负责显示，不包含任何交互控件；停止监测、隐藏叠加层由托盘菜单控制。原图在桌面上消失（被关闭、被遮挡、移走）后，下一帧识别不到，叠加层会自动隐藏。

## 已知限制

- **缩小展示的图是近似恢复，不是无损逆运算。** 屏幕上的缩略图已经丢掉了原始像素细节，而且显示网格与原始网格不同。程序先按屏幕网格解密，再尝试 `scale_candidates` 中的倍率；只有倍率正好对应原始尺寸（例如原图 240×160、显示 120×80 时 `k=2`）才能恢复得较好。其它倍率下会退化为近似结果，可能出现网格状或噪点状伪影。默认候选集中在 1.5–3 倍；如果实际缩略图倍率不同（比如 1.2 或 4 倍），可把对应倍率加入 `scale_candidates`，或依赖原生网格的近似。
- 程序仍然要求在屏幕上的显示尺寸不小于 `min_image_width` / `min_image_height`（默认 64×64）；半尺寸缩略图如果小于这个尺寸就不会被当作候选。
- **图片必须完整显示且边界可分辨。** 纯色背景依赖图片与背景的色差；渐变/图案背景依赖边缘回退找到矩形轮廓。如果原图四周存在与页面背景完全相同的留白，纯色背景下包围盒可能偏小；在网格/图案背景下，如果图片边界恰好与背景网格线完全重合，边缘回退也可能过滤掉正确矩形。图片被窗口边缘裁掉一部分时同样无法定位。
- 纯色背景分割覆盖主背景、纯白、纯黑、常见深色背景以及出现频率较高的其它纯色；对渐变、杂色和网格/图案背景已提供边缘回退。但高频随机噪点背景、图片边界被遮挡或边界对比度极低的场景仍可能漏检。
- 广义 Hilbert 曲线（`gilbert2d`）的构造方法来自 Jakub Červený 的 [gilbert](https://github.com/jakubcerveny/gilbert) 项目（MIT 许可）；本项目按原 HTML 中的 JavaScript 逻辑移植。
- 页面本身先经 JPEG 压缩，通过屏幕识别只能恢复有损后的近似原图；叠加的质量上限就是屏幕上那张 JPEG 的质量。反复「混淆/解混淆」会继续累积 JPEG 损失。
- 只适用于这份实现使用的固定曲线和固定偏移（`round(0.618... * N)`）。若混淆工具改变算法、偏移或排列方式，无法识别。
- 视觉上，混淆图是由若干连通小块组成的马赛克。检测依赖这个统计特征；对于某些极度单调、接缝对比很低的图片（或缩得很小、细节被严重抹平的缩略图），可能达不到默认阈值。可以适当降低 `detect_threshold`（例如 1.5）再试，但会提高误检风险；接缝绝对对比度极低时仍可能被内部下限拒绝。
- 缩略图的检测使用的是显示尺寸下的接缝/曲线邻边统计；如果浏览器/页面缩放比例不是配置里的候选倍率，仍能被检测到，但解混淆只能得到近似结果。
- 叠加层要显示在屏幕最上层，如果图片被其他窗口遮挡，同样无法看到，也就不会识别。多显示器情况下会扫描整个虚拟桌面。
- 若程序运行在低完整性（Low integrity）位置，Windows 会拒绝 `Shell_NotifyIcon`（表现为 `ERROR_ACCESS_DENIED`）以及向用户主目录写入，托盘图标无法创建，程序会弹出启动失败提示。常见于被沙箱/受限工作区标记的构建目录。解决方法：把 exe 复制到普通目录运行，或清除目录/文件上的 Low 完整性标签，例如：

  ```powershell
  icacls "C:\path\to\screen-descrambler" /setintegritylevel "(OI)(CI)M"
  icacls "C:\path\to\screen-descrambler\*" /setintegritylevel M /T /C
  ```

  如果构建后生成的 exe 带有 Low 完整性标签，请按上面的命令处理；在受限/沙箱环境中构建时尤其可能遇到。

## 性能

在这台开发机（虚拟桌面 3520×1372）上测得：

- 常见背景（主色/白底）直接命中时约 **70–90 ms/次**（冷启动首轮约 140 ms；主要优化前约 190 ms/次）
- 需要尝试额外纯色背景时约 **130 ms/次**，启用边缘回退时约 **100 ms/次**（3520×1372，本机实测；具体取决于屏幕内容）
- 一次截屏约 **40 ms**（复用 DIB 内存、GDI 对象与像素缓冲区；优化前每帧要分配并转换约 19 MB）
- 半尺寸缩略图的缩放候选解密（5 个倍率）约 **8 ms**
- 识别只在整帧像素发生变化时进行；图片未变化而屏幕其他区域变化时，解混淆结果会被复用

主要优化点：

- 截屏直接 `BitBlt` 到 DIB section 内存，不再创建临时兼容位图并 `GetDIBits`，也不再每帧分配 19 MB 像素缓冲区
- 去掉不需要的 `CAPTUREBLT`（目标图片来自普通窗口；叠加层本身已被 `WDA_EXCLUDEFROMCAPTURE` 排除），降低截屏开销
- 连通域标记时复用 mask/栈缓冲区，BFS 携带坐标，避免每个像素做除法和取模
- 多路候选背景（主背景色、白底、深色/黑底回退、额外纯色）并行搜索；额外纯色和边缘回退只在常见背景没有高置信结果时运行
- 边缘回退复用水平/垂直边缘统计，并用上下边跨度、侧边连续性和指纹校验压缩候选数量
- 整帧哈希跳过未变化画面；图片区域哈希跳过重复解混淆
- 原生网格解密已经明显变平滑时，跳过缩放候选搜索；缩放候选限制最大像素数，避免对超大图做无谓的高倍率重采样

## 开发与测试

```powershell
go test ./...
go vet ./...
```

- `internal/hilbert`：广义 Hilbert 曲线，检查覆盖性和相邻性
- `internal/decrypt`：用 `testdata/original.png` 和 `testdata/encrypted.png` 校验与页面算法逐像素一致；用 `testdata/encrypted_half.png` 验证半尺寸缩略图的候选倍率选择和恢复质量
- `internal/detect`：用 `testdata/screenshot.png`（1:1 白底）、`testdata/screenshot_half.png`（半尺寸缩略图）、`testdata/screenshot_dark.png`（Chrome 深色查看器背景 RGB 14,14,14）和 `testdata/screenshot_black.png`（纯黑底 + 半尺寸）做识别测试，并验证从截图恢复的图与原图的 PSNR；另外用测试中生成的多种纯色色块、紧贴图片的色块、渐变和网格/图案背景验证新的回退路径，并检查无图片时不会误报
- `internal/config`、`internal/winapi`：默认配置写入、缩放候选规范化、窗口结构体布局尺寸

手工验证检测/叠加层：在程序运行时执行

```powershell
powershell.exe -NoProfile -STA -ExecutionPolicy Bypass -File tools\testcard.ps1
```

它会临时在屏幕上显示一张白底、1:1 的 `testdata/encrypted.png`（15 秒后自动关闭），程序应在其位置显示解混淆后的图，随后关闭时隐藏叠加层。加 `-Half` 参数可以改为显示 120×80 的半尺寸缩略图：

```powershell
powershell.exe -NoProfile -STA -ExecutionPolicy Bypass -File tools\testcard.ps1 -Half
```

此时日志里应出现类似 `detected ... scale=2.00` 的记录，叠加层显示的是按 2 倍原始网格近似恢复的结果。也可以直接打开原始 HTML，用被浏览器缩放过的图片手动测试。

`tools/make_icon.py` 用于重新生成 `assets/icon.ico`（需要 Python + Pillow；不参与构建）。

## 目录结构

```
screen-descrambler/
├─ main.go                  程序入口、托盘消息循环、监测循环
├─ tray.go                  托盘图标、右键菜单、图标加载
├─ build.ps1                构建脚本
├─ assets/icon.ico          内嵌托盘图标
├─ internal/
│  ├─ capture/              GDI 截屏（复用 DIB section）
│  ├─ config/               JSON 配置的加载与自动创建
│  ├─ decrypt/              逆向循环位移、缩放候选与近似恢复
│  ├─ detect/               候选矩形、背景回退与混淆图识别
│  ├─ hilbert/              广义 Hilbert 曲线
│  ├─ overlay/              鼠标穿透的叠层窗口
│  └─ winapi/               Win32 声明（仅标准库）
├─ testdata/                测试用图片
└─ tools/                   testcard.ps1、make_icon.py
```
