# 阅读设备与传输

在书架或列表右键一本书，也可以打开书籍详情的「更多」菜单，再选择「传输」。四个目的地的配置都在「设置 → 传送设置」。如果 Kindle、BOOX 或 KOReader 还没有可用的连接，从传输菜单可以直接进入对应设置。

| 目的地 | 传输方式与配置 |
| --- | --- |
| Kindle | 插入能识别为 USB 磁盘的 Kindle 后，可在「传输 → Kindle」选择 USB 直传。也可以在 Kindle 标签添加 Send to Kindle 收件地址和 SMTP 发件账户，再从同一菜单选择收件人。发件地址需要加入 Amazon 账户的认可发件人列表。[Amazon 说明](https://digprjsurvey.amazon.co.uk/csad/help/node/G7NECT4B4ZWHQ8WV) |
| 微信读书 | 在「传送设置 → 微信读书」打开专用 Chrome 或 Edge 窗口扫码登录。随后从单本书的「传输 → 微信读书 → 发送到微信读书」提交 EPUB。也可以打开官网手动导入。[微信读书书架](https://weread.qq.com/web/shelf) |
| BOOX | 电脑和 BOOX 接入同一网络。在设备上打开 BOOXDrop，把它显示的地址填到 BOOX 设置，测试连接并保存。设备未确认接收时，可先检查接收记录。直传不可用时，可以打开设备上传页手动传书。[BOOX 说明](https://help.boox.com/fa5fa/48481/36dc4) |
| KOReader | 电脑和设备接入同一网络。在 Calibreno 的 KOReader 标签启用无线设备连接，可配置端口和密码。在阅读器的 Calibre 插件中选择「连接」，再回到 Calibreno 的传输菜单发送。首次连接可能需要在设备上选择接收目录。[KOReader 说明](https://github.com/koreader/koreader/wiki/Calibre) |

KOReader 直传使用 Calibre 无线设备协议。工具栏的 OPDS 共享另提供书目浏览和按需下载，读者可以在设备上主动选择要下载的书。

启用 MCP 并允许修改后，Agent 可以把书库已有格式发送到 KOReader、BOOXDrop 或微信读书。传送状态按书显示，只有 `confirmed` 表示接收方已确认。遇到 `pending` 或 `unconfirmed`，先在设备或微信读书中核对接收情况。[MCP 传书说明](mcp/README.md#send-books)

## 任务记录

从侧栏底部打开「任务记录 → 传送」，按目标或状态筛选，展开批次查看逐本结果。Kindle 邮件显示邮件服务器是否接受，USB 显示文件是否写入设备。KOReader 的传输完成表示文件已传输，设备书目可另行核对。连接中断、结果不明的书会列为「待核对」。

本轮结果会保留到下次打开程序。已确定失败且仍能核验原文件和目标的记录显示单本重试入口，重试历史会关联原任务。微信读书原有历史仍可在「传送设置」查看，新任务可关联已有的人工确认流程。

在同一个任务入口也可以查看 OPDS 入库、格式转换和导入批次。从已完成的任务定位书籍或导出的文件，从待复核批次进入「待整理」。OPDS 入库中断后先核对库内结果。PDF OCR 可在核验源文件和工作区后继续。

通过 MCP 直接添加书籍时，文件处理结束后会写入导入结果。若程序在此之前退出，可在书库中核对已入库的文件。

## OPDS 局域网书库

在共享端打开书库，在「设置 → OPDS」启用「通过 OPDS 共享此书库」，复制显示的地址。另一台电脑在 Calibreno 的「设置 → OPDS → 添加书目」粘贴该地址。KOReader 可以在文件浏览器的搜索菜单中添加同一个 OPDS 目录。已有目录可直接刷新。

目录首页可浏览所有书籍、最近 30 天新增的书、格式、书籍类型、书籍状态、作者、丛书和标签。搜索针对当前共享书库。书籍列表可用格式、书籍类型、书籍状态、出版社和语言组合筛选，每项筛选可选一个值。选中一本书即可查看可用格式，并选择要下载的文件。「想读」「在读」「已读」「弃读」「存档」向可访问目录的读者显示，且只能在共享端修改。

在 Calibreno 的书籍结果页，可用顶部按钮切换「网格」「封面」「列表」。OPDS 会单独记住上次所选的视图。

已配置登录的目录使用共享端设置的用户名和密码。Calibreno 客户端按所选界面语言请求目录，未指定语言时使用共享端的界面语言。

## 微信读书传书

1. 在传送设置打开登录窗口，通过微信读书官网扫码。未显示二维码时，可以点击网页上的「登录」。扫码后回到 Calibreno 检查连接。专用窗口会保留登录会话，过期后可以再次扫码。
2. 选择一本书发送。Calibreno 会把书库里对应的 EPUB 交给官网上传表单。如果缺少 EPUB 且当前版本支持转换，先转换，再从完成提示点击「发送到微信读书」。
3. 最近传书记录会显示导入结果。遇到「待核对」，先打开微信读书查看书架或「我的文档」，找到书后再确认已导入。同一文件已导入或待核对时，重新发送需要再次确认。

官网上传表单不可用时，从书籍菜单选择「手动导入」。Calibreno 会打开官网并定位 EPUB，由你在网页选取这个文件。

## Kindle 删书前的本地备份

从 USB 磁盘模式的 Kindle 删除书籍时，Calibreno 会先检查同一目录。还有同名其他格式时，保留共用的阅读记录。删除最后一个格式前，程序将该书的 `.sdr` 和旧式关联文件复制到电脑，并用 SHA-256 校验。备份失败会跳过这本书。清理失败时，书籍可能已经删除，请先刷新设备查看。

Windows 默认位置为 `%APPDATA%\Dalibre\calibreno\kindle-backups`。每个成功的备份目录包含 `manifest.json` 和按设备原路径保存的文件。以 `.pending-` 开头的目录是未完成的备份。备份可能含私人笔记，明文存在本机，不自动清理。它不含电子书正文，也不包含 Kindle 的全局笔记数据库。

### 恢复缺失的阅读记录

1. 将同一份书籍文件传回原 Kindle 的原路径。从「设置 → 传送设置 → Kindle → Kindle 阅读记录备份」打开本机列表。设备未连接时也可查看备份目录。
2. 点击「预览恢复」。应用检查设备标识、原路径、书籍及备份文件的 SHA-256，列出将补回的文件和将保留的现有文件。重新转换过的书籍可能有不同的指纹。
3. 确认后点击「恢复缺失文件」。应用再次检查预览，逐文件写入临时位置并回读校验，目标文件仍不存在时才放入原路径。已存在的文件即使内容不同也不会覆盖。预览过期时重新预览，操作中途请勿拔线。

恢复以文件为单位，不合并同一文件内的笔记。若写入中断，先检查设备文件和原备份，再重新预览。当前仅适用 USB 磁盘模式，已用模拟卷测试，实机验收待完成。

## 无盘符 Kindle 只读预览

1. 在 Windows 上用数据线连接 Kindle 并解锁。若设备显示连接选项，选择传输文件。等待设备出现在左上角的书库切换菜单中，选择「Kindle (MTP)」。
2. 用原有书架、列表、搜索或格式筛选浏览 `documents`。列表先显示文件名，未批量下载正文。设备上的内容改变后点「刷新」。
3. 选择一本或多本书，点「添加到书库」。应用核对设备文件及父目录，复制到临时文件，检查长度后读取内嵌书目信息。相同格式和内容的文件已在本地时复用原书。中止会保留已完成的书籍。
4. 每次识别设备时默认只读。浏览、刷新和复制无需打开传书开关。MTP 不提供弹出、覆盖、写入阅读记录或恢复批注操作。请等传输结束后再断开。原有 USB 磁盘和邮件传书入口保留。

当前按 USB 厂商标识、设备名称或描述中的 Kindle 字样以及可读的 documents 目录识别。被改名的设备、部分驱动或受限存储可能无法识别。请先解锁，检查数据线，并在设备管理器中确认便携设备驱动正常。重新插拔后仍然无法访问时，查看「设置 → 运行诊断」。

## 无盘符 Kindle 传书与移除

这是 Windows 预览功能，尚待实体设备验收。驱动明确报告可读写时，「设置 → 传送设置 → Kindle」才显示「本次连接允许通过 MTP 传书」。勾选后回到书库，选书并使用原有「传输 → Kindle」菜单。也可将支持的文件拖到设备书架。取消勾选或断开连接会关闭传书。

- 每本书直接在 `documents` 下新建，文件名带随机后缀。即使重复发送也不会更新旧书。传送前检查剩余空间和文件名冲突，传完核对对象、长度与回读内容的 SHA-256。若提交后断线、取消或校验失败，设备可能已有副本。先刷新列表并核对文件，再决定是否重试。程序不会猜测哪个文件可以清理。
- 只有这次连接中新传、校验通过且设备提供稳定标识和删除权限的书，才允许确认移除。存在同名批注目录、内容变化、身份不确定或备份失败时会中止。批量操作逐本执行，已完成的操作保留。
- 移除前将整本书复制到应用配置目录下的 `calibreno/mtp-removed/book-…/`，从本地磁盘重读验证后再次核对设备文件。点「查看移除备份」可打开副本目录，需要时可重新传书。副本为明文，由用户自行保管和清理。这与 USB 磁盘模式的「Kindle 阅读记录备份」分开。

## Kindle 摘录预览

打开「设置 → 传送设置 → Kindle」。点「预览本地摘录」选择 `My Clippings.txt`，或者在已连接的 Kindle 旁点击读取摘录。支持非空的 UTF-8 文本、BOM、中英文标注、笔记和书签。单个文件上限为 16 MiB 和 50,000 条原始记录。未识别的记录保留原文。

按书切换，逐条查看位置、时间和原文。只有书名和第一作者能唯一匹配时才会自动关联。其余条目可搜索书名或作者后手动选择，点「在书库中显示」跳转。指纹包含来源、原始书名行、类型、位置和正文。缺少可靠位置的条目按整条原文去重，保留不同时刻写下的相同短句。

### 本地归档与导出

1. 预览不自动保存。打开书库后，点「全部存入归档」保存这次预览里的所有书籍和摘录，包括未关联和未识别的条目。重复导入保留第一份原文和已保存的关联，内容改变时另存为新条目。
2. 在相同书库的 Kindle 设置里点「本地归档」，无需连接设备。修改关联或选择取消关联后点「保存关联」。按书籍 UUID 查找，失效的关联不会自动指向同名书。
3. 归档后点「查看归档」回到刚才选中的条目，或从「本地归档」中选择一条，点「编辑摘录」。上方保留摘录原文，在「本地编辑稿」中修改，点「保存」生效。只有位置的书签也可以补写文字。未保存就取消会出现确认提示。
4. 想撤销编辑时，点「恢复原文」再点「保存」。恢复只移除该条的本地编辑稿。重复导入相同摘录不会覆盖编辑稿。若其他窗口已经改过当前条目，保存会中止，请先复制未保存的文字，再重新打开归档核对。
5. 在「本地归档」里点「导出本书」可新建本地文件。「Markdown · 当前正文」使用已保存的编辑稿，未修改的条目使用原文。「Kindle TXT · 原文」保留 Kindle 原始条目。文件预览只显示和导出刚读入的内容。遇到同名文件请换目录或文件名。

原文、编辑稿和书籍关联以明文 SQLite 保存在应用配置目录下的 `calibreno/clippings/`，每个书库一个文件。请按个人笔记保管。不会改动原始文件或 Calibre 数据库，不会向 Kindle 写回，也不接入 AI、WebDAV 或第三方笔记服务。

## 运行诊断

「设置 → 运行诊断 → 检查本机」检查当前书库目录和数据库写权限、转换程序与 OCR 依赖文件、系统 WebView、USB 磁盘与 WPD 枚举状态、系统凭据库的读写与清理。书库目录和凭据库会分别创建临时探针，完成后清理。数据库仅检查写入权限。文件存在性检查不能替代实际转换或 OCR 验收。

阅读助手与 WebDAV 需要先在各自的设置中启用。PDF 图片输入测试在「设置 → AI 服务 → PDF 识别」单独进行。只有单独点对应测试按钮才访问服务。AI 请求模型列表，WebDAV 复查目录、临时文件读写、移动、条件更新和删除。诊断不会发送当前书籍。未接入某类设备时显示未连接，WPD 无法读取存储时提示解锁或重连。

「预览报告」展示本次会话各项最近的检查时间、状态和建议。报告按固定字段生成，不收集原始报错、本地路径、设备标识、账号、密钥、正文或网络请求。点击「保存报告」后写入新的 TXT 文件，不自动发送，不覆盖已有文件。

## Readers plugged in

A reader plugged into the computer is a library of its own: it is listed
in the library switcher, below the recent libraries, and choosing it shows
its books on the same shelf and list as the library's, with their own
search, sort and format filter. The library stays open behind it, to send
books from and to tell which of the reader's books it has.

Calibreno supports Kindles that connect as a USB mass-storage drive on
Linux, macOS and Windows. Windows also supports MTP Kindles through WPD.
MTP starts read-only and has an opt-in transfer mode for this connection.
The general write and eject actions below apply to mounted drives.

## What the user can do

- **See the reader's books**, with the covers calibre keeps for them, the
  free space in the switcher, and in each book's detail whether the
  library has it (by calibre uuid, else by title and first author, as
  calibre matches).
- **Send books** from the library's book menu (Transfer → Kindle), each in
  the first format the reader takes of those the book has (AZW3, MOBI,
  AZW, …; EPUB, FB2, CBZ and DJVU too on a Kindle with KOReader). Files can
  also be dropped on the reader's page.
- **Convert while sending to Kindle** on Windows x64. When the connected
  Kindle takes AZW3 and the library book has an EPUB but no format the
  device takes, Calibreno generates a temporary AZW3 and sends it. The
  first conversion downloads and verifies Epub3-Kindle 0.5.2. Later
  conversions can use the cached component offline. The library retains
  the original EPUB, and the temporary files are removed after the transfer.
- **Remove books** from the reader (book menu, detail, Delete key), after
  asking, with the notes and reading position the reader keeps for them.
  From the library's book menu, Remove from Kindle removes the copies of
  the books chosen.
- **Add the reader's books to the library**, with the metadata the reader
  has of them.
- **Eject** the reader from the toolbar (udisks on Linux, diskutil on
  macOS; on Windows, the system's Safely Remove Hardware).
- **Open a reader that isn't mounted** (Linux): a Kindle plugged in whose
  drive the desktop didn't mount is listed in the switcher as "Not
  mounted"; choosing it mounts it with udisks, as the file manager does,
  without a password on a desktop session, and shows its library. One
  that was ejected and stays plugged in is listed the same way; it is
  never mounted unless chosen.

## calibre compatibility

The reader's library is kept exactly as calibre keeps it, so a reader
goes from calibre to Calibreno and back with its library:

- `metadata.calibre`, at the reader's root, is calibre's record of the
  books: Calibreno reads it, adds the books it finds that calibre didn't
  record (reading their metadata and cover from the file), drops those
  whose file is gone, and adds the books it sends, all in calibre's JSON
  (its json_codec: every field it writes, dates in its format, "None" for
  an unknown date, thumbnails as `[width, height, base64]`). Entries are
  rewritten with the fields Calibreno doesn't know as they were.
- `driveinfo.calibre` keeps the reader's id (`device_store_uuid`), which
  Calibreno uses too; it records the connection and the library sending
  (`last_library_uuid`), as calibre does, keeping calibre's other fields.
- Books go where calibre puts them: its device save template
  `{author_sort}/{title} - {authors}` under `documents/`, each part an
  ASCII file name as calibre's `ascii_filename` makes it, shortened as its
  `shorten_components_to` does (tested against paths calibre wrote).
- Removal preserves shared sidecars. Exclusive reading data is backed up
  locally and verified before deleting the book and the backed-up files.
- Sending a MOBI or AZW3 that names itself (EXTH ASIN and cdetype) writes
  its cover to `system/thumbnails/thumbnail_<asin>_<cdetype>_portrait.jpg`
  for the home screen, as calibre does. calibre also writes the ASIN and
  cdetype into files that lack them, so that the Kindle shows their
  covers; Calibreno doesn't modify book files yet.

As in calibre, opening a reader writes these two files: `driveinfo.calibre`
on every connection, `metadata.calibre` when the files changed since it
was written.

## Code

```
internal/device/          the layer: Storage, Source, Driver, Device, Watcher
  volume.go               Storage of a mounted folder (os.Root: never out of it)
  volumes_<os>.go         Source of the mounted USB drives; eject
  watch.go                polls the sources, opens what a driver matches
  usbms/                  calibre's library on a reader that is a storage
                          of files (its USBMS driver): metadata.calibre,
                          driveinfo.calibre, naming, scan, send, delete
  mtp/                    Windows WPD source and read-only file access
  kindle/                 Kindle driver with separate USB and MTP readers
internal/app/devices.go   the readers in the app: page state, send, remove
internal/app/view_devices.go  the page, its sidebar, toolbar, detail, menus
```

Three seams keep the next readers small:

- **A `device.Storage` is how files are reached**, with names relative to
  the reader's root. `device.Volume` is a mounted folder. `usbms` only
  uses the Storage (`LocalPath` is a shortcut, `""` when there is no
  path: files are then read through `Open`), so it runs unchanged on
  another kind of storage.
- **A `device.Source` lists the storages connected.** `device.Volumes`
  lists the mounted USB drives (on Linux with their USB ids from sysfs;
  `USBInfo.Protocol` is `"usbms"`). A `device.PendingSource` also lists
  the readers plugged in that it can't read yet, each with a `Connect`:
  on Linux, the USB partitions in `/sys/class/block` (or a whole disk
  without partitions) that `/proc/self/mounts` doesn't have, mounted with
  `udisksctl mount`. Drivers that are `device.USBMatcher`s recognise them
  by USB ids alone (the Kindle: Lab126's vendor id, as a USB drive), and
  the watcher offers them as `Available`; `Watcher.Connect` mounts one
  and returns it opened. On Windows, MTP discovery runs independently so
  a slow WPD driver does not hold up mounted-drive polling.
- **A `device.Driver` recognises a reader and opens it as a
  `device.Device`**, the interface the app uses.

### Windows MTP implementation

- [WPD bindings](../internal/device/mtp/wpd_windows.go) use a COM apartment on a locked OS thread. The driver requests [GENERIC_READ access](https://learn.microsoft.com/en-us/windows/win32/wpd_sdk/establishing-a-connection) and opens the default resource with [STGM_READ](https://learn.microsoft.com/en-us/windows/desktop/api/portabledeviceapi/nf-portabledeviceapi-iportabledeviceresources-getstream). The ABI definitions follow the [Windows SDK headers](https://github.com/microsoft/win32metadata/tree/main/generation/WinSDK/RecompiledIdlHeaders/um).
- [Source](../internal/device/mtp/source.go) publishes a snapshot per storage. [Storage](../internal/device/mtp/storage.go) rejects traversal, cycles and invalid names, disambiguates duplicate names, and checks each ancestor before streaming. Reassigned IDs require a unique persistent ID under the verified parent. Disconnects invalidate the old storage.
- The [MTP driver](../internal/device/kindle/mtp.go) bypasses usbms.Open and excludes sidecar folders and My Clippings.txt from the book list. General storage mutation methods and eject always return permission errors.
- Only [explicit transfer operations](../internal/device/mtp/write_windows.go) request read/write access. Sending uses [CreateObjectWithPropertiesAndData](https://learn.microsoft.com/en-us/windows/win32/api/portabledeviceapi/nf-portabledeviceapi-iportabledevicecontent-createobjectwithpropertiesanddata), commits the stream and obtains its [object ID](https://learn.microsoft.com/en-us/windows/win32/api/portabledeviceapi/nf-portabledeviceapi-iportabledevicedatastream-getobjectid). [Verification and backup](../internal/device/mtp/transfer.go) precede a nonrecursive [Delete](https://learn.microsoft.com/en-us/windows/win32/api/portabledeviceapi/nf-portabledeviceapi-iportabledevicecontent-delete) of one eligible object. The app re-enumerates after deletion.

### Adding a Kobo

Write `internal/device/kobo`: a Driver matching `.kobo/KoboReader.sqlite`,
opening `usbms.Open` with Kobo's Config (books in the root, its formats,
KEPUB first), plus what Kobo needs beyond calibre's files: its shelves and
reading state are in `KoboReader.sqlite`. Add it to `App.deviceDrivers`.

## Not done yet

- Writing ASIN and cdetype into MOBI/AZW3 files sent, for their covers.
- Collections, writing annotations back to a reader, page numbers (APNX).
- The USB ids of drives on macOS and Windows (they are matched by what
  they hold), and offering readers that aren't mounted there (both mount
  drives by themselves; macOS could offer an ejected one with
  `diskutil mount`).
- The page's screens in the Figma file: they reuse the library's
  components, and need their design pass.
