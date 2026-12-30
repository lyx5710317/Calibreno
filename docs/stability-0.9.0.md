# Calibreno 0.9.0 第六阶段稳定性验收

第六阶段在 Windows x64 工作区执行，覆盖完整版、Lite、安装助手、更新器、阅读器和本地数据。两个版本均为本地预览。未使用正式签名、线上发布源或个人书库，未替换日常安装。

后续的分块读取、开书性能对照及本地安装验证见[第七阶段记录](reader-performance-0.9.0.md)。

## 修复记录

| 触发条件 | 修复与验证 |
| --- | --- |
| 两个 AI 记忆存储实例首次打开同一份数据库，出现 SQLite 写锁冲突 | [初始化](../internal/aimemory/store.go)在读表结构前开启立即写事务，等待上限与阅读数据库一致。16 个重复建议和 4 个实例同时提交与确认的两组用例各通过 6 轮。重开后检查只有一条记录且确认状态正确 |
| WebView2 首次打开样书时，15 秒无响应判断提前截断原有的 60 秒启动等待 | [阅读器](../internal/app/reader.go)在书籍可读前使用启动时限，正文就绪后才执行 15 秒无响应检查。新增[临界值测试](../internal/app/reader_test.go)，并在两版新建 WebView2 配置复测 |
| 后台检查重复弹窗、抹去上次错误、关闭自动检查后迟到的结果仍然生效 | [更新状态](../internal/app/appupdate.go)在本次运行中对同一版本只自动提示一次，更新失败后保留重试入口，关闭自动检查后忽略迟到结果。系统时间回拨后仍可重新检查 |
| 下载无进度时持续等待 | 两分钟没有下载进度后取消请求并提示超时。手动取消回到可安装状态，重试成功才触发重启。已通过[状态测试](../internal/app/appupdate_test.go) |
| 安装恢复目录为空或恢复日志不完整 | [安装助手](../cmd/calibreno-setup/transaction_windows.go)可清理初始化、结束时遗留的空目录。日志损坏或无有效提交标记而旧文件仍在时，保留备份并阻止覆盖。遇到退出码 4 请先保留现场，避免手动删除 `.calibreno-setup` |
| 微信读书模拟页面在高负载下未及时返回失败回执 | [测试](../internal/weread/client_test.go)只对无回执场景缩短等待，明确回执使用产品原有超时，并模拟延迟失败。连续复测 3 次通过。没有修改正式传书超时或重发策略 |

## 验收结果

统计来自两次带版本标签的全仓库 Go 测试。按顶层测试计数，不重复统计子用例。两个版本共享大量测试。

| 范围 | 通过 | 跳过 | 失败 |
| --- | ---: | ---: | ---: |
| 完整版 Go | 694 | 13 | 0 |
| Lite Go | 620 | 11 | 0 |
| 阅读引擎 JavaScript | 29 | 0 | 0 |

每版遍历 52 个包，41 个有测试，11 个没有测试文件。两版 Go vet 与 MyGo vet 通过。自动化回归和代码复查重点覆盖这次修改的路径，尚未逐行复核全部历史源码。

- **独立补测**　用临时 WsgiDAV 服务验证上传中断不发布半份备份、保留多个快照、预览和恢复。用完整版真实转换环境通过桌面格式转换、PDF 识别续做、MCP 格式保护、MCP PDF 续做及传书重启 5 项测试。上述专项未计入表中。
- **资料保护**　临时书库完成完整版 → Lite → 完整版往返。安装器隔离测试覆盖占用拦截、低版本样本降级及升级、双向切版、卸载和相邻电子书保留。安装故障测试覆盖 40 个移动边界及损坏日志。详见[安装与验收方法](windows-editions-0.9.0.md)。
- **更新演练**　[临时签名构建](../cmd/calibreno-setup/updates_windows_test.go)连接[本机 HTTP 服务](../cmd/calibreno-setup/loopback_windows_test.go)，在临时目录内使用 MyGo 更新客户端。截断下载、错版包分别被拒绝，原 EXE 哈希不变。正常重试后，替换的 EXE 与构建结果一致，卸载程序和旁边的电子书保留。新 EXE 通过 `convert -h` 启动检查。正式 GitHub 源、真实旧版桌面自动重启仍需单独演练。
- **未覆盖环境**　实体 Kindle、挂载卷、个人书库、固定版本的外部转换工具及指定拼音插件需要单独环境。Windows 不提供测试要求的系统分享菜单。Lite 按设计跳过完整版转换。USB、KOReader 传书使用模拟设备，微信读书使用本机页面，未向外部平台发送书籍。

## 性能与内存

