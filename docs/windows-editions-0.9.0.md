# Calibreno 0.9.0 Windows 双版本安装与验收

本地整库备份、关书检查、更新重试和回退操作见[发布前稳定性说明](release-readiness-0.9.0.md)。

第五阶段交付 Windows x64 本地预览包。完整版和 Lite 各有安装包与便携 ZIP。安装测试用隔离目录和测试注册表完成。未替换日常使用的安装，未发布到 GitHub，默认预览包未启用在线更新，也未使用 Windows Authenticode 证书签名。第六阶段的修复、回环更新演练、内存测试和发布清单见[稳定性验收](stability-0.9.0.md)。

## 选用和切换

- 需要 AI 阅读助手、MCP、通用格式转换或 PDF 识别时选完整版。侧重本地阅读、笔记、书签、WebDAV 和直接传书时选 Lite。详见[两版功能边界](lite-edition.md)。
- 只想试用时，把 ZIP 解压到新的空目录，完全退出另一版再打开 `Calibreno.exe`。便携版也使用原有个人资料。要完全隔离资料，请使用独立的 Windows 测试账号或虚拟机。
- 两版共用一个安装位置、一个卸载入口和单实例锁。切换前先关闭程序，建议备份 `%APPDATA%\Dalibre`，特别是 `settings.json` 和 `calibreno\reading-positions.db`。书库单独备份。安装器不创建个人资料快照，不降级数据库。
- 运行目标版本的安装包即可切换。切版和降级分别需要确认，默认取消。需要回到旧版本时，重新运行保留的旧安装包。程序文件回退后仍使用当前个人资料，跨数据库版本前需先验证旧版兼容性。
- 安装位置默认是 `%LOCALAPPDATA%\Programs\Calibreno`，已有安装沿用当前用户登记的路径。卸载和切版按整目录处理随包的 `book-conversion`。请勿把个人文件放入此目录。

## 包体与书库测试

| 指标 | 完整版 | Lite |
| --- | ---: | ---: |
| 安装包 | 287.50 MiB | 19.36 MiB |
| 便携 ZIP | 284.31 MiB | 16.17 MiB |
| 展开目录，未含卸载程序 | 631.94 MiB | 39.47 MiB |
| 打开一万本书的书库至首帧 | 217.6 ms | 169.8 ms |
| 首帧后存活的 Go 堆内存 | 37.55 MiB | 37.39 MiB |

按 1 MiB = 1,048,576 字节计算。Lite 安装包缩小 **93.27%**。本轮最明显的收益是下载量和磁盘占用。两版 Go 堆内存相差仅 0.16 MiB。

[性能测试](../internal/app/edition_performance_windows_test.go)使用同样的[合成书库](../internal/app/performance_test.go)，每版预热一次，记录五次的中位数。从进程内创建应用、打开数据库到测试器绘制 1280 × 840 的第一帧，随后执行垃圾回收读取 `HeapAlloc`。测试没有实际 EPUB、封面、网络或 WebView 子进程。该组数字不涵盖系统冷启动、原生窗口显示耗时、整机内存和阅读器峰值，单次对照也无法保证每次都有同样的速度差。

## 构建与复测

在 Windows x64 仓库根目录用 PowerShell 7 执行。安装包需要 NSIS 3，脚本依次查找 PATH、MyGo 的 `%LOCALAPPDATA%\mygo\nsis-*` 缓存及 NSIS 安装目录。完整版需要按[现有构建流程](../.github/workflows/release.yml)准备 `cmd/dalibre/resources/windows-amd64/book-conversion`。只构建 Lite 可跳过转换环境。

```powershell
# 构建两套 ZIP 和安装包，保留这次的输出路径
$items = @(./scripts/build-windows.ps1 -Installer)
$items
$build = Split-Path -Parent ($items | Where-Object { $_.Path -like '*.zip' } | Select-Object -First 1).Path
./scripts/check-edition-artifacts.ps1 -Build $build
./scripts/test-windows-install.ps1 -Build $build

# 按需选用，单独构建 Lite，或从上面的 ZIP 重新生成两版安装包
./scripts/build-windows.ps1 -Edition Lite -Installer
./scripts/package-windows.ps1 -Build $build
./scripts/check-edition-artifacts.ps1 -Build $build
```

第八阶段新增[双版交付检查](../scripts/check-edition-artifacts.ps1)，需 PowerShell 7.3 或更高版本和 Go。它校验四个交付文件的 SHA-256、版本号、编译平台和版本标签，逐字节核对 NSIS 内嵌 ZIP 与便携包，再逐文件比较 ZIP 和暂存目录。脚本依赖当前 NSIS 的未压缩封装方式，不会执行安装包。单独重封装后也会[刷新校验清单](../scripts/write-edition-checksums.ps1)，隔离测试不改动交付清单。正式签名后需再生成最终清单并单独验签。

