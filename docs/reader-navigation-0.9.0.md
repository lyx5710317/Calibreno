# Calibreno 0.9.0 阅读器翻页、定位和阅读记录

本轮覆盖 Windows Full 和 Lite。两版共用阅读引擎、排序和导出逻辑。沿用现有侧栏、菜单和配色，不需要重新导入书籍。

## 如何使用

- 「笔记」和「书签」右上角的排序图标都可以选「阅读顺序」「最新在前」「最早在前」。笔记默认按更新时间，书签默认按书中位置。笔记保留章节分组，阅读顺序沿用导出报告的章节顺序，书级报告等独立分组仍置顶。
- 点下载图标，选择「导出当前笔记」或「导出当前书签」。当前笔记遵循搜索、类别和选中段落筛选，按报告章节组织。当前书签保留搜索结果和所选顺序，带章节、百分比和摘录。
- 在任一列表选择「导出全书笔记、高亮、划线和书签」，会忽略两个列表的筛选，读取当前书库、书目、格式和文件指纹对应的已保存内容。旧版笔记只能在旧版列表单独导出。书签按阅读进度排列在笔记之后。
- [导出模块](../internal/app/reader_note_export.go)只写入新 Markdown 文件。无扩展名自动补 `.md`。已有文件不会被覆盖，读取笔记失败会清理本次创建的文件。导出只含阅读记录，省略内部定位符、服务信息以及被改写或清空的原回答。导出文件含个人文字和摘录，请留意保存位置。

## 实现和限制

- [打开书籍](../internal/calibre/library.go)只查询选定格式，校验书目 UUID、目录和文件名。PDF 仍交给系统默认程序。256 MiB 占位 PDF 配合带长简介的书目，路径查询由 3 条 SQL 减为 1 条。三轮中位数从 0.519 毫秒降到 0.184 毫秒，单次分配从 14,120 字节降到 2,023 字节。该测试没有启动外部 PDF 程序或测量渲染时间。
- [大文件读取](../internal/readerengine/assets/reader-file.js)对至少 4 MiB 的 EPUB 最多并行读取 3 块，相同请求共享结果。已完成的块缓存上限仍为 8 × 256 KiB。解码、图片和在途数据另计。加载解码模块时可先读 ZIP 尾块。翻章后等待 45 毫秒，空闲时按方向预读相邻正文章节的一个压缩块。跳过非连续章节，预取失败后实际打开时重新读取。
- [翻页](../internal/readerengine/assets/foliate/paginator.js)等待下一次绘制，隐藏窗口用 32 毫秒定时器兜底。跨章时跳过空白边栏，下一章读取失败仍可在原页重试。阅读器启动前三秒的就绪检查间隔从 60 毫秒调整为 35 毫秒，提前就绪或满三秒后恢复 350 毫秒。
- [进度](../internal/readerengine/assets/foliate/progress.js)预先累加章节大小，翻页时直接查表，反查时使用二分查找。优先用精确定位符恢复，定位失效时才使用百分比。分页模式的百分比记录页末，章节边界归到上一章最后一页，滚动模式按可视起点计算。跨设备、切换版式或修改字体后百分比只能近似定位。返回引用时若目标章节失效，会保留返回位置以便重试。

## Windows x64 实测

对照版本 `1ff39ee`。使用 1 万条书目测试库、独立 WebView2 配置目录及 36,048,437 字节的 25 章图文样书。每次翻章前改变字号，核对章节文字、图片解码和离开章节后的资源释放。首屏时间从发起开书到首次检测到就绪，包含检测间隔。结果仅代表本机合成样本。

| Full 指标 | 对照版 | 本次 |
| --- | ---: | ---: |
| 首屏就绪，4 次独立启动的中位数 | 1,117 毫秒 | 1,013 毫秒 |
| 连续跨章 24 次，4 次中位数 | 4,863.5 毫秒 | 2,998 毫秒 |
| 连续跨章 96 次，单次对照 | 19.187 秒 | 12.263 秒 |

