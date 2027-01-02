# Changelog

Each version's section is the release notes that Calibreno's update window
shows, so write them for readers of the app. `mygo build` needs a
`## <version>` section for the version in `cmd/dalibre/mygo.json`.

## 0.9.0

- 「设置 → 书库」支持创建、校验和恢复本地整库备份。恢复时创建新书库，误选备份文件夹时会提示先恢复。阅读进度和笔记等资料可单独导出。
- 首次启动可以从欢迎页进入恢复流程，空书库可以直接添加文件夹。设置页适配较矮的窗口，并在未启用在线更新时说明手动安装方式。

- 固定版式 EPUB 翻页后会释放旧图片。双页中的一页加载失败时保留原页，关书前会先保存进度。
- 签名更新通道在下载中断后最多自动重试两次。阅读记录备份会检查当天文件能否读完，发现截断会重新备份。
- Full 和 Lite 都支持通过命令行创建、核验和恢复本地整库副本，恢复时不会覆盖原书库。

- 图文 EPUB 可以提前读取相邻章节。连续翻页更快，章节加载失败时保留原页，恢复进度时减少跳到下一章的情况。
- 笔记和书签可按阅读顺序、最新或最早排列。在任一列表点下载图标，可导出当前筛选结果，或将本版书籍的笔记、高亮、划线和书签一起保存为 Markdown。

- 书库体检中可重新关联丢失的文件，修复缺失、损坏或未登记的封面。换封面前自动保留原文件，方便恢复。
- 查重时可为每种缺失格式单独选来源。批量查找资料、预览和写入时可查看进度、暂停并继续。

- 全库查重时可将缺少的格式复制给保留的书。来源书和已有文件都保留，移除重复副本需单独确认。
- 书库多选后可批量补资料、追加标签，逐字段预览、保存和恢复。书库体检能直接选出缺作者或缺封面的书。
- 减少大书库首次显示、连续搜索和快速滚动时的内存分配。修复标签顺序变化导致批量修改被误判为冲突的问题。

- 书库侧栏可以继续阅读、查看最近打开的书和进度。读到末尾时可以手动标记为已读。
- 在可重排电子书中按 Ctrl+F（Mac 用 ⌘F）全文搜索。支持简繁通搜、章节分组、定位高亮和返回原位置。
- 在「设置 → 书库」导出和恢复本地阅读资料，自动保留最近 7 份每日备份。替换书籍文件后，可在「笔记 → 旧版笔记」按原文匹配或手动找回批注。

- 「本书对话 → 提示词」新增全书时间线和核对上轮回答。点选后可以修改草稿，发送时只请求一次。时间线可保存、筛选和离线导出。
- 改善长对话中的更正记忆，减少截短回答时漏掉否定词或日期的情况。原样发送的全书总结、角色提取和读书报告会直接依据本书，减少之前回答的干扰。

- 在「本书对话 → 提示词」中可生成全书阅读报告。人物分析、提取角色与报告保存为笔记后，可按人物档案或全书阅读报告筛选。
- 笔记按章节归组，可查看同一处原文的标记、想法和已存回答。多条笔记导出为分章节的 Markdown，保留你的改写和关联条目。完整版与 Lite 均支持离线整理。

