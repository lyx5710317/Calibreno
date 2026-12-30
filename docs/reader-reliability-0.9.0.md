# Calibreno 0.9.0 第八阶段连续阅读与同步验收

本轮覆盖 Windows x64 完整版和 Lite。沿用[既有阅读侧栏](reader-sidebar-design.md)和配色，未新增界面。测试使用临时书库、独立 WebView2 配置和本机回环服务，未调用个人 AI 接口，未向用户的 WebDAV 空间或实体设备写入。

## 图文 EPUB 阅读

[图文测试](../internal/app/edition_illustrated_windows_test.go)在 1 万条合成书目的书库中打开 36,048,437 字节的 EPUB。25 章各有一张独立的 800 × 600 PNG 和一张跨章共享的小图。每章只占一页，切换字号后前进或后退一页，检查正文、图片尺寸与解码结果，尝试重新读取刚离开章节的独立图片 URL。一次单向遍历包含 24 次跨章翻页。

[分页器](../internal/readerengine/assets/foliate/paginator.js)原来每次调整字号都会重新申请章节资源，跨章时只释放一次。修复后，同一章重新排版复用已加载的资源地址，仍重新创建排版文档。新章节读取失败时保留旧索引和文档。实测模拟一次读取异常后可从原章正常重试。

- 96 次翻页对照中，完整版修复前有 25 次离开章节后独立插图 URL 仍可读取，修复后为 0。前 24 次翻页后的 WebView2 子进程私有提交量从 230.8 MiB 降至 173.7 MiB。单次对照的末次读数分别为 179.9 和 185.2 MiB，不能据此声称所有时点内存都下降。
- 加长测试每版独立启动一次，各完成 24 次单向遍历。每次离开章节都检查原插图 URL，每 24 次翻页采样一次内存。每个进程持续约 2 分钟，未模拟数小时的日常阅读。

| 指标 | 完整版 | Lite |
| --- | ---: | ---: |
| 翻页次数 / 旧独立插图仍可读取次数 | 576 / 0 | 576 / 0 |
| 主进程峰值工作集 | 164.0 MiB | 164.4 MiB |
| 最后一次主进程工作集 | 161.7 MiB | 162.1 MiB |
| WebView2 子进程私有提交量最高采样值 | 212.7 MiB | 201.1 MiB |
| 最后一次 WebView2 子进程私有提交量 | 196.2 MiB | 201.1 MiB |

两版使用真实 WebView2。隐藏测试窗口里直接等待图片显示帧曾超时，改用 `createImageBitmap` 解码并立即释放位图，单次遍历超时设为 45 秒。仅在图文测试子进程关闭后台计时器限速。未关闭浏览器缓存或强制垃圾回收。两种内存指标的口径见[第七阶段说明](reader-performance-0.9.0.md)。

## AI 长章和连续对话

- [应用测试](../internal/app/reader_long_chapter_test.go)向阅读助手提供 32 段、每段 8,000 个 Unicode 码点的合成材料。32 次摘要恰好合计 8,000 字，再合并 1 次、追问 12 次，共核对 45 次本机 HTTP 请求。检查预览与发送内容一致，最多携带最近 4 轮历史，长回答只缩短发送的副本。两次离线重开后，原始回答和第 32 段定位仍存在。
- [摘要合并](../internal/readingai/conversation.go)每收到一段就从 8,000 字额度中扣除实际长度，至少为每个剩余片段留一个字。已经无法合并时立即结束，未完成的回答不入库。异常样本从发出 32 次请求降至 1 次。已发送请求仍可能计费。
- 使用确定性模拟回复，验证了请求与本地保存流程。未评价在线模型的回答质量、计费或延迟。

## WebDAV 与设备传书

