# Calibreno 完整版与 Lite 构建和验收

0.9.0 已在 Windows x64 生成完整版和 Lite 的安装包及便携 ZIP。第五阶段的最新包体、切换方式、更新签名和测试范围见[双版本安装与验收](windows-editions-0.9.0.md)。当前为本地预览，未启用线上更新，未替换现有安装。

## 第四阶段便携包实测

| Windows x64 | 完整版 | Lite |
| --- | ---: | ---: |
| EXE | 42.95 MiB | 39.31 MiB |
| 展开目录 | 631.94 MiB | 39.34 MiB |
| ZIP | 284.31 MiB | 16.11 MiB |
| ZIP 条目 | 713 | 3 |
| 桌面入口 Go 依赖包 | 490 | 452 |

Lite 的 ZIP 比同次完整版小 **94.33%**。两者均为本地 MyGo 构建，按 1 MiB = 1,048,576 字节计算。主要差异来自转换环境。数字不含书库、缓存、系统 WebView、后续按需下载的工具，也不代表内存或启动速度。

| 功能 | 完整版 | Lite |
| --- | --- | --- |
| 书库、内置阅读器、笔记、划线、书签、WebDAV、直接传 EPUB | 保留 | 保留 |
| 阅读侧栏 | 首次打开 AI 助手，支持笔记和书签 | 首次打开笔记，在笔记和书签之间切换。选中文字可高亮、添加下划线或笔记，也能按章节查看和导出笔记 |
| 已存 AI 笔记 | 原文、引用、编辑、重新生成适用的摘要 | 可离线查看、编辑、定位，有已存回答时才显示相应筛选 |
| 对话、提示词、AI 记忆、PDF AI、MCP | 按设置启用 | 不注册服务和设置入口，不解析 AI 密钥。原有数据留给完整版 |
| EPUB 转 AZW3 | 独立工具 | 保留同一路径，首次使用可能下载工具 |
| Electron 转换、MOBI/AZW3 转 EPUB、PDF 识别和 OCR | 随包提供并按文件状态开放 | 不打包，旁边残留完整版目录也不会启用 |
| 更新和链接 | 正式构建可启用完整版更新源，便携版仅补充缺失的链接协议 | 正式构建可启用独立 Lite 更新源，便携版不接管链接。第三方插件和同步仍可联网 |

### 本地构建

在仓库根目录使用 PowerShell。直接编译桌面入口默认为完整版，以下脚本不传参数时构建两版。仅构建 Lite 无需准备转换资源。构建完整版前按[发布流程](../.github/workflows/release.yml)准备 `cmd/dalibre/resources/windows-amd64/book-conversion`。

```powershell
./scripts/build-windows.ps1 -Edition Lite
./scripts/build-windows.ps1 -Edition Full
./scripts/build-windows.ps1 -Edition Both
```

[打包脚本](../scripts/build-windows.ps1)每次新建 `build/editions/<时间戳>/`。目录包含各版本依赖清单、展开目录和独立 ZIP。Lite 在临时入口目录只复制程序入口、语言资源和图标，不修改原始 MyGo 配置。脚本检查禁用依赖、必要依赖、实际 EXE 的构建标签和资源清单，完整版还运行 PDF 工具自检。仅设置 Go 标签无法阻止 MyGo 复制已有的资源目录，交付 Lite 时请使用脚本。

解压到各自的空目录，先完全退出另一版，再运行其中的 `Calibreno.exe`。两个版本保留相同的 MyGo 名称与标识，以复用单实例锁、设置路径和阅读数据库。Lite 在窗口标题和「设置 → 常规」标识版本。请勿将两份程序覆盖解压到同一个目录。切回原版只需退出 Lite，再启动原程序。首次用个人资料试用前，建议在程序退出后备份设置目录及其 `calibreno/reading-positions.db`。

### 代码边界

- [构建定义](../internal/edition)使用 `lite` 与 `!lite`。阅读助手、AI 记忆、模型服务和 MCP 实现仅进入完整版。Lite 的 [MCP 命令](../cmd/dalibre/mcp_lite.go)直接返回失败，不启动 GUI 或连接现有服务。独立的插件开发工具不属于桌面 ZIP。
- [阅读记录类型](../internal/readingrecord/types.go)、[旧笔记解码](../internal/app/reader_note_record.go)及 [Markdown 与本地引用](../internal/app/view_reader_markdown.go)独立于模型客户端。未改动数据库格式。已有 AI 内容作为用户资料保留。WebDAV 仍同步阅读位置，未新增对话或笔记上传。
- [连接管理](../internal/app/reading_services.go)在设置、探测、持久化、断开和凭据读取处检查可用性。Lite 只开放 WebDAV，保留完整版旧设置。诊断页和诊断报告不再列出缺省的 AI、通用转换和 OCR。
- [转换能力](../internal/bookconvert/capabilities.go)统一控制桌面及命令行的实际路线。[Lite 校验](../internal/bookconvert/pdf_lite.go)拒绝 PDF AI 配置和密钥。既有 PDF、MOBI、AZW3 仍可加入书库，内置阅读支持与转换环境分别判断。

