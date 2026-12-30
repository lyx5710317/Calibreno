# Calibreno 0.9.0 完整版代码审计与验证

完整版与 Lite 版拆分后的结果见[双版本合并复核](audit-0.9.0-editions.md)。下文保留拆分前的验证记录。

本次以 `c4b4498` 为基线，包含 A 至 E 阶段。覆盖当前完整桌面应用及同仓工具，未开展 F 阶段拆包。全仓检查包含 49 个 Go 包、阅读器脚本、转换运行时、插件市场及站点构建。人工复核优先检查可能覆盖文件、丢失进度、混用材料或显示错误安装入口的路径。

## 修复与回归用例

| 用户场景 | 原有问题 | 修复及验证 |
| --- | --- | --- |
| 清空回收站 | 较后条目损坏时，前面的书已被永久删除 | [清空前验证全部条目](../internal/calibre/trash.go)，拒绝重复键，并在删除前复核各项。测试故意改动第二个文件，确认两个条目均保留，第一项仍能恢复 |
| 恢复整本书和先前移出的单独格式 | 后续项目失败时，先回滚目录会把单独格式一并移走 | 按移动的逆序回滚。[测试](../internal/calibre/trash_test.go) 在第三项制造失败，然后重新恢复，核对两种格式均在 |
| USB 大容量存储模式传书 | 无 UUID 的书跳过重名处理。扫描后新增的文件也会被覆盖 | [传输逻辑](../internal/device/usbms/usbms.go) 在发布前检查当前批次、设备索引和实际文件。不同书自动编号，同一 UUID 仍能更新 |
| 传书时取消或源文件变化 | 文件复制完到替换旧书之间，取消或文件变化可能没被发现 | 核对文件标识、长度、修改时间和取消状态。[模拟卷测试](../internal/device/usbms/usbms_test.go) 验证失败保留旧文件并清理临时文件 |
| 多实例同时打开进度库 | 并发建表可能遇到 SQLite 写锁，首次保存进度失败 | [初始化](../internal/readingstate/store.go) 改为一次写事务，采用书库已有的立即写锁和 10 秒忙等待策略。[测试](../internal/readingstate/store_test.go) 覆盖双实例并发写入 12 条进度及建索引失败后的回滚重试，整个包连续运行 5 轮通过 |
| 阅读进度同步时继续翻页 | 迟到的远端位置可能把阅读器跳回去 | [阅读器](../internal/readerengine/assets/reader.js) 比对上次同步检查点，检查排队和写入中的本地位置。[测试](../internal/readerengine/reader-sync.test.mjs) 验证保留最新翻页，重新比较后仍可切换到云端 |
| 长选文提问和写笔记 | 下一段依赖实时选区，焦点移走或重选会丢失原文。原来的笔记只保留首段 | [快照](../internal/readerengine/assets/reader-passage.js) 在本机一次取全，编辑后换段再返回保留修改。[侧栏测试](../internal/app/reader_notes_test.go) 验证请求只含所选一段，本地笔记保留全部来源。上限见[阅读架构](reader-ai-architecture.md) |
| 兼容模型返回分段文本或流式结果 | 空错误字段、文本数组、带字节序标记的事件流和末尾无空行的完成标记会被拒绝 | [协议解析](../internal/readingai/client.go) 兼容这些形式。[模拟服务测试](../internal/readingai/client_test.go) 仍拒绝真实错误、混合媒体和未完成的流 |
| 切换正式版与测试版更新渠道 | 旧安装入口或迟到的查询结果可能继续有效 | [切换渠道](../internal/app/appupdate.go) 清除旧结果并标记旧请求失效。下载及等待重启期间锁定切换。[测试](../internal/app/appupdate_test.go) 覆盖来回切换及手动检查模式 |
| Kindle 邮件传书设置 | 配置中的空收件人会被直接取地址或名称 | [加载设置](../internal/settings/settings.go) 时丢弃空项。[回归测试](../internal/settings/settings_test.go) 确认有效地址保留 |
| 本地全仓检查 | 以前生成的预览程序被当作项目源码编译。拼音插件测试依赖启动目录 | [Go 模块](../go.mod) 只忽略仓库根目录的构建产物。[拼音测试](../marketplace/test/chinese-pinyin.test.mjs) 按脚本位置定位插件 |

## 验证结果

- Windows x64 使用 Go 1.27.5 和 Node 24。完整回归中 787 项 Go 测试及子测试通过，6 项跳过，0 项失败。另用一次性回环服务补测 `TestWebDAVInterop` 通过，合计 788 项通过。其余 5 项需要真实 Kindle、系统分享菜单或 POSIX Shell。
- `go vet ./...`、`go tool mygo vet ./...`、`go mod verify`、`go mod tidy -diff` 和 `go tool mygo i18n check ./cmd/dalibre` 通过。部分语种仍有缺少译文的警告，沿用回退语言。
- 阅读器 23 项、PDF 转换 2 项、市场插件 18 项脚本测试通过。校验 15 个插件及市场索引。站点构建生成 14 页。
- 用 `cmd/seed` 新建 20 本样书的临时书库，覆盖书目与详情、PDF 筛选、导入、改名和并发写锁。不使用个人书库。读写测试均在本机临时目录完成。
- Windows x64 完整版以 `go tool mygo build -skip-installer -platform windows/amd64` 生成。对新构建旁的转换组件执行 OCR 运行时检查，重新运行桌面端与 MCP 的文本转换和 PDF 预览续转共 4 项用例，均通过。
- Windows x64 以外的五个发布目标均通过 `CGO_ENABLED=0 go build ./...` 交叉编译，分别为 Windows ARM64、macOS x64 与 ARM64、Linux x64 与 ARM64。仅 Windows x64 进行了本机回归。

## 复核边界

- 首次直接运行检查时，旧的预览源文件导致构建错误。高磁盘负载下还出现进度库写锁和应用包超时。修复后使用独立的本地临时目录重跑整个测试集。未删除工作区中的旧预览文件。
- 传书使用模拟挂载卷。检查文件状态不能排除其他软件恰好在最后一次检查与重命名之间写入。批量清空预检可阻止已知的失效条目，删除开始后仍可能遇到磁盘或权限错误，无法保证已经永久删除的文件可以撤销。
- 模型测试使用本机模拟响应。没有调用付费模型、向外部 WebDAV 账号上传内容、发送邮件或执行实际更新。未对安装包、签名、跨平台实机界面和长期多设备同步作验收。