- 六个阅读提示词已更新。本书对话中直接发送「总结本章」「分析本章伏笔」「标注章节」只使用当前章节，减少后文干扰。点「提示词 → 简短一点」并原样发送，只精简上一轮回答。改写提示词后按整书问题处理。
- 连续追问优先参考你最近的更正。上下卷有同名章节时，快捷提问会带上卷名，无法区分时可手填章名。
- 「本书对话」的短引在本机找到唯一出处后会显示蓝色编号。点编号可跳到原文并短暂高亮，再从顶部返回。存成笔记后，完整版和 Lite 都能离线查回原文。
- 两版都可以拖动正文旁的竖线调整侧栏宽度，双击恢复默认宽度。阅读器会记住上次的设置。
- 模型配置窗口沿用阅读器的标题栏配色，拖动标题区可移动窗口。切换和测试模型时，书库可以保持最小化。
- 圆形上箭头用于发送，回答过程中可在原位停止。等待时间显示在问题下方，出现正文后自动隐藏。
- 阅读侧栏改为「本书对话」「普通对话」「笔记」「书签」。回答下方提供笔记、复制和重新提问图标。从「思考」可以开关思考或调整强度。
- 总结会结合具体细节解释书中的观点和转折，减少直接引用。历史按日期分组，每条仅显示标题。
- 完整版使用 DeepSeek Flash 时，确认上传后可长期复用同一份文件。再次进入时恢复最近保存的问答，点「更多」可以删除云端文件。旧版临时上传需重新授权一次。
- 长对话可保留较早的讨论要点。对明确引文追问时会尝试只发送附近段落，点「简短一点」精简上轮阅读回答时免发原文。
- 打开较大的 EPUB 时，阅读器按需加载章节和资源，降低开书时的内存占用。
- 修复调整字号后旧章节插图未及时释放的问题。下一章读取失败时，保留当前章节供重试。
- AI 助手发现分段摘要已超出合并上限时，会提前停止，避免继续消耗请求额度。
- WebDAV 会识别无法可靠检测进度冲突的服务器。通过 USB 磁盘传书时，文件写入不完整会保留设备上的原书。
- 两版选文后都可以先选「高亮」或「划线」，再点颜色保存。两种样式分别记住上次的颜色。笔记支持分章折叠、筛选和导出 Markdown。书签可搜索并跳回原文。
- Windows 新增 Lite 预览版，保留书库、阅读、笔记、WebDAV 和直接传书，省去内置 AI 与通用转换环境。两版共用阅读资料，切换前请退出程序并备份个人资料。
- 快捷模板只填入提示词，语言、字数和问题都能直接改。选文后点「问 AI」可翻译、解释或直接提问。原有的选段模式支持「追问已读片段」和「联系本章」。
- 移除发送前预览。按 Enter 发送，Shift+Enter 换行。全书抽样、长章分段等仍先确认范围和请求数。是否保存对话可在「更多」里设置。
- 长章总结会在合并前核对分段摘录。全书抽样会兼顾短章。用「人物分析」或「提取角色」时，在提示词末尾写「人物：陆青、小满」，就能在已读范围内查找这些称呼。
- AI 回答可按引用编号回到原文，也可单独存为笔记。删除对话后笔记仍在，切换到 Lite 也能阅读和编辑。
- 修复首次打开书籍时可能过早超时、同时保存 AI 记忆发生冲突，以及后台检查更新重复弹窗的问题。

## 0.8.8

- 「获取书籍」切换搜索词或书目后会收起旧详情。添加前再次核对当前结果和下载格式。关闭书目搜索后，可直接进入书目设置重新开启。
- 本地书籍编辑快捷键和 WebDAV 选书备份只作用于当前书库页面。备份前显示书库路径、所选书籍数量及各书格式。
- 设置中的「AI 服务」统一管理阅读助手和 PDF 识别。两者可共用地址和密钥，分别选择模型。编辑阅读连接时先测试，保存成功后才替换原配置。切换设置分类会保留地址和模型草稿。
- 单段选文或当前页的普通提问可直接发送，Shift+Enter 换行，Ctrl+Enter 预览。涉及章节、检索结果、变量、编辑过的引用、历史或重试时先核对后发送。修改连接后需重新预览。
- 「MCP 与记忆」统一设置入口，授权仍分开管理。书库体检可以直接打开本次扫描发现的完全重复文件。
- 修复 OPDS 书目搜索快捷键，按系统显示欢迎页、菜单和设置中的快捷键。

## 0.8.7

- 修复进度同步后阅读器可能无法继续翻页和保存进度的问题。断开阅读服务时若配置保存失败，保留原有认证信息。
- 备份和摘录窗口打开时，书库快捷键不会干扰当前操作。
- Kindle 重新连接后，菜单和拖放传书都按当前连接的权限执行，避免向只读设备发起传书。
- Windows 可浏览无盘符 Kindle 并复制书籍到本地。支持写入的设备可为本次连接开启传书。新书会回读校验，确认移除前会保存本地副本。
- 「设置 → 运行诊断」可以检查书库权限、转换和 OCR 组件、阅读器、设备连接和凭据库。联网测试单独启动，报告可在保存前预览。
- Kindle 设置可从设备或本地文件预览中英文摘录，按需去重归档、关联书籍并在本地编辑。重导保留修改，可恢复原文，或按书导出原始 TXT 和含修改的 Markdown。
- 阅读器新增 AI 阅读助手。可读取选文或章节，预览实际发送的文字，再向自己配置的模型提问。默认关闭。
- 阅读器新增 WebDAV 手动进度同步。出现冲突时显示两端位置，确认前可暂缓处理。仅同步当前书籍的进度信息，默认关闭。
- WebDAV 新增选书备份和恢复。可按格式选择书籍，连同封面和书目一起备份。默认开启客户端加密，请单独保存恢复密钥。恢复前可以查看差异，跳过已有书籍、补缺失格式或另存副本。
- 新增可单独安装的「中文拼音注音」插件。支持离线处理简繁体 EPUB，预览指定章节的读音、仅标注生僻字或移除插件生成的拼音。
- 桌面端新增书库回收站，手动移除的整书、单格式和全库查重移除的副本可以恢复。支持按批次撤销和永久清空确认。
- 全库查重支持按组保留副本，执行前复核文件内容。移除最后一个格式也会保留书目。
- 传送设置中的 Kindle 支持查看本地备份、预览并恢复缺失的阅读记录文件，保留设备已有文件。
- 书库搜索支持书名、作者和系列的拼音及首字母，可与原文和格式组合搜索。
- 从 USB 磁盘模式的 Kindle 删书时保留同名格式共用的阅读记录。清理独占关联文件前先在本机备份并校验，失败时保留原书。