[构建](../scripts/build-windows.ps1)和[封装](../scripts/package-windows.ps1)的默认选项均为 `Both`，可指定 `-Edition Full` 或 `-Edition Lite`。交付文件位于 `build/editions/<时间戳>/` 顶层。只分发对应的 ZIP、安装包和校验值。不要分发临时入口、测试安装程序或临时密钥构建的预览包。

[隔离测试](../scripts/test-windows-install.ps1)需要同一批次的两版 ZIP。它用相同的 [NSIS 脚本](../packaging/windows/calibreno.nsi)重新编译测试安装包，将安装目录和快捷方式定向至 `_installer/test-<随机编号>`，注册表定向至 `HKCU\Software\CalibrenoSetupTests\<随机编号>`。不运行面向用户的安装包。已通过以下检查。

1. 全新安装 Lite，核对文件哈希、快捷方式、版本登记及两个协议。占用主程序时阻止覆盖，已有内容保持原样。
2. 从同一源码生成低版本号 0.0.1 的 Lite 样本，调用安装助手验证默认拒绝和明确允许降级，再用安装包升回 0.9.0。该样本用于验证版本策略，未覆盖历次发布版的数据迁移。
3. 未明确授权时拒绝切版，随后完成 Lite → 完整版 → Lite。确认转换目录按版本增删。静默卸载后保留相邻的测试电子书，移除测试程序、快捷方式和注册表项。
4. [文件替换测试](../cmd/calibreno-setup/transaction_windows_test.go)在首次安装、双向切换、重装和卸载的 40 个文件移动边界模拟中断。重复恢复两次，核对原有程序和旁边的测试文件。另测安装锁、外来文件和损坏包。
5. [跨版本测试](../internal/app/edition_roundtrip_test.go)另用临时资料验证对话、笔记、阅读位置和设置往返。两版均通过本机 WebDAV、模拟 Kindle USB 和 KOReader 传书测试。未使用个人书库、真实阅读设备或公网同步服务。

```powershell
go test -count=1 ./cmd/calibreno-setup ./cmd/dalibre ./internal/settings
foreach ($v in 'full','lite') {
    go test -tags="$v,editioncheck" -count=1 -v -run '^TestEditionLibrarySample$' ./internal/app
    go test -tags="$v,editioncheck" -count=1 -timeout 8m -run '^Test(EditionRoundTrip|EditionUpdate|UpdateChannel|AppUpdate|ReadingDavFlow|TransferMenu)' ./internal/app
    go vet -tags="$v,editioncheck" ./cmd/... ./internal/...
}
```

## 安装保护与故障恢复

[安装助手](../cmd/calibreno-setup/main_windows.go)校验嵌入 ZIP 的 SHA-256、条目路径、Go 模块和构建标签、程序清单与 Windows 文件版本。安装目录只管理 `Calibreno.exe`、`icon.png`、`.mygo-files`、`book-conversion` 和 `Uninstall.exe`。[事务日志](../cmd/calibreno-setup/transaction_windows.go)记录替换前后的条目，在目标目录下的 `.calibreno-setup` 暂存新旧文件。未提交时尝试恢复，意外中断后重新运行安装器可继续恢复。提交成功后清理旧文件。注册表和快捷方式在文件提交后写入，可重跑安装器修复。

卸载信息写入 `HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\org.randynamic.dalibre`。安装时仅为空缺或已指向自己的 `calibreno://` 和 `dalibre://` 写入处理程序，卸载时再次核对归属。Lite 便携版不主动注册协议，完整版便携版只补充缺失的协议。

静默安装使用 `/S`，切版另加 `/SWITCH`，降级另加 `/DOWNGRADE`，两个条件同时满足时需要两个参数。拒绝用 `/D` 改到无关目录。静默卸载使用安装目录下的 `Uninstall.exe /S`。

| 退出码 | 含义与处理 |
| --- | --- |
| 0 | 操作完成 |
| 2 | 需要 64 位 Windows |
| 3 | 程序或安装目录被占用。关闭程序后重试 |
| 4 | 目录、清单或程序归属不符。检查安装路径和旧安装内容 |
| 5 | 校验或文件操作失败。检查包完整性、权限及可用空间，重跑安装器 |
| 6 | 未确认切版 |
| 7 | 未确认降级 |
| 8 | 程序已写入，卸载登记或快捷方式失败。重跑安装器修复 |

## 独立更新渠道

默认预览包显示版本信息并提示手动安装新版。正式构建可显式使用 `./scripts/build-windows.ps1 -Installer -SignedUpdates`。两版在同一设置文件中分别使用 `appUpdates` 和 `liteUpdates`，隔离预发布选项、跳过的版本和检查时间。

