# Calibreno 0.9.0 发布前稳定性说明

适用范围为 Windows x64 的 Full 和 Lite 本地预览包。保留原有配色、窗口和菜单。此版没有发布到线上更新源。

## 关书与长时间翻页

- 固定版式 EPUB 先载入完整的新跨页，再移除旧页面和图片。第二页读取失败时保留原先位置，释放已加载的另一半。跳转到同一跨页的另一侧也会更新阅读位置。
- 关闭阅读器时等待已排队的导航和最后一次进度写入，沿用原生关闭流程的 2 秒等待上限。保存布局后清理文档、图片对象链接、观察器、选区、引用和目录，再释放原生 WebView。书内跳转历史上限为 256 条，不影响书签和最近阅读。
- Windows WebView2 独立进程使用 25 章图文 EPUB 测试，每次跨章都调整字号并检查图片。表中每组运行 40 轮，共 960 次跨章。主进程与 WebView2 子进程分别统计。

| 指标 | Full | Lite |
| --- | ---: | ---: |
| 跨章、重排及图片核验耗时 | 107.381 秒 | 112.293 秒 |
| 主进程工作集峰值 | 164.7 MiB | 165.0 MiB |
| 已离开章节仍可读的独有图片链接 | 0 | 0 |
| 暂停 5 秒后仍可由弱引用读取的旧文档 | 0 | 2 |
| WebView2 专用内存，第 24 次至第 960 次 | 191.4 → 228.9 MiB | 171.9 → 221.9 MiB |
| 暂停 5 秒后 WebView2 专用内存 | 204.0 MiB | 211.1 MiB |

两版均通过最后一张图片释放检查和固定版式双页故障测试。上述内存测量发生在关书前，弱引用数量受垃圾回收时机影响。跨章压力测试不能代表数小时日常阅读，仍需跟踪浏览器内存趋势。

## 更新、失败重试与回退

[更新模块](../internal/app/appupdate.go)沿用用户选择的检查频率、正式或预览通道和跳过版本。Full 和 Lite 保留独立设置。仅配置了各自签名公钥的构建启用在线更新，用户选择安装后才下载。普通预览包仍应通过本地包升级。

- 下载超时、部分网络中断、短下载或 HTTP 408、500、502、503、504 时，按 1 秒、2 秒间隔最多重试两次。每次从头下载，单次连续 2 分钟无进度会超时。取消可中断重试等待。
- 完整包接收后，签名验证或文件替换失败不会自动重试。一次操作只在开始时做一次阅读快照，成功后只发起一次重启。回环测试使用临时测试密钥，未使用正式密钥或实际发布源。
- 标准 Windows 安装可在完全退出后运行保留的旧版安装包，确认降级。静默回退需显式指定 `/DOWNGRADE`，切版另需 `/SWITCH`。安装事务遇到未提交替换时重跑安装器可触发恢复。详见[双版安装说明](windows-editions-0.9.0.md)。
- 两个独立目录并存的开发安装应分别保留原程序。资源一致时可在程序退出后按目录恢复对应的旧可执行文件。安装器采用单一安装目录，不适合直接覆盖这种并存布局。程序回退不会回退个人资料，恢复旧数据前先保存现有数据。

## 整库备份与恢复

两版都内置 `library-snapshot` 命令。**先关闭所有使用该书库的程序。** 备份包含书库目录中的数据库、电子书、封面、附加文件、回收站及子目录，按原样保存文件内容。不会自动收集目录外的个人设置、阅读进度或对话。副本未加密，请存放在可信位置。

以下是 PowerShell 7 示例。修改书库、备份和恢复路径，父目录应已存在，备份和恢复目标必须是新目录。路径含空格时请保留引号。

```powershell
$app = Join-Path $env:LOCALAPPDATA 'Programs\Calibreno\Calibreno.exe'
$library = 'D:\Books\Library'
$backup = 'E:\Backups\Calibreno-01'
$restored = 'D:\Books\Restored-01'
function Invoke-LibrarySnapshot([string]$Operation, [string]$Source, [string]$Target) {
    $arguments = 'library-snapshot ' + $Operation + ' "' + $Source + '"'
    if ($Target) { $arguments += ' "' + $Target + '"' }
    $p = Start-Process -FilePath $app -ArgumentList $arguments -PassThru -Wait -WindowStyle Hidden
    if ($p.ExitCode -ne 0) { throw "Library snapshot failed ($Operation)" }
}
Invoke-LibrarySnapshot create $library $backup
Invoke-LibrarySnapshot verify $backup
Invoke-LibrarySnapshot restore $backup $restored
```

[本地备份实现](../internal/calibre/offline_backup.go)读取 SQLite 完整性检查结果，核对文件相对路径、长度、内容和空目录。创建时复读来源与副本，恢复时复核备份清单和落盘结果。存在未处理的数据库日志、链接、非常规文件、校验不符或目标已存在时停止。不要手动删除 SQLite 日志，请由原应用完成恢复并正常关闭。

文件先写入目标父目录内的临时目录，逐个同步到磁盘，全部检查完成后才改为目标名称。突然断电可能遗留 `.calibreno-pending-` 开头的临时目录，请保留原书库，重新核验备份后再操作。校验和可识别意外损坏，不能认证外来备份。未模拟真实断电，也不保证网络卷具有本地文件系统的写入语义。

阅读器个人数据继续走设置里的阅读记录备份。自动快照会完整读取当天压缩档以识别截断，新快照回读成功后才轮换旧档。恢复沿用事务和本地优先规则。建议在切版或迁移前同时保存书库和阅读记录。