## 0.8.6

- 「书籍状态」新增「弃读」，支持在书库中设置和筛选，也可在 OPDS 共享目录中浏览。

## 0.8.5

- Windows 和 macOS 使用同一版本号发布。macOS 通用安装包支持 Apple Silicon 和 Intel。
- 新增「任务记录」，统一查看传送、OPDS 入库、格式转换和导入批次。处理到一半退出时，可以重新打开应用核对任务结果。
- 新增只读书库体检。批量修改元数据、封面或替换格式后，可以按项预览并恢复已保存的快照。快照目录可在书库设置中选择。
- OPDS 补齐中文目录，支持按书籍类型、阅读状态及格式浏览，也可在网格、封面和列表之间切换。
- 设置新增「AI 记忆」管理入口。MCP 增加豆包工作、千问办公、千问和 WorkBuddy 的配置说明。
- 修复 macOS 内置阅读器打开 EPUB、AZW3 等书籍时可能一直停留在加载状态的问题。
- 微信读书支持官网扫码登录后直接发送 EPUB，记录导入结果，并在结果待核对时提示检查书架。
- 复制书籍链接时使用 `calibreno://`，已有的 `dalibre://` 链接仍可打开。

## 0.8.3

- 已绑定豆瓣书页的书籍，可以从详情栏的书名下方直接打开对应页面。
- 支持「豆瓣书目链接」插件，可手动绑定豆瓣书页，或按 ISBN 查找并确认对应版本。

## 0.8.2

- 支持自研「日文假名标注」插件。可离线为日文 EPUB 添加三种范围的平假名注音，保留书中已有的读音和原始 EPUB。
- 修复插件改写书籍格式后，点击「撤销」时临时文件可能提前清理的问题。

## 0.8.1

- 桌面应用名称更新为 Calibreno，并补齐简体中文界面、插件入口和常用提示。
- 更新应用图标和侧栏标志。
- 新增「待整理」与批次结果。导入后可以复核重复项、批量补资料，并在重新打开应用后继续处理。
- 批量元数据支持 NeoDB 查询、字段预览和失败项单独重试。
- 新增只读「全库查重」，按格式和文件内容找出完全相同的文件。
- Windows x64 新增桌面格式转换，支持 Kindle 格式、EPUB 横竖排和 PDF 逐页 OCR。
- 支持 BOOXDrop 局域网传书和微信读书网页辅助导入，USB Kindle 可以在发送时按需转换 EPUB。
- Kindle、微信读书、BOOX 和 KOReader 的传书配置统一移至「传送设置」，书籍菜单新增「传输」子菜单。
- MCP 设置新增 TRAE、TraeWork、Qoder、QoderWork、Kimi Code、Qwen Code、CodeBuddy 和 Cherry Studio 的可复制配置。
- 移除内置古登堡书源和下载书籍的插件支持。旧书源插件停止运行，已导入的书籍继续可用。
- 在「设置 → OPDS」添加目录后，可从书库侧栏浏览和导入选中的书。添加可搜索的目录后会显示「获取书籍」，连接失败时可重试。
- 插件市场改用 Calibreno 的发布目录，首推「在网上搜书」，并显示插件来源。精选目录可由发布清单维护。

## 0.8.0

- Settings › Library can keep the original characters of titles and
  authors in the names of books' folders and files: turn on Keep
  original characters in file names, and books you add or rename are
  stored as “刘慈欣/三体” rather than “Liu Ci Xin/San Ti”, so your
  system's search finds them by name. calibre still renames a book back
  to ASCII when you edit it there.

## 0.7.0

- Right-click the list's header to show, hide and rearrange its columns:
  Publisher, Tags, Language, Published and Modified are new, and Reset
  columns brings back the defaults. Dalibre keeps your columns, their
  order and widths across launches.