[独立进程测试](../internal/app/edition_process_windows_test.go)每版启动 3 个新进程，使用一万条合成书目、独立 WebView2 资料目录和同一份单章 EPUB。下表取最后一组各项中位数。启动以进程创建到测试器画出第一帧为准，开书从请求打开 EPUB 到收到阅读就绪状态，内存取就绪约 2 秒时的读数。

| 指标 | 完整版 | Lite |
| --- | ---: | ---: |
| 新进程启动至书库测试首帧 | 547 ms | 306 ms |
| 打开 EPUB 至就绪 | 1,494 ms | 1,127 ms |
| 书库主进程工作集 | 90.6 MiB | 89.7 MiB |
| 阅读主进程工作集 | 126.1 MiB | 125.4 MiB |
| 阅读主进程专用提交内存 | 143.7 MiB | 145.9 MiB |
| 6 个 WebView2 子进程专用提交内存之和 | 148.3 MiB | 148.2 MiB |

这是带真实 WebView2 的测试进程。未执行日常桌面程序的插件加载、设备发现、网络检查，也没有清空系统缓存。结果不代表系统重启后首次启动或长时间阅读峰值。工作集和专用提交内存口径不同，不能直接相加。两个版本在阅读时的内存接近，Lite 的显著收益仍然是安装包和磁盘空间。

[进程内书库测试](../internal/app/edition_performance_windows_test.go)每版预热一次，随后 5 次首帧中位数分别为 145 和 121 ms，存活 Go 堆为 37.56 和 37.39 MiB。[操作基准](../internal/app/performance_test.go)每项执行 30 次。下表为单次平均耗时，短时负载会影响结果。

| 一万条书目 | 完整版 | Lite |
| --- | ---: | ---: |
| 搜索 | 0.63 ms | 0.83 ms |
| 筛选 | 0.48 ms | 0.43 ms |
| 滚动 | 11.12 ms | 9.58 ms |
| 选中一千本书后的绘制 | 1.17 ms | 1.01 ms |

## 复测命令

在 Windows x64 仓库根目录用 PowerShell 7 执行。正式运行前确认没有设置指向私人书库或硬件的可选测试环境变量。WebDAV 互通脚本需安装 WsgiDAV，签名构建需先准备完整版资源。

```powershell
foreach ($v in 'full','lite') {
    go test -p 3 "-tags=$v" -count=1 -timeout 50m ./...
    go vet -tags="$v,editioncheck" ./...
    go test -count=1 -tags="$v,editioncheck" -run '^TestEditionLibrarySample$' -bench '^BenchmarkDesktop/(Scroll|MultiSelectFrame|Search|Filter)$' -benchtime=30x ./internal/app
}
$cases = Get-ChildItem internal/readerengine/*.test.mjs
node --experimental-default-type=module --test $cases.FullName
go test -count=6 -run '^Test(StoreDeduplicatesConcurrentSuggestions|ConcurrentFirstOpenAndConfirmation)$' ./internal/aimemory
go test -tags=editioncheck -count=1 -timeout 25m -run '^TestSignedEditionPackages$' -v ./cmd/calibreno-setup
py -3.11 internal/bookbackup/testdata/local_dav.py

$oldMeasure = $env:CALIBRENO_MEASURE_READER
try {
    $env:CALIBRENO_MEASURE_READER = '1'
    foreach ($v in 'full','lite') {
        go test -count=1 -tags="$v,editioncheck" -timeout 8m -run '^Test(EditionProcess|ReaderTimeoutBudgets)$' -v ./internal/app
    }
} finally {
    $env:CALIBRENO_MEASURE_READER = $oldMeasure
}
```

## 发布前清单

1. 核对 [0.9.0 更新说明](../CHANGELOG.md)和版本号。预览安装包分别为 287.51 和 19.37 MiB，便携 ZIP 分别为 284.31 和 16.17 MiB。构建脚本生成 `SHA256SUMS.txt`。如另行封装或签名，需要按最终文件重新计算校验值。
2. 在独立账号或虚拟机验证正式安装路径、真实历史版本升级、协议归属、用户数据备份及还原。当前的安装器恢复保护限于程序文件。
3. 先在受控环境接入正式 Windows 证书和两组更新密钥。主程序应在封装前完成代码签名，安装包在封装后签名，分别核验。再对两条更新渠道分别演练断网、恢复、重启、版本号和数据保留。禁止发布临时签名测试产物。
4. 用实体 Kindle、KOReader 和两台独立电脑验证传书、进度冲突与同步。补测有封面的大书库、长章和多窗口阅读峰值。
5. 经确认后再发布。现有 `v*` 工作流仍走原路径，双版本标签、清单和更新包不得混放。
