# Calibreno 书库保护、阅读与同步开发计划

适用于 0.8.2 之后的 Windows x64 桌面端。版本号是排期建议，发布状态以 [CHANGELOG](../CHANGELOG.md) 为准。保留现有 Calibre 目录布局、书目写入和插件权限体系。以 [Libzora 0db31a7](https://github.com/kingstacker/Libzora/tree/0db31a7) 为交互与故障处理参考，按本项目 Go、MyGo 与 JS 插件接口实现。

0.9.0 之后的开发顺序和验收条件见[阅读核心、AI 助手与 Lite 开发方案](reader-ai-architecture.md)。先拆分公共阅读能力，再改造问书交互。下表仅保留原始排期。

## 原始交付顺序

| 目标 | 用户可以完成的任务 | 开发边界与前置条件 |
| --- | --- | --- |
| 0.8.3 | 拼音搜书，删除 Kindle 书籍前保护阅读记录 | 复用搜索框、设备删除确认与错误提示，先完成模拟卷测试 |
| 0.8.4 | 撤销查重、恢复单格式与整书、找回设备备份 | 先实现文件及书目恢复，再开放全库查重写操作 |
| 0.8.5 | 给中文 EPUB 注音 | 独立市场插件，词典和授权随包交付 |
| 0.8.6 | 选文提问、解释段落与总结章节 | [AI 阅读助手](reading-services.md#ai-阅读助手)，与 MCP 分开授权 |
| 0.8.7 | 两台电脑同步阅读位置，备份选定的书籍 | [WebDAV](reading-services.md#webdav)，先交付进度，再交付书籍快照 |
| 0.9.0 | 连接无盘符 Kindle，定位设备和转换故障 | Windows WPD、诊断工具、实机验收 |
| 0.9.1 | 预览、关联、归档和编辑 Kindle 摘录，按书导出 | 仅在本机保存原文和编辑稿，支持恢复原文，不接入外部笔记服务 |

AI 和 WebDAV 已排入独立版本，均能在不启用另一项的情况下使用。各阶段合并前记录设计节点、修改范围、测试命令和未验收设备。新增的查重删除和云端覆盖功能在完成恢复演练前保持只读。

## 开发记录

**0.9.0 阅读助手预览。** [开发与验收](ai-reading-0.9.0.md)覆盖连续追问、对话与笔记、章节合并、提示词、快捷操作和引用定位。上表保留原始排期，设备和摘录功能已提前合入。

**2026-12-18，0.8.8 功能合并与页面修复。** 设置入口、凭据关系及页面操作范围见[功能合并与设置关系](feature-consolidation.md)。本次集中修复跨页选择、远程书目下载、搜索快捷键和设置草稿丢失，阅读提问的预览与发送使用同一份内容。

**2026-12-18，0.8.7 集成与审计。** 已将下列预览功能合入以 0.8.6 为基础的开发分支。上表是原排期，实际版本见 [变更记录](../CHANGELOG.md)。本次修复阅读同步、断开认证、弹窗快捷键和 Kindle 重连权限问题。验证结果与尚未覆盖的设备见 [审计记录](audit-0.8.7.md)。Kindle 摘录仅在本机归档、编辑和导出，未接入 Bookno。

**2026-12-17，MTP 传书与 Kindle 摘录归档预览。** 沿用现有设置、设备界面和预览弹窗。MTP 读写开关只在支持的设备上生效，限本次连接。传书只新建，文件回读一致后才算完成。移除仅限这次传送且可验证的文件，先在本地保留完整副本。摘录预览与持久化分开操作，按书库去重，支持手动关联、本地编辑、恢复原文和 TXT、Markdown 导出。见[传书操作与限制](devices.md#无盘符-kindle-传书与移除)和[本地归档](devices.md#本地归档与导出)。Windows x64 预览目录为 `build/reading-transfer-preview/windows-amd64/`，版本标识沿用 0.8.2。

**2026-12-17，0.8.5 插件预览。** [中文拼音注音 0.1.0](../marketplace/plugins/chinese-pinyin/README.md) 可从文件安装到 0.8.2 及以上桌面端，使用已有插件表单和书籍右键菜单。已登记本地市场清单，未向线上市场发布。未更改桌面端版本号。

| 检查 | 结果 |
| --- | --- |
| 注音 | [6 组测试](../marketplace/test/chinese-pinyin.test.mjs)通过。含简繁体多音字、标签拆词、竖排样式、数字实体、受保护区域、空选择、重复执行、切换范围、移除还原、501 个正文文件和 11,000 处注音的长章节。 |
| 桌面 | [安装与撤销测试](../internal/app/pinyin_plugin_test.go)在临时书库安装实际包，验证取消不改书、替换时保留 ORIGINAL_EPUB、撤销后字节一致。检查了简中浅色表单与深色 125% 的读音预览。竖排测试比对 XHTML 与 CSS，仍需在实际阅读设备上核对视觉效果。 |
| 打包 | Windows 本地包 `io.github.lyx5710317.calibreno.chinese-pinyin-0.1.0.dalibre-plugin` 为 246,600 字节，SHA-256 为 `57a6548650ad48660080a83220fe136be5facaacb709023ddd5a9123dec20c97`。脚本、说明和五份许可文本齐全。中文和日文插件通过 CLI 检查，`node index.mjs --check` 通过。此哈希仅对应本次本地包。 |

**2026-12-17，0.8.6 与 0.8.7 桌面预览。** 按本轮要求复用现有设置窗口、阅读器工具栏和侧栏。已接入 AI 选文与分段摘要、发送前确认、WebDAV 单书手动同步和冲突选择。两项服务默认关闭。使用临时数据库、本机模拟服务、MyGo 界面测试及脚本测试。使用方法、边界与验收记录见[阅读服务](reading-services.md#预览版使用方法)。

Windows x64 本地构建位置为 `build/reading-services-preview/windows-amd64/`。保留同一目录下的转换资源。已通过源码目录 Go 回归、涉及包的 go vet、6 项阅读器脚本测试与本次简中、繁中和英文文案检查。其他语言缺失的文案会使用回退语言。测试截图在 `build/reading-services-ui/`，其中阅读器测试使用模拟书页接口，正文区域为空。

**2026-12-17，0.8.7 书籍快照预览。** 已接入书库右键菜单、WebDAV 设置、备份确认和恢复预览。支持按书勾选格式、增量上传、独立密钥加密、差异比较与待整理导入。两座临时书库已通过加密回读演练，另用回环地址的 WsgiDAV 4.4.1 验证中止、重试、多版本发布和新连接恢复。开发与验收细节见[书籍快照](reading-services.md#书籍快照备份与恢复)。本次 Windows x64 预览目录为 `build/reading-backup-preview/windows-amd64/`，保留旁边的资源文件。

发布前仍需在实际 WebView、真实模型、两台电脑和目标 WebDAV 服务上验证选区、跨页定位、凭据重启恢复、大书传输和真实断网。尚未发布正式安装包。

**2026-12-17，0.9.0 与 0.9.1 只读预览。** 已接入 Windows WPD 设备发现、无盘符 Kindle 书架、刷新和复制到书库、运行诊断和本地报告。提前实现了中英文 Kindle 摘录预览、文件内去重和临时书目关联。沿用现有设备书架、设置导航和对话框组件。操作入口见[设备与诊断说明](devices.md#无盘符-kindle-只读预览)。本次 Windows x64 构建在 `build/reading-device-preview/windows-amd64/`，仍使用 0.8.2 的版本标识，未发布或安装。

**2026-12-17，0.8.3 与 0.8.4 功能预览。** 已接入书库拼音搜索、Kindle 删除保护和应用内恢复、书库回收站与全库查重按组移除。版本号尚未切换。详见[设备说明](devices.md#kindle-删书前的本地备份)和[回收站操作说明](recycle-bin.md)。

| 检查 | 结果及后续工作 |
| --- | --- |
| 搜索 | `go test ./internal/catalog -bench Pinyin -benchmem` 通过。本机万本样本热缓存未命中约 3.3 ms，每次查询均重新过滤。尚需在实际书库核对多音字与冷启动。 |
| Kindle | `go test ./internal/device/...` 通过。模拟卷覆盖嵌套文件、同名不同格式、备份不可写、读取失败、取消、清理失败、原书缺失和批量删除最后一个格式。实机恢复仍需验证。 |
| 源码与构建 | `go test ./cmd/... ./internal/... ./plugins/... ./sdk/... ./docs/plugins/...` 与 Windows `go build` 编译检查通过。当前工作区的 `go test ./...` 会额外编译未纳入版本管理的 build 目录中的旧预览脚本，缺失测试辅助函数。未生成发布安装包。 |
| 设计 | [12 个画板及节点索引](reading-services.md#设计索引)已建。已查看前七个主状态截图。其余五个补充流程通过字体和边界检查，因 Figma 调用额度限制，待补截图复核。 |
| 回收站 | 临时书库已验证整书和格式恢复、批次撤销、原 ID 冲突、数据库拒绝写入、提交前后中断恢复、文件篡改和只读保护。含自定义字段值的整书暂不移除。 |
| 桌面交互 | MyGo 测试覆盖处理本组、二次确认、撤销、单项恢复、取消清空、Kindle 预览及恢复。已查看简体中文浅色截图、回收站深色 125% 和 Kindle 恢复预览深色 150% 截图。实机恢复待验收。 |
| Windows 预览 | 使用 `go tool mygo build -skip-installer -o <独立目录> ./cmd/dalibre` 构建。保留现有 0.8.2 版本标识和正式安装，试用时保留同目录的 book-conversion 资源并使用书库副本。 |

## 0.8.3 搜索和设备保护

**拼音搜索**在 [catalog](../internal/catalog/catalog.go) 逐词判断。保留原文包含匹配、书架过滤和用户排序。未命中原文的拉丁字母词可在书名、作者或系列内匹配无声调全拼或首字母。字段之间不得拼接命中，避免单字母噪声。缓存只驻留内存，改名后立即生效，不改 metadata.db。词组覆盖常见多音字，记录罕见读音的局限。

- 用 sgyy、sanguoyanyi 查《三国演义》，lcx epub 查刘慈欣的 EPUB，混合汉字、格式与拼音，验证切换书库、作者改名、非中文书目及原有排序。基准测试覆盖万本书连续输入。
- 搜索用的无声调转换不能作为正文注音词典。

**Kindle 删除保护**由 [Kindle 驱动](../internal/device/kindle/kindle.go) 和 [USB 存储层](../internal/device/usbms/usbms.go) 负责，同一流程覆盖所有设备删除入口。每本单独处理。删除前重新枚举同目录，遇到同名其他格式保留共享关联文件。对独占 .sdr 和旧式伴随文件先做本地快照，再决定是否删除书籍。读写错误、空间不足或取消均保留原件。没有关联文件时不创建空备份。

- 在配置目录的 calibreno/kindle-backups 下生成独立快照。清单含版本、UTC 时间、稳定设备 ID、书籍相对路径和 SHA-256、每个文件相对路径、大小、SHA-256。使用临时目录，复核后发布。设备提供的路径不得逃逸本地目录。备份包含私密笔记，不随 WebDAV 上传，首版不自动淘汰。
- 原书已删除但关联清理失败时仍刷新设备列表，并逐书提示错误。模拟卷覆盖两个格式共用目录、未知文件、嵌套笔记、取消、断开与部分失败。实机测试只使用测试书和可丢弃笔记。
- 恢复时先把同一版本书传回。核对设备 ID、书文件哈希和清单路径，逐文件检查，目标已有不同内容则保留两份供选择。先在临时位置验证写入，断开后可重试。禁止用书名推断设备或覆盖新批注。

## 0.8.4 回收站与撤销

沿用[全库查重](calibreno-v1-development.md#全库查重)结果。首期只允许移除选中的重复格式，保留项必须可读且指纹一致。删除最后一个格式要明确显示影响，并另行确认整书处理。旧版系统回收站内容仍由系统管理。

1. 在书库写锁内重读 UUID、路径与哈希。每次操作记录批次 ID、书库和书目 UUID、格式、原路径、封面、OPF、标签与关系快照。复用 [calibre 写入层](../internal/calibre/write.go)。采用同卷暂存，扫描器排除回收目录。
2. 日志状态依次为已准备、已暂存、书库已提交、可恢复。SQL 失败时放回文件。启动时对照日志与实际书目处理未完成项，无法判定时保留两份，提供定位入口。不要在系统回收函数执行后才尝试找原始文件。
3. 按批次、书名、格式筛选。恢复单格式要求原书 UUID 存在，整书恢复允许重新分配数字 ID。路径冲突不覆盖，提示另存或取消。永久清理单独确认，展示数量和体积。恢复后刷新书库、计数、封面和查重结果。
4. 测试每一步中断、原 ID 被占用、同名异版、批量部分失败、跨库切换与重试。用临时书库复开校验 metadata.db、OPF、文件哈希和关系，完成往返后才启用写操作。

## 0.8.5 中文 EPUB 注音

复用[日文注音插件](../marketplace/src/japanese-furigana/annotate.js)的 XHTML 保护规则和格式替换接口。中文词典离线分词、标调，支持全文、生僻字和指定章节。先选章预览，再写工作副本。跳过已有 ruby、代码、导航、数学公式和明确非中文段落。只重算插件自己标记的节点。保留 ORIGINAL_EPUB 与撤销入口。用“银行行长”、繁体、竖排、合并文本节点、二次运行与撤销校验内容及版式。发布前核对词典许可、市场清单、版本和包哈希。

## 0.9 设备与笔记

- **MTP** 在 [device.Source 和 Storage](../internal/device/device.go) 外围增加 Windows WPD 枚举和对象 ID 映射。只读列书与复制先行，隔离 usbms.Open 的缓存写入。再支持传书、回读校验和安全删除。未验证重命名与恢复能力的设备禁用覆盖。实测无盘符、锁屏、重连、中文路径、同名书、空间不足和拔线，回归原 USB 盘符设备。
- **诊断** 在设置中分项显示书库写权限、转换运行时、OCR、阅读器、USB/WPD、凭据存储和用户主动触发的网络测试。每项提供最近一次结果和修复建议。导出前预览并删去本机路径、设备标识、账号、密钥、正文及请求内容。
- **摘录** 只读解析中英文 My Clippings.txt，保留原始时间、位置、类型及无法识别的条目。按来源、原始书名行、位置和内容指纹去重。以书库标识的 SHA-256 作为 SQLite 文件名，原文和书籍 UUID 关联在同一事务中提交。编辑稿独立存放于 `revisions`，沿用原指纹。保存时在同一事务中比较原文和上次编辑稿，拒绝过期修改。恢复原文只清除对应编辑稿。详情见[归档计划](calibreno-next-update.md#5-中文读书笔记归档)。

### 设备与笔记的实现和验收

| 模块 | 本次验证 | 仍需验收 |
| --- | --- | --- |
| [MTP 枚举与对象读取](../internal/device/mtp) | Windows 原生 COM 激活、属性读写回环和设备枚举。模拟存储覆盖锁屏解锁、中文目录、同名文件、对象 ID 变化、非法路径、拔线重连、只读限制和不创建缓存。 | 实体 Kindle 的 PnP 名称、目录可见性、驱动授予的权限、容量、传输中锁屏与真实拔线。 |
| [设备页与复制](../internal/app/devices.go) | 原生界面保留刷新和添加到书库。临时文件长度不符时中止，重复复制相同内容不新增书籍。原 USB 磁盘测试通过。 | 实机多选复制、大文件速度和本地磁盘空间不足。任何设备写入需另行验证。 |
| [传书与移除](../internal/device/mtp/transfer.go) | Windows 原生 WPD 属性和单对象集合测试。模拟传书、重连、空间不足、取消、回读损坏、同名批注目录、备份校验与删除后检查。 | 用可丢弃样书验证不同固件的写权限、提交后可见性、稳定对象标识、断线与大文件传输。检查移除备份可重新传回。 |
| [运行诊断](../internal/app/diagnostics.go) | 临时书库、测试凭据库、模拟 AI 与 WebDAV。覆盖取消、配置切换、报告字段过滤、导出与预览一致和拒绝覆盖。 | 实际系统凭据库、不同版本的 WebView、目标服务及断网情况。 |
| [摘录归档](../internal/clippings/archive.go) 与 [原生预览](../internal/app/view_clippings.go) | UTF-8、BOM、中英文标注、书签、笔记、未知记录和多版本歧义。覆盖主动保存、重导、重开、取消关联、书库隔离、回滚、本地编辑与恢复、旧稿冲突和两种导出内容。 | 仍需核对不同固件的真实导出样本和大型归档性能。 |

仓库根目录下可执行以下专项检查。原生 WPD 测试只初始化 COM、验证内存属性和枚举设备，不打开实体设备内容。其余测试使用临时书库、模拟设备和回环服务。

```powershell
go test -count=1 ./internal/device/... ./internal/clippings
go test -count=1 ./internal/app -run 'TestPortable|TestDiagnostics|TestClippings|TestReaderInSwitcher|TestAddReaderBookToLibrary'
go vet ./internal/device/... ./internal/clippings ./internal/app
go tool mygo i18n check ./cmd/dalibre
```

本次已通过源码目录 Go 回归、相关包静态检查、六项阅读器脚本测试和多语言检查。新增文案提供简中、繁中和英文，其他语言沿用回退机制。MyGo 界面测试截图位于 `build/reading-services-ui/`。传书设置见 `kindle-mtp-transfer.png` 和深色 150% 截图 `kindle-mtp-transfer-dark.png`。摘录见 `kindle-clips.png`、`kindle-archive.png`、深色 125% 截图 `kindle-archive-dark.png` 和 `kindle-clip-edit.png`。设备和诊断结果来自测试环境。

## 界面开发与发布

沿用 [Calibreno 设计文件](https://www.figma.com/design/0trjwCnFvsrLybQSvRATvd/calibreno?node-id=20-544)和[查重设计](https://www.figma.com/design/0trjwCnFvsrLybQSvRATvd/calibreno?node-id=13-553)。按本轮约定，涉及界面时先复用当前桌面 UI 和原生组件，继续开发和截图验收，后续再与设计文件复核。

- 设置沿用 [settingsDialog](../internal/app/view_settings.go) 的 920 宽窗口、168 宽导航、540 高内容区。书库沿用 240 侧栏和 64 工具栏。阅读助手在正文旁展开，窄窗口时与目录互斥，关闭后保持当前定位。
- 按 [theme](../internal/app/theme/tokens.go) 语义色与间距、[widgets](../internal/app/widgets/widgets.go) 的 Field、Button、Hairline、DialogFrame 还原。常规操作使用靛蓝，永久删除使用危险色，状态同时提供文字。复用现有字体回退与图标。新增文案进入 en、zh-Hans、zh-Hant 并重新生成目录。
- 每页设计覆盖空态、正常、进行中、失败重试以及相关的冲突或二次确认。检查浅深色、键盘焦点、Esc、长标题和路径、中文输入法、125% 与 150% 缩放。用样本库比对 Figma 和实际桌面截图。验收记录区分模拟测试与真机测试。
- 提交前在干净的源码目录运行 `go test ./...`，涉及阅读器时用 Node 24 运行 `node --test internal/readerengine/reader-wheel.test.mjs internal/readerengine/reader-passage.test.mjs internal/readerengine/reader-sync.test.mjs`。构建验收使用 `go tool mygo build ./cmd/dalibre`。同步更新 README、CHANGELOG 和对应操作说明。