### 回归检查

```powershell
go test -timeout 40m ./internal/app ./internal/bookconvert
go test -tags=lite -timeout 40m ./internal/app ./internal/bookconvert
go test -tags=editioncheck -count=1 -run '^TestEditionRoundTrip$' ./internal/app
go vet ./internal/... ./cmd/dalibre
go vet -tags=lite ./internal/... ./cmd/dalibre
$cases = Get-ChildItem internal/readerengine/*.test.mjs
node --experimental-default-type=module --test $cases.FullName
```

- [跨版本测试](../internal/app/edition_roundtrip_test.go)使用临时设置、临时书库和合成 EPUB。完整版写入对话、回答笔记、划线、位置和书签，关闭数据库。独立的 [Lite 测试进程](../internal/app/edition_edit_lite_test.go)打开同一份资料，编辑笔记、添加书签、更新位置和阅读设置。完整版重开后对话内容逐字节一致，历史仍可打开，原回答、引用和修改均可读。启用状态、PDF 连接、MCP 设置与记忆授权保留。
- [Lite 专项检查](../internal/app/edition_lite_test.go)用拒绝任何读取的凭据存储验证入口。使用原生浅色和深色界面检查侧栏、选文笔记和书签。真实 WebView2 样书验证跨章定位、返回、字号变化后书签跳转与失效位置保护。WebDAV 使用本机回环服务器验证同步及冲突，直接传书使用模拟目标。
- [转换测试](../internal/bookconvert/capabilities_test.go)覆盖缺包、空文件、完整文件和残留组件。完整版用打包后的实际环境运行桌面与 MCP 转换、PDF 识别续做和传书重启流程。Lite 成品实测拒绝 `mcp`、`convert -runtime` 和 TXT 转 EPUB，未生成目标文件。
- 两份 ZIP 中的 EXE 已与各自构建目录进行 SHA-256 比对。Lite 只含 `Calibreno.exe`、`icon.png`、`.mygo-files`。

### 第五、六阶段与后续开发

1. 已完成[隔离安装、占用拦截、切版、降级和卸载测试](windows-editions-0.9.0.md)。安装器恢复程序文件，个人资料仍需单独备份。
2. 已验证更新配置、临时密钥签名和[本机更新失败重试](stability-0.9.0.md)。正式签名和线上发布源仍待验收。
3. 已测一万本书的进程内首帧、独立进程工作集及真实 WebView2 子进程内存。后续在实体设备和两台电脑间验证传书、同步与日常启动性能。按需转换组件仍在评估阶段。

---

## 前期方案与对照实验

以下为开发前的基线与建议，实际交付以上文为准。

### 前期结论

建议维护一套源码、两种构建配置。完整版保留阅读助手、PDF AI、AI 记忆、MCP 和现有转换工具。Lite 保留书库、内置阅读、普通笔记能力、进度、传书和同步，构建时剔除内置 AI 和智能体入口，默认不捆绑通用转换环境。

这两项可以独立决策。去掉 AI 解决功能边界和使用体验问题。把格式转换环境移出安装包，才会显著降低 Windows x64 的下载量和占用。若希望保留全部离线转换又取消 AI，预期体积仍接近当前完整版。

### 原预览目录体积

对 0.9.0 Windows x64 预览目录的 713 个文件按实际文件长度求和。压缩列使用 ZIP Deflate 级别 6 逐组压缩，非正式安装器体积。1 MiB 为 1,048,576 字节。

| 目录或文件 | 展开后 MiB | ZIP 参考 MiB | 作用 |
| --- | ---: | ---: | --- |
| Calibreno.exe、图标及清单 | 42.49 | 16.86 | 书库、内置阅读器及应用功能，已含当前 AI 实现 |
| book-conversion/electron | 356.94 | 150.97 | 启动通用转换，以及 EPUB 输出 PDF 时的渲染 |
| book-conversion/engine | 14.71 | 13.32 | 转换脚本、资源及依赖 |
| book-conversion/kindle-runtime | 2.84 | 2.64 | MOBI、AZW3 转 EPUB 所用工具 |
| book-conversion/pdf-ocr | 214.47 | 94.04 | PDF 输入处理、文本抽取和离线 OCR |
| 合计 | **631.46** | **277.83** | 其中转换目录占展开后体积的 **93.27%** |

