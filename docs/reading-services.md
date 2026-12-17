# AI 阅读助手与 WebDAV 实施说明

关联[版本计划](reading-roadmap.md)。两项功能均默认关闭，互不依赖。书籍打开、导入、搜索和翻页始终可离线使用。只有启用相应服务并执行对应操作后才可联网。网络操作不得占用 UI 线程。

## 预览版使用方法

这两项服务独立配置。使用本轮构建的 Windows x64 预览版，保留可执行文件旁的资源目录。请先用书库副本验证。预览版沿用 0.8.2 的版本标识，正式安装包尚未更新。

### AI 选文和章节摘要

1. 打开「设置 → AI 阅读助手」。填写兼容 OpenAI 的服务根地址、模型和所需的 API 密钥。根地址例如 `https://example.org/v1`，程序会追加 `models` 或 `chat/completions`。只有使用本机模型时才勾选允许回环服务。
2. 选择「测试连接」。本步骤只查模型列表，模型名需要与列表中的 ID 一致。测试通过后选择「启用」。只提供聊天接口、没有模型列表的服务暂不兼容。
3. 在内置阅读器中打开 EPUB、MOBI 或 AZW3，点击星光图标。先选中文字再点「读取选文」，或点「读取本章」读取当前正文分节。纯图片书页不能提取文字。遇到多个片段时用左右箭头切换，每个片段最多 8,000 字。摘要仅覆盖当前片段。
4. 编辑待发送原文，选择解释、提问或摘要。问题最多 2,000 字。点「发送前预览」核对服务、模型、问题和片段，再点「确认发送」。确认后服务商会收到所选文字，可能按其规则计费。点「停止」可终止后续接收，已经发出的文字无法撤回。
5. 回答可以复制、重新提问或定位到原片段。未知编号无法跳转。新提问仍要预览。切换工具、关闭侧栏或关窗会结束当前请求并清除当前面板内容，不写入书目。

### 当前书籍的 WebDAV 阅读位置

1. 打开「设置 → WebDAV 同步」。填写可写的服务器目录、用户名、应用密码和自定的同步空间名。两台设备使用相同目录和空间名。两端书目 UUID、格式、文件 SHA-256 必须一致。重新转换、编辑或注音后的文件有独立的进度。
2. 「测试连接」在目标下建立或验证 `calibreno/v1/`，用随机测试文件检查写入、回读、移动和删除。目录会保留，遇到网络中断时可能留下测试文件。服务器需要支持强 ETag 和条件写入。通过后点「启用」。
3. 在阅读器中点击同步图标，选择「同步阅读位置」。第一台设备可先翻页以保存本机位置，再手动同步。第二台打开同一版本后点同步。只在本机变化时上传，云端变化时等待确认后跳转。两端都变或首次配对位置不同时，可以选「保留本机」「使用云端」或「稍后处理」。若比较后又翻页或远端更新，请重新比较。
4. 远端记录含书籍标识摘要、格式、文件指纹、设备随机 ID、版本、定位、百分比和更新时间。服务器可以读取这些信息。同步位置不会上传书籍或笔记。没有定时同步或跨书库自动配对。上一次被替换的位置保存在本机数据库，暂未提供单独的恢复入口。

默认仅本次会话启用。勾选「使用系统凭据库记住此连接」后，非敏感配置写入设置文件，凭据由系统保管。凭据库不可用时可取消勾选。要更换地址、账号或模型，请先「断开并清除凭据」，再重新配置。断开不会删除远端进度。

### 书籍快照备份与恢复

1. 连接 WebDAV 后，在书库单选或多选书籍，右键选择「备份选中书籍」。也可以从「设置 → WebDAV 同步」打开。核对目标目录、账号和空间，逐本勾选格式。取消某本书的所有格式会排除这本书。底部显示书籍数、文件数和原始大小，包含已登记的封面及生成的 OPF。
2. 默认勾选「上传前加密」。首次点「生成密钥」「复制密钥」，将密钥放进自己的密码管理器并确认已经保存。密钥不会随连接配置保存，剪贴板由系统管理。下次粘贴同一把密钥可复用相同分块。换密钥后，旧快照仍需要旧密钥。遗失密钥无法找回。取消加密会允许服务器读取书籍、封面和书目。
3. 点「开始备份」。上传中断后，重新选择相同书籍、空间和密钥再试。已存在的分块仍要下载校验，只有缺失的分块需要上传。校验失败会停止发布。若在最后写入时断网，先检查恢复列表，确认是否已发布。
4. 在另一台电脑打开空书库或书库副本，连接同一目录和空间，点「从 WebDAV 恢复」。按本地时间选择快照，加密快照需粘贴密钥。点「预览恢复」检查书名、作者、格式、缺失项和内容不同的文件。
5. 新书默认新增并保留原 UUID。已有书默认跳过。匹配唯一时可只补缺失格式，保留原文件、封面和书目。另存一本会生成新 UUID。多本疑似匹配时不能自动补格式。最后点「开始恢复」，在「待整理」查看导入记录。预览期间本地书目有变动时请重新预览。