- [WebDAV 连接检查](../internal/webdav/client.go)对同一随机文件连续改写两次，每次保持长度、改变内容，在移动前回读并核对内容和强 ETag。这样可以识别只根据目录、文件长度或低精度时间生成的无效标记。探测无法证明服务器在所有负载下都满足条件写入语义。
- [双客户端测试](../internal/webdav/progress_test.go)使用两套独立 SQLite 数据与两个 HTTP 客户端。两端同步到 50% 后分别读到 80% 和 20%。在获取版本到提交更新之间插入另一端的写入，确认冲突后保留两份进度。模拟空间不足返回 507，旧进度未被覆盖。明确选择 20% 后两端收敛。
- [WsgiDAV 互通](../internal/bookbackup/testdata/local_dav.py)使用两个临时目录。WsgiDAV 4.4.1 默认文件提供器在同秒、等长更新时可能返回相同标记。固定测试文件修改时间后验证写入被拒绝。另一个测试目录使用基于内容的 ETag，验证中断上传未发布快照、两次加密备份、重连后从旧快照恢复两项。未降低客户端判断标准。
- [USB 磁盘模式](../internal/device/usbms/usbms.go)在关闭临时文件后核对文件类型和长度，检查通过才替换设备原书。模拟设备报告写入成功但只保留三分之一数据时，原书仍保留。此检查不能识别同长度的数据损坏。[Kindle 临时卷测试](../internal/device/kindle/kindle_test.go)覆盖重连、同名不同 UUID、同 UUID 重传与旁边的 `.sdr` 文件保留。

## 全仓库回归与交付核对

| 测试 | 通过 | 跳过 | 失败 |
| --- | ---: | ---: | ---: |
| Go 完整版 | 699 | 13 | 0 |
| Go Lite | 624 | 11 | 0 |
| 阅读引擎 JavaScript | 33 | 0 | 0 |

Go 只统计顶层用例。两版均通过全仓库 `go vet`，并分别从日志确认完整版长章测试和 Lite 侧栏测试。常规测试默认跳过依赖硬件、挂载卷、用户书库、外部插件、转换环境或本机服务的用例。另行通过 WsgiDAV 互通、两版远距离章节往返与图文测试，以及完整版 5 项使用随包转换环境的桌面转换、PDF 续做、MCP 和传书重启测试。专项结果未加进表格。

已核对 Windows x64 两个安装包和两个便携 ZIP 的 SHA-256、版本标签、内嵌 ZIP 及展开目录，完整版 713 个文件、Lite 3 个文件均匹配。另用隔离安装器验证安装、程序占用保护、降级限制、显式回退、升级、双向切版与卸载后数据保留。未替换日常安装。

## 复测

使用 Windows x64、PowerShell 7.3 以上、WebView2、Go 和 Node.js。WsgiDAV 互通另需 Python 3.11 以上和 WsgiDAV 4.4.1。从仓库根目录运行，在当前 PowerShell 进程内临时设置测量开关。将带变量的 Go 标签参数整体加引号，避免 PowerShell 原样传递变量名。

```powershell
foreach ($v in 'full','lite') {
    go test -count=1 -p 3 "-tags=$v" -timeout 40m ./...
    go vet "-tags=$v,editioncheck" ./...
}
$cases = Get-ChildItem internal/readerengine/*.test.mjs
node --experimental-default-type=module --test $cases.FullName
py -3.11 internal/bookbackup/testdata/local_dav.py
$oldMeasure = $env:CALIBRENO_MEASURE_READER
$oldPasses = $env:CALIBRENO_READER_PASSES
try {
    $env:CALIBRENO_MEASURE_READER = '1'
    $env:CALIBRENO_READER_PASSES = '24'
    foreach ($v in 'full','lite') {
        go test -count=1 -timeout 12m -v "-tags=$v,editioncheck" -run '^TestEdition(IllustratedReading|DistantChapter)$' ./internal/app
    }
} finally {
    $env:CALIBRENO_MEASURE_READER = $oldMeasure
    $env:CALIBRENO_READER_PASSES = $oldPasses
}
```

## 发布前仍需验证

1. 当前未检出实体 Kindle，也没有第二台独立测试机。还需要实际 USB 或 MTP 设备重连、真机阅读验证、双机同时翻页与断网重连。现场先使用独立测试书和测试账号。
2. Windows 两版仅构建本地预览。正式签名、独立更新渠道和线上发布尚未执行。构建工具仍提示部分非简体中文语言缺少翻译。参见[安装与交付检查](windows-editions-0.9.0.md)。
3. 数小时连续阅读、多窗口、真实高分辨率图书及多个机型仍需补测。
