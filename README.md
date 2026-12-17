# Calibreno

Calibreno 是面向个人书库的开源电子书管理桌面应用。它基于 [Dalibre](https://github.com/djyde/dalibre)，使用 Go 和 [MyGo](https://github.com/egoist/mygo) 开发，可以直接打开已有的 Calibre 书库。首版在 Windows x64 上验收。

![Calibreno 待整理页面，显示导入批次、待查重与待补资料的书籍](docs/images/calibreno-inbox.png)

## 功能

- **拼音搜书**。书名、作者和系列可用无声调全拼或至少三个字母的首字母搜索。输入 `sgyy` 查《三国演义》，输入 `lcx epub` 筛选刘慈欣的 EPUB。部分多音字、罕见字可能无法匹配。
- **待整理**。导入文件或文件夹后按批次查看进度，复核未决项，中途退出后也能继续。
- **ZlibraryNo 交接**。在 ZlibraryNo 点「送到 CalibreNo」，首次需选择待整理文件夹，交接文件保留原名。在 CalibreNo 打开目标书库，从「待整理 → 添加文件夹」选择同一目录。单份交接由首次收取的书库负责，导入结果可在 ZlibraryNo 的「发送记录」查看。
- **导入查重**。对照新文件和库内书目，可为已有书目补充格式、保留为单独书目、替换已有格式或跳过。内容完全相同的导入副本会记录在批次结果中。
- **批量补元数据**。可使用内置 NeoDB 查询书目信息，也可统一补充作者、出版社、语言等资料。应用前逐本预览，默认只补空白字段，查询失败的书可以单独重试。
- **全库查重**。按格式和文件内容分组。选中结果后点「处理本组」，选择要保留的副本，取消勾选不想处理的文件。确认后仅将勾选的重复格式移至回收站，保留书目和其他格式。
- **书库回收站**。从侧栏「工具」或「设置 → 书库」进入。可按书名、格式或批次筛选，恢复整书或单个格式，也能撤销一批操作。[回收站与恢复](docs/recycle-bin.md)
- **格式转换**。Windows x64 支持 EPUB、Kindle 格式、TXT、FB2 和 PDF 转换。PDF 可以选页试转、对照原页、重跑识别和恢复进度。 [格式与使用说明](docs/conversion.md)
- **传书**。在「设置 → 传送设置」配置设备，从书籍菜单的「传输」发送到 Kindle、微信读书、BOOX 或 KOReader。 [阅读设备说明](docs/devices.md)
- **无盘符 Kindle 与本地摘录**。Windows 可浏览 MTP Kindle、复制书籍到本地，并在支持的设备上为本次连接开启传书。Kindle 设置可预览中英文 My Clippings.txt，按书库归档、本地编辑、恢复原文，按书导出 TXT 或 Markdown。[传书与摘录说明](docs/devices.md#无盘符-kindle-只读预览)
- **运行诊断**。从设置检查本机组件和设备连接，按需测试 AI 与 WebDAV，预览并保存不含路径和账号的文本报告。[检查范围](docs/devices.md#运行诊断)
- **OPDS 书目**。在「设置 → OPDS」添加自己的目录，在书库侧栏浏览并导入选中的书。添加可搜索的目录后，侧栏会显示「获取书籍」。
- **插件市场**。首推「在网上搜书」，从书籍菜单打开浏览器搜索。自研「中文书目校对」可离线检查所选书籍，并预览建议修改。市场还提供中文简繁转换、ISBN 提取与 EPUB 工具。 [市场说明](marketplace/README.md)
- **[中文拼音注音插件](marketplace/plugins/chinese-pinyin/README.md)**。预览版可从文件安装，支持离线为简繁体 EPUB 全书或指定章节标注拼音，可只标生僻字。写入前逐章预览，完成后可撤销。
- **AI 阅读助手（预览）**。在设置中测试并启用兼容 OpenAI 的服务。阅读时点击工具栏的星光按钮，读取选文或本章，删减内容后预览并确认发送。支持解释、提问、分段摘要、停止、复制和定位原文。
- **WebDAV 阅读位置同步与书籍备份（预览）**。阅读器按书手动同步进度。在书库右键备份选中的格式、封面和书目，在设置中选择快照恢复。加密备份需要独立保管恢复密钥。[连接与恢复说明](docs/reading-services.md#预览版使用方法)
- **简体中文**。支持简体中文桌面界面，覆盖批次整理流程和常用内置插件交互。

## 开发与运行

安装 [Go](https://go.dev/dl/) 1.27.3 或更新版本，在仓库根目录运行以下命令。

```sh
go tool mygo dev ./cmd/dalibre
```

启动后选择已有的 Calibre 书库文件夹，也可生成一份示例书库。

```powershell
go run ./cmd/seed "testdata/Sample Library"
$env:DALIBRE_LIBRARY = "testdata/Sample Library"
go tool mygo dev ./cmd/dalibre
```

运行测试和构建桌面程序。

```sh
go test ./...
go tool mygo build ./cmd/dalibre
```

`DALIBRE_REAL_LIBRARY` 可用于现有书库的只读回归检查。`DALIBRE_TEST_VOLUME` 可用于指定卷上的临时书库写入与锁测试。可设置 `DALIBRE_SHOTS` 指定界面测试截图目录。

## 书库兼容性

- 直接使用 Calibre 的 `metadata.db` 和书籍目录结构。
- 编辑书目信息时写入 `metadata.opf`，并标记供 Calibre 刷新。
- macOS 使用系统 SQLite 访问 Finder 已挂载的 SMB 或 AFP 书库。

## 文档

- [首版开发文档](docs/calibreno-v1-development.md)
- [下一阶段更新文档](docs/calibreno-next-update.md)
- [书库保护、AI 阅读助手与 WebDAV 开发计划](docs/reading-roadmap.md)
- [变更记录](CHANGELOG.md)
- [插件开发](docs/plugins/README.md)
- [MCP 接入](docs/mcp/README.md)
- [电子书转换](docs/conversion.md)
- [阅读设备](docs/devices.md)

## 开源许可

Calibreno 是 [djyde/dalibre](https://github.com/djyde/dalibre) 的公开派生项目，沿用 [GPL-3.0-or-later](LICENSE)，保留上游历史、版权和许可证声明。修改记录见 [CHANGELOG.md](CHANGELOG.md)。

Calibre 数据库结构来自 Calibre，适用 GPL-3.0。Inter 和 Geist Mono 字体适用 SIL Open Font License，Lucide 图标适用 ISC，Radix Colors 色彩适用 MIT。

### Releases from this fork

发布安装包时，同步提供用于构建安装包的公开 Git 标签和完整对应源码，并在 GitHub Release 中提供源码下载入口与构建说明。项目源码继续以 GPL-3.0-or-later 公开。

标签发布流程将安装包上传到本仓库的 GitHub Release 草稿。Calibreno 的自动更新需要另行配置本仓库的更新源与签名密钥。