快照仅包含选中书籍的受支持格式、封面、OPF 和可编辑书目字段。不会遍历整个目录或上传实时 `metadata.db`、凭据、AI 对话、独立笔记、设备备份和回收站。书籍文件本身包含的批注会随原文件保留。进度同步与书籍备份各自独立。删除本地书籍不会清理远端历史。

## 当前实现与验证

2026-12-17 已接入[连接设置](../internal/app/view_reading_services.go)、[阅读器侧栏](../internal/app/view_reader_tools.go)、[本机选文](../internal/readerengine/assets/reader-passage.js)和[异步任务](../internal/app/reader_tools.go)。下文还列出了后续发布目标，当前可用范围以上述预览版为准。

| 代码 | 已验证的行为 | 接入时还需要做的事 |
| --- | --- | --- |
| [readingservice](../internal/readingservice/endpoint.go) | 规范化服务根地址，按服务、端点和账号生成凭据索引。默认要求 HTTPS，显式选用本机时允许回环 HTTP。禁止重定向。限制路径段、请求时长和响应大小，错误中不返回请求路径或服务器正文。 | 设置与凭据隔离已接入，仍需在真实系统凭据库验证跨重启恢复。 |
| [readingai](../internal/readingai/client.go) | 按[模型列表](https://platform.openai.com/docs/api-reference/models/list)检查模型，按[聊天接口](https://platform.openai.com/docs/api-reference/chat/create)处理整段和流式回答。发送内容限制为模式、问题、编号和片段正文及所需模型参数。引用仅在本机按编号查找。 | 仍需在实际 WebView 和服务上验证跨页选文、长章节、中文输入法和定位。 |
| [webdav](../internal/webdav/client.go) | 依据 [WebDAV](https://www.rfc-editor.org/rfc/rfc4918.html) 和 [HTTP 条件请求](https://www.rfc-editor.org/rfc/rfc9110.html#section-13)实现目录验证、临时对象回读及条件写探测。无强 ETag 或服务器忽略写入条件时禁止更新。 | 设置页明确说明连接测试会创建 calibreno/v1/ 目录并尝试删除测试对象。测试成功后仍需用户选择启用。 |
| [bookbackup](../internal/bookbackup) 与 [恢复对话框](../internal/app/view_cloud_backup.go) | 选书计划、密钥、不可变分块、快照索引、只读差异比较及分批恢复。 | 复用现有设置、书库菜单和待整理记录。已通过临时书库与本机 WsgiDAV 互通验证。 |
| [readingsync](../internal/readingsync/sync.go) | 配对空间、书籍 UUID、格式和文件指纹共同决定对象名。Inspect 比较共同版本与两端位置。Publish 只接受无冲突的本机更新，写前复核位置，412 时重新比较，写后回读。 | 单书确认已接入。跨库指纹配对与多书冲突队列待开发。 |
| [readingstate](../internal/readingstate/sync.go) 与 [Pair.Sync](../internal/readingsync/pair.go) | 首次配对时才建同步表，按账号和书籍隔离。保存待上传状态、修订号、共同版本、ETag 与上次被替换的位置。写回时在同一事务内复核修订号。 | 已接入手动比较和 Resolve 二次校验。后续提供恢复入口。 |

在仓库根目录执行下列检查。测试只使用回环 HTTP、内存对象、合成选文和临时数据库。两个设备身份分别使用不同的书目 ID、路径和 SQLite 阅读记录库。已验证关闭重开、断线重试、读者回翻、并发写入、被替换位置保留与等待确认。[事务测试](../internal/readingstate/sync_test.go)另行验证数据库拒绝提交时完整回滚和账号之间的版本隔离。尚未在两台真实电脑及实际服务器上联调。

```powershell
go test -count=1 ./internal/readingservice ./internal/readingai ./internal/webdav ./internal/readingsync ./internal/readingstate ./internal/bookbackup ./internal/batch ./internal/calibre
go vet ./internal/readingservice ./internal/readingai ./internal/webdav ./internal/readingsync ./internal/readingstate ./internal/bookbackup ./internal/batch ./internal/calibre ./internal/app
go test -count=1 ./internal/app -run 'TestReading(AssistantFlow|ServiceCancellation|DavFlow)|TestCloudBackupFlow'
uv run --isolated --with wsgidav==4.4.1 --python 3.12 python internal/bookbackup/testdata/local_dav.py
node --experimental-default-type=module --test internal/readerengine/reader-passage.test.mjs internal/readerengine/reader-wheel.test.mjs
```

已覆盖中文按字节分片、流中断、取消后停止回调、未知引用、提问和选文字数边界、错误凭据、限流、空间不足、回读损坏、错误目录、弱 ETag、条件写失效、首次配对、同名异版、回读、并发写入和未知记录版本。两端进度不同时不按时间或最大百分比决定胜者。

## 设计索引

按本轮约定复用现有 UI，沿用 920 宽的设置框和阅读器工具栏。336 宽的工具侧栏与目录互斥，退出后恢复目录显示偏好。已查看 MyGo 测试生成的浅色 AI 设置与预览、深色 WebDAV 设置及冲突截图，覆盖 125% 缩放。测试使用模拟书页桥接和本机 HTTP 服务，未连接真实账号。Figma 节点保留用于后续复核。

| 入口 | Figma 关键状态 | 落点 |
| --- | --- | --- |
| 设置 → AI 阅读助手 | [未连接](https://www.figma.com/design/0trjwCnFvsrLybQSvRATvd/calibreno?node-id=21-544) | view_settings.go 与独立设置面板 |
| 阅读器工具栏 → AI 阅读助手 | [选文、回答、定位](https://www.figma.com/design/0trjwCnFvsrLybQSvRATvd/calibreno?node-id=22-579) | view_reader.go、reader.go |
| 设置 → WebDAV 同步 | [已连接、备份入口](https://www.figma.com/design/0trjwCnFvsrLybQSvRATvd/calibreno?node-id=21-594) | view_settings.go 与独立同步面板 |
| 查看差异 | [两个阅读位置冲突](https://www.figma.com/design/0trjwCnFvsrLybQSvRATvd/calibreno?node-id=22-553) | 冲突队列，每次处理一本 |
| 书库 → 回收站 | [整书与格式恢复](https://www.figma.com/design/0trjwCnFvsrLybQSvRATvd/calibreno?node-id=22-626) | 书库操作历史 |
| 传送设置 → Kindle | [阅读记录备份](https://www.figma.com/design/0trjwCnFvsrLybQSvRATvd/calibreno?node-id=22-659) | 设备恢复 |
| 设置 → 诊断 | [分项检查](https://www.figma.com/design/0trjwCnFvsrLybQSvRATvd/calibreno?node-id=22-686) | 本机检查与手动网络测试 |

补充流程见[发送前预览](https://www.figma.com/design/0trjwCnFvsrLybQSvRATvd/calibreno?node-id=25-582)、[WebDAV 首次连接](https://www.figma.com/design/0trjwCnFvsrLybQSvRATvd/calibreno?node-id=25-602)、[连接失败](https://www.figma.com/design/0trjwCnFvsrLybQSvRATvd/calibreno?node-id=25-652)、[恢复阅读记录](https://www.figma.com/design/0trjwCnFvsrLybQSvRATvd/calibreno?node-id=25-667)和[恢复书籍备份](https://www.figma.com/design/0trjwCnFvsrLybQSvRATvd/calibreno?node-id=25-685)。

这些画板定义主要状态。当前先复用桌面 UI 继续开发，后续在同一 Figma 文件补齐未覆盖的分支，再按 [UI 验收要求](reading-roadmap.md#界面开发与发布)比对。不得在其他地方制作界面原型。

## 公共约定

- 非敏感配置进入 internal/settings，新增配置缺省值均为禁用。复用 internal/app 中的 secretStore。按服务、规范化端点、账号隔离凭据，变更服务器不得沿用旧密钥。系统凭据不可用时支持仅本次会话使用。断开后停止后台任务，提供清除凭据操作。
- 远程地址要求 HTTPS，允许明确选择本机回环服务。拒绝嵌入账号、查询串、片段与跨来源重定向。请求设置超时、取消和大小限制。错误按验证失败、权限、空间不足、超时、限流和数据损坏分类，界面不直接显示远端返回的 HTML。
- 密钥、正文、问题、答案、书名、完整路径和 Authorization 均不进入日志、诊断包或崩溃报告。无真实凭据的自动化测试只访问本机模拟服务。停用功能不删除本地书籍或远端备份。

## AI 阅读助手

**用户路径**　在设置里填写兼容 OpenAI 的服务根地址、密钥与模型。测试连接只探测服务，不上传书籍，不自动发起计费问答。验证失败可修改后重试。阅读器中选中文字，打开助手，选择解释、提问或本章摘要。预览目标域名、模型、问题和实际发送段落，可取消或删减。确认后显示生成状态，支持停止、复制、重新提问和定位原文。

**实施分解**

1. 在 [readerhost.Session](../internal/readerhost/host.go) 与阅读器桥接层获取当前选择与章节定位。只接收当前页面和当前会话的请求。首期覆盖可提取文字的 EPUB、MOBI 和 AZW3。无选文时可选择本章。无法抽取或无文字时说明原因，禁止自动上传原文件。
2. 新建 internal/readingai，定义片段（本地编号、章节名、定位、纯文本）、请求（模式、问题、片段）和事件（增量、引用、完成、错误）。本地维护编号到定位的映射。发送纯文本、必要的片段编号和问题。首期限制问题 2,000 字、原文合计 8,000 字，超限先拆段供用户确认。章节摘要标明覆盖范围。全书问答后续增加本地分段检索，引用须可定位。
3. 由 Go 客户端调用配置服务的 chat/completions，支持流式与普通响应。密钥不进 WebView。将书中文字视作资料，模型无文件、网络、MCP 或插件调用权限。输出按普通文本展示，仅已知编号可定位，未知引用标为无有效出处。
4. 每次请求绑定书籍指纹与会话 ID。切书、关闭或停止后取消请求并丢弃迟到事件。会话默认仅内存保存，重试前再次预览。服务不可用保持正文和阅读位置。首期不写书目、不生成永久笔记。

**验收**　模拟模型校验请求只含确认的字符范围。用含有诱导指令的书页验证无法调工具。覆盖中文分片流、流中断、无效引用、401、429、5xx、取消后迟到响应、密钥变更和关窗。手动核对原文定位、长选文、空选文、窄窗口和键盘焦点。未启用时监测到的模型请求数必须为零。

## WebDAV

**第一阶段同步阅读位置**　设置服务器目录、用户名与应用密码。仅操作用户选定目录下的 calibreno/v1/。测试连接使用随机临时对象验证目录、上传、回读、移动、条件写及删除，结束只清理本次测试对象。测试成功后用户明确启用，默认手动。后续可单独开启启动与定时同步。关闭窗口不得等待无限重试。

1. internal/webdav 负责目录和对象操作。按路径段编码中文、空格与特殊字符，拒绝越界路径、非目标目录的 href 和跨域跳转。分开测试 PROPFIND、MKCOL、GET、PUT、MOVE、DELETE。已有目录要验证可读。当前预览版要求强 ETag、条件写入和 MOVE，探测不通过时不能启用此连接。
2. internal/readingsync 管理同步记录。用用户配对的书库空间、书籍 UUID、格式和 [readerhost](../internal/readerhost/host.go) 计算的文件 SHA-256 识别同一版本。不同书库可经用户确认按相同文件指纹配对。数字 BookID 和绝对路径仅本机使用。不同指纹保留各自进度，不按同名合并。
3. 在 [readingstate](../internal/readingstate/store.go) 增加独立同步表，保存本地修订、最近共同版本、远端 ETag、待上传记录和冲突前位置。远端记录含 schema、来源设备随机 ID、修订、父版本、格式、指纹、locator、fraction 和 UTC 时间。校验版本、长度和进度范围后才可应用。时间仅展示，不能用最大百分比或时间决定胜者。
4. 每次同步先取远端当前记录，比较共同版本。仅本地改变则上传，仅远端改变则在本地事务中更新。双方值相同直接合并。双方都变且不同或首次配对两端均有进度则进入冲突队列。用户可选本机、云端或稍后，保留被替换值。打开中的书先提示再跳转。
5. 不可变对象先上传随机临时名，校验后 MOVE 到新版本路径。可变的当前版本指针使用 If-Match 或首次 If-None-Match 条件 PUT。失败 412 时重读并重新比较，不盲目覆盖。只有发布成功才更新共同版本。掉线保留待办，重试前重新检查本地修订，避免覆盖同步过程中刚保存的进度。

### 书籍备份实现

**选择与校验**　[上传计划](../internal/bookbackup/upload.go)按书库登记的格式和封面读取文件，在库根目录内检查相对路径、符号链接、大小、文件身份和修改时间。OPF 来自当前书目。源书目或文件在操作期间发生变化时终止发布。支持 EPUB、PDF、MOBI、AZW3、TXT 等格式，完整列表见 `File.IsBook`。封面上限 32 MiB，OPF、单份快照清单和空间索引各自上限 1 MiB。单份清单的容量取决于书目长度和分块数。超限时拆成更小的选书批次，索引满时另开空间。

**存储协议 v1**　[存储实现](../internal/bookbackup/repository.go)对空间名取 SHA-256，所有对象位于选定根目录的 `calibreno/v1/` 下。按下表从上到下发布。

| 资源 | 内容与发布规则 |
| --- | --- |
| `block-空间摘要-分块标识` | 每块最多 512 KiB。明文标识为分块 SHA-256，加密标识用独立子密钥对摘要做 HMAC-SHA256。已存在的块必须回读、按需解密并重新计算摘要。 |
| `snapshot-空间摘要-随机ID` | 清单包含版本、空间、快照 ID、时间、加密标志、书目 UUID、可编辑字段、每个文件的格式、长度、整体 SHA-256 和有序分块摘要。分块和清单均先写随机临时名，回读比对后用 [MOVE 和 Overwrite F](https://www.rfc-editor.org/rfc/rfc4918.html#section-9.9) 发布，再校验最终对象。 |
| `backups-空间摘要.json` | 唯一可变资源，包含版本、快照 ID、时间、加密标志和清单存储字节的摘要。首次用 If-None-Match，后续按原强 ETag 做 If-Match。遇到 412 时返回重试提示，保留其他设备已发布的索引。发布后回读确认。 |

**保密边界**　客户端随机生成 32 字节恢复密钥，采用无填充 Base64URL 表示。使用 HMAC-SHA256 按空间和用途分别派生加密及命名密钥。分块和清单使用 Go 标准库的 [AES-256-GCM 随机 nonce 实现](https://pkg.go.dev/crypto/cipher#NewGCMWithRandomNonce)，附加认证数据为最终对象名。密钥不写入设置、批次或远端。服务器能看到索引、时间、对象长度和同空间内的重复块。加密无法阻止服务器删除对象或回退整个索引。未加密快照需信任服务器。中断可能留下未被索引引用的对象，当前不自动回收。

**恢复路径**　[恢复预览](../internal/bookbackup/restore.go)先匹配 UUID，再查 ISBN 或书名和作者。已有格式按实际文件摘要比较。下载只使用程序生成的本地文件名，限制格式、长度、摘要和版本。全部选中内容通过校验后再复核目标书库及冲突选择。通过[待整理写入记录](../internal/batch/operations.go)逐个格式导入，首个格式创建书籍，其余格式追加到同一书目。恢复时从结构化字段重建本地 OPF，因此数字行号、路径和时间戳可以变化。补格式不会替换已有格式。网络校验阶段失败不写书库，导入阶段取消或本地写入失败时已提交的部分保留，重试前应查看待整理记录并重新预览。

**复测记录**　2026-12-17 在 Windows 上使用临时书库对比两种格式的 SHA-256、封面字节、UUID、出版信息和注释。覆盖已有文件变动、只读库、重复恢复、空间隔离、错误密钥、取消、模拟断线、损坏分块、清单版本、越界格式、并发更新和临时上传清理。独立脚本只在回环地址启动 WsgiDAV 4.4.1，使用临时服务目录验证取消后续传、发布第二个快照和新连接恢复第一个快照。真实网络断开、不同服务商、两台实体电脑和大书库性能仍待验收。

**后续双向同步**　书目字段双向合并另建三方比较与明确删除确认。当前支持手动选书备份和恢复。[Kindle 本地归档](devices.md#本地归档与导出)的摘录、编辑稿和书籍关联不进入 WebDAV 或 AI 请求。

**验收**　使用两个临时书库和本地 WebDAV 测试服务。覆盖首次配对、重读前一章、两端离线修改、重复同步、同名异版、不同路径、错误凭据、证书失败、412、507、上传中断、清单损坏、未知 schema、路径越界与只读目录。取回到空白书库，逐文件对比哈希。任何失败都不得损坏本地书库或上一份可读快照。上线前用自建 WebDAV 做一次真实互通和断网重试。
