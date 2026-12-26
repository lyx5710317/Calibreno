# Calibreno

Calibreno 是面向个人书库的开源桌面应用。你可以直接打开已有的 Calibre 书库，也可以新建书库，在同一个应用里浏览、阅读、整理、转换和传送电子书。

## 下载

从 [GitHub Releases](https://github.com/lyx5710317/Calibreno/releases/latest) 下载 Windows 或 macOS 安装包。

- **Windows x64（Intel 或 AMD）**。选择文件名以 `amd64.exe` 结尾的安装包。
- **Windows ARM64**。选择文件名以 `arm64.exe` 结尾的安装包。
- **macOS**。选择 `.dmg` 通用安装包，适用于 Apple Silicon 和 Intel。

下方截图使用当前开发版和示例书库。已发布版本的变更见 [发布说明](https://github.com/lyx5710317/Calibreno/releases)。

![Calibreno 简体中文书库，使用网格模式显示封面、书名和作者](docs/images/calibreno-library.png)

## 浏览和阅读

- **三种书库视图**。网格显示书名、作者和封面，紧凑的封面模式只显示封面，列表适合按列浏览和排序。可按作者、格式或书籍类型筛选，也可以搜索书名、作者和标签。
- **内置阅读器**。直接打开 EPUB、MOBI 和 AZW3，支持目录导航、记住阅读进度和鼠标滚轮翻页。可重排书籍可通过「Aa」调整字号、单栏、双栏或滚动模式，支持时也可切换横排、竖排或原书排版。
- **书目详情**。编辑书名、作者、系列等资料并管理多个格式。已绑定豆瓣书页的书籍可以从详情跳转到对应页面。

<details>
<summary>查看只显示封面的书库</summary>

![Calibreno 封面模式，使用更小的封面在同一个窗口显示更多图书](docs/images/calibreno-cover.png)

</details>

## 导入和批量整理

- 从文件、文件夹或 [ZlibraryNo](https://github.com/lyx5710317/zlibrary-no-public) 交接导入书籍，在「待整理」查看批次进度和待复核项。关闭应用后可以继续处理已有批次。
- 将新文件与库内书目对照，可补充格式、保留为新书、替换现有格式或跳过。全库查重可按格式和内容找出同一文件的重复副本。
- 使用内置 NeoDB 查询元数据，或批量补充作者、出版社、语言等字段。应用前逐本预览，默认只补空白字段，查询失败的书可以单独重试。

![Calibreno 待整理页面，显示导入批次、待查重和待补资料的书目](docs/images/calibreno-inbox.png)

## 批次恢复

从「待整理 → 批次结果 → 恢复批次修改」预览元数据修改、封面和格式替换的快照。恢复按书籍和字段核对。若文件或字段后来被修改，预览会标为冲突。快照从启用后产生，撤销结果可在「恢复记录」中查看。

在「设置 → 书库」可为新的文件快照选择独立目录。现有快照保留原位置。需要释放空间时，在恢复预览中选择要清理的快照。

## 书库体检

在「工具 → 书库体检」开始只读检查。报告按文件问题、书目资料、内容完全相同和疑似重复分组，可定位到受影响的书。文件大小和路径等问题以报告为线索，结合书目资料和实际文件复核。

## 转换和传书

- **格式转换**。Windows x64 支持 EPUB、Kindle 格式、TXT、FB2 和 PDF 转换，以及可重排 EPUB 的横竖排转换。扫描 PDF 可离线 OCR，支持选页试转、原页与识别文字对照、重跑和续转。[转换说明](docs/conversion.md)
- **设备和微信读书**。在「设置 → 传送设置」配置 Kindle、微信读书、BOOXDrop 或 KOReader，然后从书籍菜单的「传输」发送。KOReader 直传显示进度和结果，微信读书可扫码登录并查看最近的导入结果。[传书说明](docs/devices.md)

## OPDS、插件和 MCP

- **OPDS**。在侧栏浏览已添加的书目并导入书籍，也可以在局域网共享自己的书库。[设备与 OPDS 说明](docs/devices.md)
- **插件市场**。按需安装书目校对、中文简繁转换、ISBN 提取、EPUB 处理等工具。[插件市场](marketplace/README.md)
- **MCP 和 Agent Skills**。从「设置 → MCP」复制客户端配置，让本机的 AI 助手搜索书库、复核导入或重复项。授权后也可补资料、转换格式或向已配置的目标传书。[MCP 接入](docs/mcp/README.md)

## 第一次启动

选择「打开书库」并指定含有 `metadata.db` 的 Calibre 书库文件夹，也可以选择「新建书库」，随后从「添加书籍」导入文件。

<details>
<summary>查看首次选择书库的界面</summary>

![Calibreno 首次启动页，提供打开书库和新建书库两个入口](docs/images/calibreno-welcome.png)

</details>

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
- [变更记录](CHANGELOG.md)
- [插件开发](docs/plugins/README.md)
- [MCP 接入](docs/mcp/README.md)
- [电子书转换](docs/conversion.md)
- [阅读设备](docs/devices.md)

## Agent Skills

将所需技能文件夹放入支持 Agent Skills 的客户端技能目录，并按 [MCP 接入说明](docs/mcp/README.md) 连接 Calibreno。

- [书库分类与元数据复核](skills/calibreno-metadata-review/SKILL.md)
- [导入与重复文件复核](skills/calibreno-import-review/SKILL.md)
- [格式转换与设备传书](skills/calibreno-convert-and-transfer/SKILL.md)

## 反馈

- 软件崩溃或出现错误时，请提供 Calibreno 版本、操作系统和复现步骤。 [报告问题](https://github.com/lyx5710317/Calibreno/issues/new?template=bug-report.md)
- 提议新功能时，请描述你想完成的操作和目前遇到的困难。 [建议新功能](https://github.com/lyx5710317/Calibreno/issues/new?template=feature-request.md)
- 没有 GitHub 账号或需要私下发送日志时，可以联系项目邮箱。发送前请移除附件中的 API Key、令牌和个人书库路径。 [luoyixiao13@gmail.com](mailto:luoyixiao13@gmail.com)

## 开源许可

Calibreno 是 [djyde/dalibre](https://github.com/djyde/dalibre) 的公开派生项目，沿用 [GPL-3.0-or-later](LICENSE)，保留上游历史、版权和许可证声明。修改记录见 [CHANGELOG.md](CHANGELOG.md)。

Calibre 数据库结构来自 Calibre，适用 GPL-3.0。Inter 和 Geist Mono 字体适用 SIL Open Font License，Lucide 图标适用 ISC，Radix Colors 色彩适用 MIT。

### Releases from this fork

发布安装包时，同步提供用于构建安装包的公开 Git 标签和完整对应源码，并在 GitHub Release 中提供源码下载入口与构建说明。项目源码继续以 GPL-3.0-or-later 公开。

标签发布流程将安装包上传到本仓库的 GitHub Release 草稿。Calibreno 的自动更新需要另行配置本仓库的更新源与签名密钥。

## Star History

<a href="https://www.star-history.com/?repos=lyx5710317%2FCalibreno&amp;type=date&amp;legend=top-left">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/chart?repos=lyx5710317/Calibreno&amp;type=date&amp;theme=dark&amp;legend=top-left">
    <img alt="Calibreno 的 GitHub Star 增长趋势" src="https://api.star-history.com/chart?repos=lyx5710317/Calibreno&amp;type=date&amp;legend=top-left" width="100%">
  </picture>
</a>