| 项目 | 完整版 | Lite |
| --- | --- | --- |
| GitHub Release 标签示例 | `full-v0.9.0` | `lite-v0.9.0` |
| 签名产物目录 | `updates/full/` | `updates/lite/` |
| 验证公钥环境变量 | `CALIBRENO_FULL_UPDATE_PUBLIC_KEY` | `CALIBRENO_LITE_UPDATE_PUBLIC_KEY` |
| 签名私钥环境变量 | `CALIBRENO_FULL_UPDATE_PRIVATE_KEY` | `CALIBRENO_LITE_UPDATE_PRIVATE_KEY` |

使用两组独立的 Ed25519 密钥，按 Base64 编码。即使只构建一版，也要提供两个不同的公钥和所构建版本的私钥。仅在受控构建环境注入私钥，不要将密钥写入仓库、发布附件或日志。脚本在 MyGo 构建期间临时设置 `MYGO_UPDATER_PRIVATE_KEY`，结束后恢复原值。

目标仓库为 `lyx5710317/Calibreno`。两个渠道都生成 `update-windows-amd64.json` 和 `calibreno-0.9.0-windows-amd64.tar.gz`，文件同名，必须分别归入对应标签。当前禁用差分包。原有发布流程未改动，不自动发布这些渠道。

[签名测试](../cmd/calibreno-setup/updates_windows_test.go)用临时密钥构建两版真实更新包，核对目标 URL、大小和 SHA-256 摘要签名。本版公钥验证通过，对侧公钥和改动后的摘要均被拒绝。测试命令如下。

```powershell
go test -count=1 -tags=editioncheck -timeout 25m -run '^TestSignedEditionPackages$' ./cmd/calibreno-setup
```

### 在本机准备两套 GitHub Release 材料

[准备脚本](../scripts/prepare-edition-release.ps1)适用于同批构建的两套签名更新、便携 ZIP 和安装程序。它只在本地写入草稿，不创建标签，不发布附件。两版正式更新公钥应来自受控的发行环境。私钥仅用于构建，检查阶段只需要两版公钥。

```powershell
$products = @(& ./scripts/build-windows.ps1 -Edition Both -Installer -SignedUpdates)
$build = Split-Path -Parent ($products | Where-Object { $_.Path -like '*.zip' } | Select-Object -First 1).Path
& ./scripts/prepare-edition-release.ps1 -Build $build
```

- [更新包检查](../scripts/verify-edition-updates/main.go)核对目标仓库、标签、版本、字节数、签名和解压后的逐文件内容。只读流式比对，不将归档路径解压到磁盘。随后复核安装器、ZIP、程序目录和校验清单。
- 输出目录为 `release-drafts/full-v0.9.0` 和 `release-drafts/lite-v0.9.0`。每版有独立的 `NOTES.md` 和 `assets`。后者仅包含该版安装程序、便携 ZIP、签名更新清单、更新压缩包与覆盖这四个文件的 `SHA256SUMS.txt`。不覆盖已有草稿。
- 发布前复核更新公钥及发布者身份，确认目标提交、标签和对应的五个附件。不要把两个目录的同名文件混放。预览包和临时测试密钥生成的任何附件都不能用于正式发行。
- 若需完整离线演练，在安装了 NSIS 的测试环境运行以下命令。密钥由测试进程临时生成，另有回环服务器验证失败重试和应用重启。

```powershell
$env:CALIBRENO_TEST_RELEASE_PREPARE = '1'
try {
    go test -count=1 -tags=editioncheck -timeout 25m -run '^TestSignedEditionPackages$' ./cmd/calibreno-setup
} finally {
    Remove-Item Env:CALIBRENO_TEST_RELEASE_PREPARE
}
```

## 后续验收和按需组件

1. 第六阶段已用本机 HTTP 服务验证下载中断、跨版拒绝、重试和新程序启动。仍需验证正式发布源及桌面重启。Windows Authenticode 负责 EXE 发布者身份，MyGo 签名负责更新包验证，两者分别验收。正式密钥、证书和线上发布尚未启用。
2. 在实体 Kindle、KOReader 和两台 Windows 电脑上验证真实传书与同步。另测系统冷启动、进程工作集和 WebView 阅读峰值。
3. 当前完整版的 Electron、转换引擎、Kindle 运行环境和 PDF OCR 分别约为 356.94、14.71、2.84 和 214.47 MiB。建议 Lite 继续默认省去这 588.96 MiB，保留直接传书和独立 EPUB 转 AZW3。若需通用离线转换，先独立交付基础组件，再把 OCR 做成依赖基础组件的可选包。组件清单应声明架构、版本、大小、摘要、签名与依赖，支持暂存校验、失败恢复和移除。Lite 仍应禁用远程 PDF AI。此项仅完成评估，未启用组件下载。
