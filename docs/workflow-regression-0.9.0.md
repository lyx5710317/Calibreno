# Calibreno 0.9.0 第 05 阶段回归记录

## 验证方法

[应用工作流测试](../internal/app/workflow_regression_test.go) 使用独立的配置文件、临时书库和磁盘上的 SQLite 数据库。重启场景会关闭书库和各项存储，再从同一配置创建应用实例。阅读器通过实际书库文件计算指纹，选区、翻页和跳转使用模拟的 WebView 返回值。AI 接口和 WebDAV 服务只监听本机，USB 使用临时目录模拟 Kindle 存储。测试不需要个人书库、API 密钥或云端账号。

| 场景 | 检查路径 | 通过条件 |
| --- | --- | --- |
| 书籍生命周期 | 首次导入 EPUB，重复导入，修改书名、标签和简介，移入回收站，重启恢复，再重启 | 只添加一本书。书目编号和 UUID 保持一致，修改后的元数据及阅读字号保留，源文件和恢复文件的 SHA-256 相同 |
| 书目冲突 | 保持编辑器或插件预览打开，使用另一个连接更新出版社，再保存、应用或撤销 | 保留外部修改，编辑器显示错误并保留草稿，插件可继续处理未冲突书目 |
| 切换书库 | 延迟插件任务的完成回调，切换到空书库后再交付结果 | 新库不出现旧库的预览，任务忙碌状态解除 |
| 阅读与追问 | 保存一轮回答和带个人想法的笔记，中断下一轮流式回答，重启并重新确认追问 | 保留进度、完整问答和笔记。浏览历史不发请求。临时连接不持久化，重新连接后仍沿用原会话，下一轮不携带中断片段 |
| 书库隔离 | 让两个书库中的同一份 EPUB 具有相同书目编号及内容指纹 | 本地进度、对话和笔记按书库分开 |
| WebDAV 迁移 | 第一个配置上传进度及加密书籍备份，第二个配置恢复书籍，比较并确认云端进度，重启 | UUID 及文件指纹一致。确认前不将云端进度写入本地，确认后再次打开仍可读取。此场景只迁移书籍和明确同步的阅读位置 |
| 转换和传书 | 预览版转换组件将中文 TXT 转为 EPUB，将 TXT 移入回收站，重复选择同一书目传至模拟 Kindle，重启后恢复 TXT | 仅写入一份 EPUB，传输文件与书库 EPUB 校验值相同，原始 TXT 未改动，两个格式及两条任务记录都存在 |

## 已复现并修复的问题

### 编辑、插件确认及撤销覆盖后来保存的元数据

旧流程会根据编号重新查询当前书目，再写入较早生成的整份元数据。另一个连接在此期间修改的出版社等字段会丢失。[书目编辑器](../internal/app/view_dialogs.go)、[插件操作](../internal/app/actions.go)和导入后插件都改为校验书目的 UUID、路径和修改时间。撤销依据在提交插件修改的事务内取得，撤销时再次检查版本。冲突后应核对最新书目再编辑，系统不会自动合并两份草稿。

### 插件撤销覆盖后续文件编辑或删除更新过的备份

在运行插件后直接编辑 EPUB 或 `ORIGINAL_EPUB`，数据库修改时间不会随之变化。此前撤销会写回旧副本或删除备份。[格式文件写入](../internal/calibre/plugin_format.go)现在会保存内容指纹，核对目标文件、原始备份和待恢复的临时副本。两份格式记录在同一个数据库事务中更新，文件替换失败时尝试回滚。用户原先就有的 `ORIGINAL_` 文件不会作为这次操作的产物移除。

[存储层测试](../internal/calibre/plugin_format_test.go) 通过临时 SQLite 触发器使第二条格式写入失败，检查第一条记录和文件仍然保持原样。另测新格式的新增与撤销、已有备份的保留以及过期书目被拒绝。文件系统与 SQLite 无法一起提交，突然断电、回滚时磁盘故障或其他程序在最后一次检查后写文件仍有风险。

## 复测方式

Windows 的插件执行、输出路径和工具安装授权测试会用本机 Go 编译器构建[临时测试工具](../internal/plugin/testdata/tooltest/fake/main.go)，在临时目录中运行。测试覆盖参数、标准输入和输出、错误码、超时、工作目录、安装授权、更新后再次授权和卸载清理。其他平台继续使用原有脚本。

在 Windows x64 的仓库根目录使用 PowerShell。若已有预览包，可直接指定该包旁的 `book-conversion` 目录。缺少此目录时，依赖真实转换组件的测试会跳过。

```powershell
$dest = Join-Path $PWD 'build/qa-stage05/preview'
go tool mygo build -skip-installer -platform windows/amd64 -o $dest ./cmd/dalibre
$env:CALIBRENO_TEST_CONVERSION_RUNTIME = Join-Path $dest 'windows-amd64/book-conversion'
go test -count=1 -timeout 4m ./internal/app ./internal/calibre -run '^Test(LibraryWorkflow|StaleMetadata|ReadingWorkflow|ConversionWorkflow|Workflow|PluginFormatTransactions)'
go test -count=1 -timeout 4m ./internal/app ./internal/plugin -run '^Test(Exec|ResolvePath|PluginTools|PluginToolBadDownload)$'
go test -count=1 -timeout 12m ./...
go vet ./...
go tool mygo vet ./...
go tool mygo i18n check ./cmd/dalibre
```

## Windows x64 验证结果

- Go 1.27.5 全量运行使用预览包运行时、测试卷、临时书库、拼音插件包和 Kindle 转换组件，835 项测试及子测试通过。另用[本机 WsgiDAV 测试服务](../internal/bookbackup/testdata/local_dav.py)单独运行 `TestWebDAVInterop` 通过，合计 836 项。其余两项为 `TestRealKindle` 和 `TestShareMenu`，分别需要已连接的 Kindle 测试设备和支持分享菜单的平台。
- Node 24 通过 43 项脚本测试，其中阅读器 23 项、PDF 2 项、插件市场 18 项。Go vet、MyGo vet 和多语言检查通过，部分语言仍有缺译警告。桌面程序依赖列表中没有测试工具。
- 使用第 05 阶段 Windows x64 预览程序的 `convert` 命令验证中文路径下的 TXT → EPUB → TXT。解包检查 EPUB 容器、格式标识和正文，再比对还原文本中的中文段落。向已存在的 EPUB 输出时程序拒绝覆盖，源文件及 EPUB 校验值保持一致。
- 本轮未使用个人 AI 密钥、远程 WebDAV 账号或真实传书设备。自动化结果覆盖应用逻辑、测试界面和磁盘数据，尚未验收正式安装器、其他系统的原生窗口或跨设备长时间同步。

## 第 06 阶段

核对版本和待发布内容，构建完整安装包与便携包，检查安装、升级和回退路径。验证通过后上传代码，再更新本机安装，复核原有设置、书库路径及阅读记录。Lite 拆分仍按[独立方案](lite-edition.md)推进。