首屏四次对照为 1162、1072、1020、1232 毫秒，本次为 1016、989、1058、1010 毫秒。单次波动明显，开发初次试跑亦出现过 1385 毫秒。另一个带 48 MiB 无关数据的 EPUB，Full 三次首屏中位数为 967 毫秒，Lite 为 1,004 毫秒。两版均通过跳到远端章节并返回测试。

| 每版连续跨章 960 次 | Full | Lite |
| --- | ---: | ---: |
| 第 24 次至第 960 次的主进程工作集 | 162.0 → 160.5 MiB | 158.5 → 159.0 MiB |
| 主进程峰值工作集 | 164.2 MiB | 161.3 MiB |
| 同期 WebView2 子进程合计专用内存 | 175.8 → 212.3 MiB | 178.8 → 219.8 MiB |
| 停止 5 秒后 WebView2 专用内存 | 203.8 MiB | 214.3 MiB |
| 停止 5 秒后仍可由弱引用读到的旧文档 | 2 / 960 | 0 / 960 |
| 已离开章节仍可读的独有图片链接 | 0 | 0 |

两个版本均通过模拟读取失败、重试、精确定位、失效定位按百分比回退和连续排队翻页。长测包含高频重排与解码，不能替代数小时的日常使用。弱引用受垃圾回收时机影响。WebView2 专用内存有增长，尚不能据此断言存在泄漏或已消除泄漏。后续应跟踪多小时使用与关书后进程回收，分别观察浏览器缓存、文档和主进程。

## 检查结果

- 全量 Go 测试中，Full 通过 888 项、跳过 7 项，Lite 通过 740 项、跳过 10 项，均无失败。按顶层测试计数。排序、导出、侧栏和文件查询还以随机顺序重复运行了三轮。
- 单独补跑了默认跳过的 `TestPhysicalLibraryStress`，两个版本均通过。每版临时创建 1 万本书、2 万个文件，执行书库体检并遍历封面。Full 体检用时 26.09 秒，Lite 用时 25.23 秒。计入补测后，尚未运行的顶层测试分别为 6 项和 9 项。
- 阅读引擎脚本 57 项全部通过，包含 1 万章节中的页首、页末和章节边界回推、预读失败重试、并发上限、返回失败保留原位置。Windows 双版本编译、静态检查和本地化检查通过。新文本提供简体中文、繁体中文和英文，其他语言使用原有回退策略。
- 侧栏使用原生 UI 测试器验证菜单和排序。文件内容、版本隔离、同名拒绝覆盖和错误清理在临时目录验证。没有自动点击系统保存对话框。未连接个人书库、真实 WebDAV、系统分享菜单、挂载卷和实体 Kindle。Lite 额外跳过三个完整版转换场景。

## 复测

在 Windows 项目根目录运行。`editioncheck` 使用临时目录和合成样书。连续翻页设置为 40 轮，每轮 24 次。比较短测时设为 1 轮并用 `-count=4`。

```powershell
go test -tags=full ./internal/calibre -run '^TestReadingFile$' -bench BenchmarkPDFLookup -benchmem -count=3 -benchtime=400ms
node --experimental-default-type=module --test (Get-ChildItem internal/readerengine/*.test.mjs | Select-Object -ExpandProperty FullName)
$env:CALIBRENO_MEASURE_READER = '1'
$env:CALIBRENO_PROBE_ILLUSTRATED = '1'
$env:CALIBRENO_READER_PASSES = '40'
foreach ($edition in 'full','lite') {
    go test "-tags=$edition,editioncheck" -timeout 14m -count=1 -v -run '^TestEditionLargeEPUBProcess$' ./internal/app
}
$env:CALIBRENO_PROBE_ILLUSTRATED = '0'
foreach ($edition in 'full','lite') {
    go test "-tags=$edition,editioncheck" -count=1 -v -run '^TestEdition(LargeEPUBProcess|DistantChapter)$' ./internal/app
}
Remove-Item Env:CALIBRENO_MEASURE_READER, Env:CALIBRENO_PROBE_ILLUSTRATED, Env:CALIBRENO_READER_PASSES
```
