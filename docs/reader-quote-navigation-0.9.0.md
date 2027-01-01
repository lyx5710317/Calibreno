# 本书对话的本地引文定位

## 阅读时怎样使用

回答结束后，阅读器会在这本书里查找带引号的短句。找到唯一匹配时，短句后会出现蓝色的「【1】」。点击编号会跳到原文，临时高亮约 1.8 秒。点击顶部的「返回阅读位置」回到出发点。连续查看多个出处时保留第一次跳转前的位置。

例如，测试回复中有“渡船在第二声钟响后离岸”。原文里的“第二声”使用了强调排版，阅读器仍能精确找到这句话。如果两章里都出现了同一句话，或回答把“第二声”改成“第三声”，这句话就没有可跳转的编号。

**编号表示核对过文字和位置。** 模型的概括、章名与推断仍需要读者判断。没有匹配的段落保留原样。普通对话不会因为出现引号而扫描书籍。选文和章节问答继续使用已附材料的来源编号。

保存为笔记后，删除原对话不影响查阅。完整版和 Lite 打开原书中的笔记时都能离线定位。修改笔记正文后，点击「查看 AI 原回答」可查看原引文。手写的正文和想法不自动加链接。

## 实现与限制

- [提取候选](../internal/readingtext/quotes.go)只处理已经完成的回答，识别中文单双引号、直角引号及英文双引号。每条回答最多选取 8 个不同短句，单句不超过 120 个 Unicode 码点，去掉空白后至少 6 个。忽略代码、链接等不适合插入编号的内容。
- [阅读引擎](../internal/readerengine/assets/reader-search.js)在可重排书籍的线性正文中逐节查找。允许同段内跨行内标签，忽略排版空白，保留大小写和标点差异。排除目录、注音辅助文本和可识别的隐藏内容。固定版式、跨段拼接及无法完整读取的书籍不提供这种定位。
- [调度与显示](../internal/app/reader_quotes.go)合并相邻回答的候选，优先核验新回答。一次扫描最多 8 个候选，最多 4096 个分节、50 万个文本节点、约 1600 万个 UTF-16 代码单元。扫描上限为 12 秒。达到限制、章节缺失或扫描取消时不把部分结果标成唯一出处。可以重新打开对话或笔记再试。
- [点击核验](../internal/readerengine/assets/reader.js)在跳转前和正文显示后复核范围与字句。定位失效时保留原阅读位置。高亮只用于查看，不写入划线或高亮笔记。
- 匹配只发生在当前阅读窗口。链接由本机生成，模型写下的编号不带定位权限。对话历史、笔记和 Markdown 导出保留原文，不写入临时编号和定位符。重开时根据当前书籍重新核验。不会增加模型请求、重新上传文件或把本地匹配结果带入追问。

## 验证

使用自制 EPUB 和本机测试响应，无需个人书库或 AI 密钥。Windows x64 的真实 WebView2 测试在隔离的子进程和用户目录中打开双章节样书。分别验证唯一短句、重复句、改写句、跨标签定位、错误文本不跳转、临时高亮及返回原位置。阅读侧栏测试另外覆盖点击、草稿和历史隔离、删除对话后查看笔记及编辑后的原回答。

本次 Windows x64 回归按顶层用例统计，完整版通过 817 项、跳过 6 项，Lite 通过 681 项、跳过 9 项。两版均无失败，均通过 WebView2 引文定位专项及 Go vet。阅读引擎的 48 项 JavaScript 测试全部通过。跳过的 WebDAV 互通用例已在本地临时服务单独通过。其余跳过项涉及真实书库、挂载卷、Kindle、系统分享及 Lite 不运行的三项转换流程。本次没有调用线上模型。

以下命令可复测本阶段的核心功能。

```powershell
node --experimental-default-type=module --test (Get-ChildItem internal/readerengine/*.test.mjs).FullName
foreach ($v in "full","lite") {
    go test -count=1 "-tags=$v" ./internal/readingtext ./internal/app
}
$old = $env:CALIBRENO_MEASURE_READER
try {
    $env:CALIBRENO_MEASURE_READER = "1"
    foreach ($v in "full","lite") {
        go test -count=1 -v "-tags=$v,editioncheck" -timeout 5m -run '^TestEditionQuoteNavigation$' ./internal/app
    }
} finally {
    $env:CALIBRENO_MEASURE_READER = $old
}
```
