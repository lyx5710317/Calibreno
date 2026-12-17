# 中文拼音注音

Calibreno 0.8.2 及以上版本可用。词典在插件内，无需联网或模型密钥。一次处理一本书的 EPUB 格式。

## 使用

1. 在「插件 → 添加插件 → 从文件…」选择 `.dalibre-plugin` 包，检查权限后启用。选中一本含 EPUB 的书，右键选择「为 EPUB 标注拼音…」。
2. 选择「全部汉字」「仅生僻字」或「移除本插件的拼音」。范围可选全书或指定章节。章节按 EPUB 阅读顺序中的独立正文文件划分，目录中指向同一文件的多个小节会一起处理。
3. 预览中每行显示章节名和至多四个带拼音的字，仅列出内容会改变的章节。取消勾选可以排除该章。超过 500 个文件时，指定章节用序号范围输入，例如 `1,3-6`，预览分批显示。最后一页确认前取消，整本书都不会写入。
4. 确认后桌面端将结果写回本书的 EPUB，首次替换时保留 `ORIGINAL_EPUB`。已有原件会保留。完成提示中的「撤销」可恢复本次操作前的文件。之后也可以选「移除本插件的拼音」，仅移除本插件生成且结构保持完整的标记。

## 读音和排版

- 仅对查词文本做简繁归一化。「银行行长」和「銀行行長」都读作 yín háng háng zhǎng。原文保留简繁字形、行内标签、数字实体和排版样式。不会给原有注音嵌套第二层标记。
- 「仅生僻字」按简体查询字是否在 GB 2312 一级汉字的 3,755 字内近似判断。切换方式会重新计算所选章节中本插件生成的拼音。多音字、人名、古文和方言可能误读，缺失读音会跳过。读音以普通话为准。
- 支持 UTF-8 编码的 EPUB 正文。按书籍语言、局部语言与正文标签识别范围，跳过加密文件、导航、已有 ruby、代码、公式、脚本、SVG 和明确标为其他语言的内容。没有语言声明时，含日文假名或韩文音节的文本段会跳过。
- 注音使用标准 ruby 和 rt。阅读器对注音的支持程度会影响竖排、行距和分页。建议先用书籍副本试一章，检查版面后再处理整本书。

## 构建和验证

在仓库根目录使用 PowerShell、Go 和 Node.js 执行。测试自动生成 EPUB 和临时书库，无需个人藏书。

```powershell
New-Item -ItemType Directory -Force build/reading-pinyin-preview | Out-Null
go build -o ./build/reading-pinyin-preview/dalibre-plugin.exe ./cmd/dalibre-plugin
$env:DALIBRE_PLUGIN = (Resolve-Path ./build/reading-pinyin-preview/dalibre-plugin.exe).Path
Push-Location marketplace
npm ci
node build.mjs chinese-pinyin
& $env:DALIBRE_PLUGIN check plugins/chinese-pinyin
node --test test/chinese-pinyin.test.mjs
node index.mjs --check
& $env:DALIBRE_PLUGIN pack plugins/chinese-pinyin -o ../build/reading-pinyin-preview
Pop-Location
$env:CALIBRENO_PINYIN_PACKAGE = (Resolve-Path ./build/reading-pinyin-preview/*chinese-pinyin-0.1.0.dalibre-plugin).Path
go test -count=1 -run '^TestPinyinPluginRoundTrip$' ./internal/app
Get-FileHash -Algorithm SHA256 $env:CALIBRENO_PINYIN_PACKAGE
```

## 组件与许可

插件源码采用 GPL-3.0-or-later。包内 assets 目录附带以下许可文本。

- [pinyin-pro](https://github.com/zh-lx/pinyin-pro) 3.29.5 提供读音与词组匹配，MIT。
- [opencc-js](https://github.com/nk2028/opencc-js) 1.0.5 提供转换引擎，MIT。使用其随附的 [OpenCC 词典](https://github.com/BYVoid/OpenCC) 进行繁转简查询，词典采用 [Apache-2.0](https://github.com/BYVoid/OpenCC/blob/master/LICENSE)。
- [fflate](https://github.com/101arrowz/fflate) 提供 ZIP 读写，MIT。一级汉字表由构建脚本按 GB 2312 区位生成。