- Scrolling through a large library uses far less memory: covers that
  are no longer on screen are let go and load again when they show.
- Dalibre speaks Brazilian Portuguese.
- Plugin forms can offer a searchable list to choose from, and plugin
  actions can open several pages at once, as the Search the Internet
  plugin's site picker does.
- Plugins sourced from the Marketplace update from it again, where some
  failed with "the package has no plugin.json at its root".
- A plugin no longer asks again for permissions you already gave it to
  open pages or fetch covers.
- Plugin actions can write Word Wise files to a Kindle plugged in as a
  USB drive: the plugin says what it wants to read or write, and Dalibre
  reaches only the `.sdr` folder beside a book on it and its Word Wise
  dictionaries. That folder also holds your highlights, notes and
  reading position, so the permission's warning names them.

## 0.6.3

- On macOS, a library on a network drive mounted in Finder (SMB or AFP)
  opens, where Dalibre used to quit.
- A book sent to a reader over Wireless shows its cover on the reader
  while it arrives.

## 0.6.2

- Dalibre no longer quits before its window shows when calibre's last
  library is on a network drive (SMB or AFP): the welcome screen offers
  it without opening it, so it shows no book count until you open it.
- Export to folder, in a book's menu and for a selection, copies books'
  files to a folder you choose, named from their details with a calibre
  save template, with their covers and OPF if you like.
- Email books to a Kindle's Send to Kindle address: add your Kindles and
  the account to send from in Settings › Email, then choose Email to
  from a book's menu or a selection.

## 0.6.1

- A Kindle plugged in as a USB drive (the ones before 2024) is a library
  of its own, below the recent libraries: browse, search and sort its
  books, send books to it, and remove them, in the library calibre keeps
  on it.
- Your library's books that are on a reader plugged in wear its name in
  the shelf and the list, and a book's details send it to the reader or
  remove it from there.
- A Kindle whose drive isn't mounted shows as Not mounted: choosing it
  mounts it and opens its library.
- A plugin that doesn't load offers the update that may fix it.
- dalibre-plugin downloads a book once, even when the plugin fetches it
  with a program such as pandoc.

## 0.6.0

- Open, in a book's details, opens it in the editor or in your system's
  app for its format.
- Plugins can use programs such as pandoc: Dalibre downloads them for
  you, or uses the ones Homebrew, winget or Scoop installed.
- Install from GitHub shows a plugin's README.
- Plugins go through the proxy set in your system's settings.
- The editor shows a book's images on Windows.

## 0.5.1

- Edit book opens AZW3 books, to read in Glance or to edit, and saves
  them back as AZW3.

## 0.5.0

- Plugin authors can install dalibre-plugin, the tool that makes and
  checks plugins, from npm: `npm install -g dalibre-plugin`.
- Chinese Text Conversion converts all of a book's text, not just its
  title, authors and contents, in books that write it as HTML entities.

## 0.4.0

- Plugins have their own window, from the toolbar's Plugins button, with
  a Marketplace of calibre's most used plugins and the community's.
- Plugin actions run on the books you choose or the whole library, from
  the book menu or the sidebar's Tools.
- Removing books works in libraries made before calibre 8.

## 0.3.0

- File type plugins work on books' files, as calibre's do: when books are
  added, or from a book's menu.
- AI agents can write, try and install plugins over MCP.
- Plugins use standard APIs (fetch, timers, node:fs) and can be written in
  TypeScript; dalibre.fetch and dalibre.log are removed.
- Plugin secrets such as API keys need to be entered again.
- Dalibre checks for updates every hour.

## 0.2.2

- Edit an EPUB, KEPUB or TXT book's text: choose Edit book from a book's
  menu, or Edit on one of its formats.
- Fetch metadata finds books on Google Books.
- Choose Light or Dark in Settings › General, or follow the system.

## 0.2.1

- Send books to KOReader over Wi‑Fi: turn on Wireless devices in the
  Sharing button, then choose Calibre › Connect in KOReader.
- On macOS, closing the window keeps Dalibre running; click its Dock icon
  to bring it back.

## 0.2.0

- Let AI agents such as Claude Code, Claude Desktop and Cursor use your
  library over MCP: turn it on from the MCP button in the toolbar.
- Sharing over OPDS moves to its own button in the toolbar.

## 0.1.1

- Report a bug or request a feature from Feedback in the sidebar.

## 0.1.0

- The first release of Dalibre: browse, search and edit your calibre
  library, and get new books from Project Gutenberg and plugins.