仅去掉 PDF 处理目录，剩余约 416.98 MiB，且会影响普通文本 PDF 的输入转换。移出整个转换目录，现有程序主体约 42.49 MiB，仍需解决未安装时的功能判断。系统 WebView、书库、封面缓存、运行时下载和用户数据均未计入。包体缩减不能直接换算成启动时间或内存降幅。

### 临时编译对照

采用 Go 的 `-overlay` 在系统临时目录替换部分入口和实现，统一使用 `go build -mod=readonly -buildvcs=false -ldflags="-s -w -H=windowsgui"` 编译 `./cmd/dalibre`，未改变仓库源码。各组只比较主程序，不含外置资源。原始 Go 构建与上表 MyGo 预览版的构建参数及资源处理不同，不跨表计算代码差值。

| 对照组 | EXE 字节 | EXE MiB | 压缩 EXE MiB | Go 依赖包数 |
| --- | ---: | ---: | ---: | ---: |
| 当前源码基线 | 45,061,120 | 42.97 | 16.99 | 487 |
| 移除阅读助手界面、会话和模型调用依赖 | 44,916,224 | 42.84 | 16.94 | 486 |
| 再移除 PDF AI、AI 记忆、MCP 服务及相关设置入口 | 41,588,736 | 39.66 | 15.88 | 449 |
| 再禁用通用转换并替换命令行入口 | 41,503,232 | 39.58 | 15.84 | 447 |

阅读助手单项差值为 141.5 KiB。四类 AI 相关功能一起移除，差值约 3.31 MiB。用 `go list -deps` 检查了最后一组，未包含 `internal/readingai`、`internal/pdfai`、`internal/aimemory`、`internal/mcp` 和 MCP SDK 的 mcp 包，仍包含 WebDAV 和共享 Markdown 渲染器。

最后一组通过 9 项定向测试，覆盖书库显示、详情、搜索筛选、列表视图、元数据编辑、阅读器工具栏及 MCP 启动检查、转换可用性、模拟旧设置回存、WebDAV 进度同步与冲突处理。测试使用临时书库、模拟阅读器桥接和回环服务。实验保留了部分类型、禁用占位实现、翻译及共享数据结构。没有构建正式 Lite 安装器，没有验证真实 WebView、硬件、跨版本更新、完整测试套件或第三方插件行为。

**建议初步目标**　Windows x64 的 Lite 应用目录控制在 45 MiB 以内，便携 ZIP 控制在 20 MiB 以内。正式数字以独立签名构建及安装后实测为准。其他架构需另测，当前发布流程仅在 Windows x64 预置这套转换资源。

### 原始功能边界

| 功能 | Lite 建议 | 技术理由 |
| --- | --- | --- |
| 导入、搜索、编辑、查重、书库保护 | 保留 | 复用 Calibre 书库和现有恢复机制 |
| EPUB、MOBI、AZW3 内置阅读 | 保留 | [阅读引擎](../internal/readerengine/engine.go) 嵌入离线资源，使用系统 WebView，可独立于 Electron 转换目录运行 |
| 阅读位置和本地摘录 | 保留已有能力 | 通用数据归阅读器持有。后续增加的普通笔记和书签应同时服务两个版本 |
| WebDAV、OPDS、设备传书、Kindle 摘录 | 保留 | 明确区分直接传送与先转换再传送。未安装转换组件时只提供支持的路线 |
| EPUB 转 AZW3 | 可独立保留 | [Kindle 转换器](../internal/kindleconvert/azw3.go) 使用单独的按需下载工具。与 MOBI 或 AZW3 转 EPUB 属于不同路径，首次下载前建议明确提示 |
| 普通格式转换、PDF 输入和离线 OCR | 默认不预装 | 全量移出安装包。先关闭不可用的路线，后续按需安装转换组件。可继续管理 PDF 和调用系统外部应用打开 |
| 阅读助手、PDF AI、AI 记忆、MCP | 首版不提供 | MCP 是本地智能体接入协议，可独立拆分。首版建议一并去除，避免残留监听器、命令行桥和授权入口 |
| 已保存 AI 内容 | 优先保留用户已保存的笔记 | AI 生成的笔记应能作为普通资料离线查看。对话、模板、记忆原样保留给完整版，Lite 不主动调用或清除 |
| 第三方插件及网络 | 单独控制 | 无内置 AI 不等于完全离线。WebDAV、更新、书源及用户授权的插件仍可能联网 |
