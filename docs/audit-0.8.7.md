# Calibreno 0.8.7 代码审计与验证记录

2026-12-18，在 Windows x64 上以主线 0.8.6（`ecd0f69`）为基础，整合阅读、设备、书库保护和插件功能。全仓自动检查覆盖 Go 模块、阅读器脚本、转换工具、插件和站点。人工复核集中在可能造成数据损失、权限误用和功能回退的路径。

## 主要发现与处理

| 触发条件 | 风险 | 修复与回归依据 |
| --- | --- | --- |
| 阅读中同步 WebDAV 进度 | 关闭阅读器的流程会停止翻页和后续保存 | 同步改用 `checkpoint()` 等待待保存进度，写入失败阻止同步并允许重试。关闭时才执行 `finish()`。见 [阅读器测试](../internal/readerengine/reader-sync.test.mjs) |
| 断开阅读服务时设置无法写入 | 原认证信息可能丢失 | 先保存设置，成功后再清理凭据。见 [断开连接测试](../internal/app/reading_services_test.go) |
| 书库上方弹出备份或摘录窗口 | 书库可能响应删除等快捷键 | 补齐弹窗判断，弹窗聚焦时屏蔽底层快捷键。见 [窗口逻辑](../internal/app/view.go) |
| Kindle 重新连接为只读，旧菜单仍持有可写状态 | 可能启动无效传输任务 | 按设备和存储标识重新匹配后，核对当前权限。菜单和拖放均有[回归测试](../internal/app/portable_test.go) |
| 整合主线批次恢复与 WebDAV 恢复 | 同名方法冲突，可能混淆恢复来源 | 单独提供 `ImportBackupFormat`，保留原批次恢复入口。覆盖书库、批次和远端快照恢复用例 |
| 本地转换目录滞后于主线 | 安装后 PDF 预览和续转可能回退 | 重新核对 0.8.6 转换资源，验证 OCR、Kindle 和桌面及 MCP 转换路径 |

## 验证结果

- 干净源码副本上执行 `go test -count=1 -timeout 8m ./...` 与 `go vet ./...`。48 个包，712 项测试及子测试通过，9 项跳过，0 项失败。已指定拼音插件包、Windows 转换运行时及经 SHA-256 校验的 Kindle 转换工具压缩包。
- 单独补测其中 4 项并通过。使用临时回环 WebDAV 服务验证互通。以只读方式打开现有书库，读取书目和详情，检查主界面，核对设置和数据库哈希未变。书库写入测试只使用本地临时目录。
- Node 24 下通过阅读器 8 项、PDF 转换 2 项、插件 18 项测试。校验 15 个插件和市场索引，打包中文拼音插件。站点和插件使用锁文件重新安装依赖后构建通过，站点生成 14 页。
- Go 工具链调至 1.27.5，更新 Go 模块、站点和插件构建依赖。`go mod verify` 通过，`go mod tidy -diff` 无差异。`govulncheck` 扫描应用源码以及三个 npm 项目的 `npm audit` 复扫未报告已知漏洞。
- `go tool mygo i18n check ./cmd/dalibre` 通过。繁体中文等部分语言仍有缺少译文的提示，会使用回退语言。

## 可复现检查

在干净检出目录准备各项目依赖。按实际文件位置设置 `CALIBRENO_PINYIN_PACKAGE`、`CALIBRENO_TEST_CONVERSION_RUNTIME` 和 `CALIBRENO_TEST_KINDLE_ZIP`。本地 WebDAV 测试需 Python 3.11 与 WsgiDAV。以下命令使用 PowerShell。

```powershell
go mod verify
go mod tidy -diff
go test -count=1 -timeout 8m ./...
go vet ./...
govulncheck ./...
py -3.11 internal/bookbackup/testdata/local_dav.py
node --test internal/readerengine/reader-wheel.test.mjs internal/readerengine/reader-passage.test.mjs internal/readerengine/reader-sync.test.mjs conversion-runtime/test/pdf-runtime.test.js
go tool mygo i18n check ./cmd/dalibre
foreach ($dir in 'marketplace', 'conversion-runtime', 'site') {
    npm --prefix $dir audit
}
go build -o build/dalibre-plugin.exe ./cmd/dalibre-plugin
$env:PATH = (Resolve-Path build).Path + ";" + $env:PATH
Push-Location marketplace
node build.mjs
foreach ($folder in @(node index.mjs --folders)) {
    dalibre-plugin check $folder
}
node --test @(Get-ChildItem src,test -Recurse -File | Where-Object Name -match '\.test\.m?js
go tool mygo build -platform windows/amd64 -o build/verify ./cmd/dalibre
```

## 验证边界

仍有 5 项依赖真机或平台的用例未运行，包括真实 Kindle、系统分享菜单和 3 项依赖 POSIX Shell 的插件工具测试。未向外部 AI 或 WebDAV 账号发送用户数据，未验证第三方服务商或跨网盘环境。其他平台没有实机验收。摘录仅在 Calibreno 本机归档和编辑，未对接 Bookno。
 | ForEach-Object FullName)
node index.mjs --check
Pop-Location
npm --prefix site run build
go tool mygo build -platform windows/amd64 -o build/verify ./cmd/dalibre
```

## 验证边界

仍有 5 项依赖真机或平台的用例未运行，包括真实 Kindle、系统分享菜单和 3 项依赖 POSIX Shell 的插件工具测试。未向外部 AI 或 WebDAV 账号发送用户数据，未验证第三方服务商或跨网盘环境。其他平台没有实机验收。摘录仅在 Calibreno 本机归档和编辑，未对接 Bookno。
