# Using Calibreno with your agents (MCP)

Calibreno serves the open library to AI agents on your computer over the
[Model Context Protocol](https://modelcontextprotocol.io). An agent can
search your library, retrieve catalog metadata and local file paths,
review duplicates and imports, edit metadata, add books and formats,
convert files, and send books to a configured destination.

How it is built is in [design.md](design.md).
For reusable instructions on classification and metadata review, see the
[metadata review Skill](../../skills/calibreno-metadata-review/SKILL.md).

- [Turn it on](#turn-it-on)
- [Connect an agent](#connect-an-agent)
- [国内客户端](#国内客户端)
- [Examples](#examples)
- [Tools](#tools)
- [Read only](#read-only)
- [See what agents did](#see-what-agents-did)

## Turn it on

Click the **MCP** button in the toolbar (the bot) and turn on the switch,
or open Settings › MCP & memory › MCP. The server listens on `http://127.0.0.1:8765/mcp`
(the port is in Settings › MCP & memory › MCP) and only programs on this computer that
send its token can connect.

## Connect an agent

Open Settings › MCP & memory › MCP › Connect an agent, select your client, and click
**Copy**. The preview masks the token. The copied HTTP setup includes
the current port and token.

**Claude Code**: run it in a terminal.

```sh
claude mcp add --transport http calibreno http://127.0.0.1:8765/mcp --header "Authorization: Bearer <token>"
```

For a local **Claude Desktop** connection, run the `Calibreno mcp`
bridge over stdio. The bridge reads the HTTP token from Calibreno's
settings. Copy the configuration from Settings › MCP & memory › MCP into
`claude_desktop_config.json`, then restart Claude Desktop.

```json
{
  "mcpServers": {
    "calibreno": {
      "command": "/Applications/Calibreno.app/Contents/MacOS/Calibreno",
      "args": ["mcp"]
    }
  }
}
```

When Calibreno is closed or its HTTP MCP service is turned off, the bridge
serves the last library in read-only mode. If a configured listener accepts
the connection but authentication or the MCP handshake fails, the bridge
reports the error to the client.

**Codex** uses TOML. Merge the copied section into `~/.codex/config.toml`
and start a new session. If the file already has a `mcp_servers.calibreno`
section, update that section. [Codex MCP reference](https://developers.openai.com/codex/mcp)

**Cursor**: add it to `~/.cursor/mcp.json`.

```json
{
  "mcpServers": {
    "calibreno": {
      "url": "http://127.0.0.1:8765/mcp",
      "headers": { "Authorization": "Bearer <token>" }
    }
  }
}
```

Existing configurations named `dalibre` still connect. To switch the name
your client shows, replace that entry with the new `calibreno` setup.

**New token** in Settings › MCP & memory › MCP makes a new token at once; agents set up
with the old one need the new setup.

## 国内客户端

在 Calibreno 打开「设置 › MCP 与记忆 › MCP」，启用服务，在「连接 Agent」选择客户端并点击复制。HTTP 预设使用 Streamable HTTP。客户端和 Calibreno 需要运行在同一台电脑，TraeWork 等提供云端和本地选项的应用请选择本地。

| 客户端 | 粘贴或执行配置的位置 |
| --- | --- |
| TRAE 中国版 | 「设置 › MCP › 添加 › 手动添加」。[TRAE 文档](https://docs.trae.cn/ide_add-mcp-servers) |
| TraeWork 桌面版 | 「设置 › MCP › 本地 › 创建 › 手动配置」。[TraeWork 文档](https://docs.trae.cn/work_remote-mcp-server) |
| Qoder | 「连接器 › 添加连接器 › JSON」。Qoder CLI 用户可合并到 `~/.qoder/settings.json`。[Qoder 文档](https://docs.qoder.com/qoder/connectors) · [CLI 文档](https://docs.qoder.com/cli/mcp-reference) |
| QoderWork | 「设置 › 连接器 › 添加 › 从 JSON 导入」。[QoderWork 文档](https://docs.qoder.com/qoderwork/connectors) |
| Kimi Code CLI | 合并到 `~/.kimi-code/mcp.json`，打开新会话后运行 `/mcp`。旧版 Kimi CLI 使用 `~/.kimi/mcp.json`。[Kimi Code 文档](https://www.kimi.com/code/docs/kimi-code-cli/customization/mcp.html) · [旧版 Kimi CLI 文档](https://github.com/MoonshotAI/kimi-cli/blob/main/docs/en/customization/mcp.md) |
| 豆包工作 | 「插件·技能·伙伴 › 插件 › 添加 › 新建自定义连接器」。名称填 `calibreno`，传输类型选 STDIO，运行命令粘贴复制的 Calibreno 可执行文件路径，添加参数 `mcp`。使用「本地电脑」任务。[豆包工作官方帮助](https://www.doubao.com/work/docs/zh-cn/articles/705018132598-plugins) |
| 千问办公 | 「扩展 › 连接器 › 添加 › 粘贴 JSON 配置」，导入并启用 Calibreno。预设采用带认证请求头的 Streamable HTTP。[千问办公连接器文档](https://help.aliyun.com/zh/qwenwork/qw-connectors-1) |
| 千问 | 在千问桌面版切换到「千问 Go!」，打开「连接 › 添加 › 粘贴 JSON 配置」，导入并在「本地电脑」任务中使用。[千问官网](https://www.qianwen.com/) |
| Qwen Code | 合并到 `~/.qwen/settings.json`，重新打开 Qwen Code 后运行 `/mcp`。[Qwen Code 文档](https://qwenlm.github.io/qwen-code-docs/en/users/features/mcp/) |
| CodeBuddy IDE | 「设置 › MCP › 添加 MCP」，将配置合并到打开的 JSON 文件。[CodeBuddy IDE 文档](https://www.codebuddy.cn/docs/ide/User-guide/MCP) · [HTTP 配置示例](https://cloud.tencent.com/document/product/1267/138986) |
| CodeBuddy CLI | 在终端运行复制的命令，配置会加入当前用户的 MCP 服务。[CodeBuddy CLI 文档](https://www.codebuddy.cn/docs/cli/mcp) |
| ZCode | 「设置 › MCP 服务器 › 新建 › JSON」，粘贴到「完整配置」，保存并打开新会话。[ZCode MCP 文档](https://zcode.z.ai/cn/docs/mcp-services) |
| WorkBuddy | 「连接器 › 自定义连接器 › 添加 MCP」，也可合并到 `~/.workbuddy/mcp.json`，然后信任并启用 Calibreno。该预设通过本地 STDIO 启动 Calibreno 的 MCP 桥接。[WorkBuddy MCP 文档](https://www.codebuddy.cn/docs/workbuddy/From-Beginner-to-Expert-Guide/Function-Description/MCP-Guide) |
| Cherry Studio | 「设置 › MCP › MCP 服务器 › 添加 › 从 JSON 导入」，然后给需要的助手启用该服务。[Cherry Studio 文档](https://cherryai.com.cn/docs/zh-cn/advanced-basic/extensions/mcp/) |

如果配置文件已有 `mcpServers`，只把复制配置中的 `calibreno` 项合并进去。连接后可让智能体「在 Calibreno 里查找《三体》，只返回书名和作者」，再到 Calibreno 的 MCP 活动中查看调用。仅需查书时，可以关闭「允许 Agent 编辑、添加和删除书籍」。使用 HTTP 预设时，更换端口或令牌后需要更新客户端配置。

## Examples

Ask in your own words; the agent picks the tools. What it calls is
shown under each.

### Find and read

Call `get_library_context {}` to check the Calibreno version, current
library name and ID, write permission, and the conversion routes available
on this computer. Book IDs refer to the current library. Check
`library_open` before using a book ID, and `allows_changes` before writing.

> What do I have by Ursula K. Le Guin that I haven't rated?

`search_books {"author": "Ursula K. Le Guin"}`, then the books with no
`rating`.

> Which series am I missing books from?

`list_facets {"kind": "series"}`, then `search_books {"series": "…", "sort": "series"}`
for each, comparing `series_index`.

> Summarize the description of The Left Hand of Darkness.

`search_books {"query": "left hand darkness"}`, then `get_book {"id": 12}`,
whose `comments` is the catalog description as plain text. Use the
paths in `files` to open the actual ebook in a reader.

### Tidy up metadata

Use `preview_book_updates` with the same `library_id`, `ids` and `patch`
you intend to pass to `update_books`. The preview returns before and
after values for changed fields and lists per-book failures:

```json
{"library_id": "<library_id>", "ids": [42], "patch": {"add_book_type_ids": ["scienceFiction"], "remove_book_type_ids": ["mystery"]}}
```

Use type IDs returned by `list_book_types`. Removing a type unassigns it
from these books while preserving its definition. Use different IDs for
additions and removals. The preview reflects current book values, so
refresh it if the books change before you apply the approved patch.
> Tag every Liu Cixin book "Chinese SF" and "Hard SF".

Use `search_books {"author": "Liu Cixin"}` to get the book IDs.
Preview the same patch for all of them, using the `library_id` from
`get_library_context` to bind the update to the intended library.

```json
preview_book_updates {"library_id": "<library_id>", "ids": [3, 4, 9], "patch": {"add_tags": ["Chinese SF", "Hard SF"]}}
```

> The tags "sci-fi", "SciFi" and "Science Fiction" are the same; keep
> "Science Fiction".

`list_facets {"kind": "tags"}`, `search_books {"tag": "sci-fi"}` and
`search_books {"tag": "SciFi"}`, then `update_books` with
`"add_tags": ["Science Fiction"], "remove_tags": ["sci-fi", "SciFi"]`.

> Fill in the missing ISBNs and publishers of my recently added books.

`search_books {"recent": true}`, `find_metadata {"id": 21}` for each,
then `update_books` with the values the agent trusts:
`{"publisher": "Tor Books", "identifiers": {"isbn": "9780765382030"}}`.

> Classify the unclassified books in my library.

Call `list_book_types {}` for the library's built-in and custom types and
their IDs. Use `search_books {"uncategorized": true}` to find unclassified
books and `get_book` to read their metadata. Apply the appropriate IDs with
`update_books {"ids": [3, 4], "patch": {"add_book_type_ids": ["fiction", "scienceFiction"]}}`.
The same set of types is added to every book in the request. Existing
book types and regular tags are preserved. An unknown type ID causes the
affected book to fail, and the response lists the failures separately.
To find books already marked with a type, use
`search_books {"book_type_id": "scienceFiction"}`.

> Use this picture as the cover of Piranesi: ~/Downloads/piranesi.jpg

`set_cover {"id": 7, "path": "/Users/me/Downloads/piranesi.jpg"}`, or
`"url"` for an image on the web.

### Convert formats

Calibreno supports native format conversion through MCP, in the desktop
app and with the `convert` command. MCP conversion requires the running
desktop app and permission to change the library. Check
`get_library_context` for `conversion.available` and supported input and
output formats in `conversion.routes`. When unavailable,
`conversion.reason` explains the missing requirement. The first EPUB to
AZW3 conversion can download its converter. [Desktop and CLI setup](../conversion.md)

> Make an EPUB copy of book 42's MOBI file.

1. Call `get_book {"id": 42}` to check the source and target formats.
2. Call `convert_book {"library_id": "<library_id>", "book_id": 42, "from": "MOBI", "to": "EPUB"}`.
3. Poll `get_conversion_job {"job_id": "<job_id>"}` for progress and
   the result. Use `cancel_conversion_job` with that ID to request cancellation.

For PDF → EPUB, add `"pages": [1, 4]` to preview those physical pages.
Supply up to 20 distinct page numbers in ascending order, starting at 1.
Optional PDF settings include `source_layout` (`horizontal` or
`vertical-rtl`), `pdf_language` (`auto`, `zh-Hant` or `ja`), and
`ocr: true` to force recognition. The result lists saved page numbers
in `saved` and pages to check in `reviewPages`. You can read the
recognized text in the book's desktop conversion preview. Close that
dialog after review, then omit `pages` to request the full book as EPUB,
TXT, or Markdown (`MD`). Calibreno reuses usable saved pages for the same
source and recognition settings. Changed recognition settings use a
separate set of saved pages.

A full job adds a new format to the same book and preserves the source.
If the target format exists, use the desktop conversion dialog to export
a separate file.

The current server runs one conversion at a time and remembers up to
64 jobs. Check `state`, `done` and `total` for progress. The final
response contains a `result` on success or an `error` on failure.
After requesting cancellation, poll for the final state.

An agent using an external converter can save its output outside the
library and attach it with `add_format`. Check the target format first
because `add_format` replaces any existing file of that format.

### Add books

> Add every e-book in ~/Downloads/books.

`add_books {"paths": ["/Users/me/Downloads/books"]}`. Books already in
the library are reported, not added again.

> Find Pride and Prejudice in my OPDS catalog and add the EPUB.

First add a searchable catalog in **Settings › OPDS** and make it
available in **Get books**. Call `find_books {"query": "Pride and Prejudice"}`,
which retrieves the first page per configured, searchable catalog.
Pass a result's `source` and `id` to `download_book`, with
`"format": "EPUB"` if offered. The catalog must still be available in
**Get books**. Run the search again if the result has left the server's
cache, such as after a restart. Enable library changes to use these tools.


### Review duplicates and imports

Call `get_library_context` for the current `library_id`. For an exact
file scan, use `scan_duplicate_formats {"library_id": "<library_id>", "format": "EPUB"}`.
Each group contains book IDs with byte-identical files of the same format.
Check other formats and metadata before removing a book. Each call scans
again. Use `next_offset` to page groups, or `limit: 1` and
`next_book_offset` for additional IDs in a large group.

In the running app, use `list_import_batches {"library_id": "<library_id>", "pending_only": true}`
to find batches with waiting items, items needing review or metadata,
or failures. Use `get_import_batch {"library_id": "<library_id>", "batch_id": "<batch_id>", "pending_only": true}`
for item states, matched books and fields to fill.
Both tools support `offset`, `limit` and `pending_only`. They read saved
batch snapshots. Resolve or resume imports in the desktop app.

### Send books

1. Call `list_transfer_targets {}` and select the requested destination's
   current ID. KOReader must be connected. BOOXDrop must have a saved
   address. WeRead uses its Calibreno browser session and accepts EPUB.
2. Call `send_books {"library_id": "<library_id>", "target_id": "<target_id>", "book_ids": [42, 43], "request_id": "send-42-43"}`.
   Omit `format` to use the destination's preferred existing format.
3. Use `get_transfer_status {"job_id": "<job_id>"}` and check each book's
   state. `confirmed` means the destination acknowledged receipt.
   `pending` or `unconfirmed` means you should check the destination
   before sending again. Sign in from Calibreno for `login_required`.
   WeRead skips a repeated file as `duplicate`. Its `previous_state`
   distinguishes a confirmed import from a pending attempt. `failed` and
   `skipped` identify items to review.

Transfer tools require the running app with MCP changes allowed.
When retrying a request, reuse its `request_id` of up to 128 bytes and
the same library, destination, ordered book IDs and format to retrieve
its record while the same server retains it. Job status reflects the
transfer attempt at the time it ran. Check WeRead's desktop transfer
history for later confirmations. The server retains up to 64 transfer
jobs for its current run. Refresh targets when a reader reconnects or
its configuration changes.

### Remove
> Remove the duplicates of Dune, keeping the one with the most formats.

`search_books {"query": "dune"}`, `get_book` for each, then
`remove_books {"ids": [31]}` after verifying which book to keep.
`remove_books` moves the book folders to the Trash or Recycle Bin.
`remove_format` permanently deletes an individual format file.

### Write a plugin

> Write a Calibreno plugin that supplies metadata for a local test book,
> and try it.

The agent reads the [plugin docs](../plugins/README.md), then
`create_plugin {"path": "/Users/me/example-metadata", "id": "io.github.me.examplemetadata"}`.
It applies the example metadata manifest in the plugin guide to
`plugin.json`, exports `identify` in `main.js`, and calls
`add_plugin {"path": "/Users/me/example-metadata"}`. Calibreno prompts
you to approve the requested permissions. The agent can then call
`test_plugin {"id": "io.github.me.examplemetadata", "call": "identify", "book": {"title": "Dune"}}`,
read the result and logs, and use `reload_plugins` after an edit. The
loaded plugin appears in **Edit metadata › Fetch metadata**.

### AI memory

In **Settings › MCP & memory › AI memory**, enable agent access for the open library. The
permission starts off for each library and is checked again when you switch
libraries. When `get_library_context` reports `ai_memory_available: true`,
supply its exact `library_id` to both memory tools.

- `search_ai_memory {"library_id": "<id>", "query": "EPUB", "kind": "preference"}`
  returns confirmed entries. Omit query to list the most recent entries or
  kind to include all three kinds. The default limit is 10 and maximum is 50.
- `propose_ai_memory {"library_id": "<id>", "kind": "rule", "text": "Keep the original when converting to EPUB."}`
  queues a suggestion for review in Settings. Suggest entries when the user
  asks to remember something. A duplicate returns the ID of the existing
  suggestion or confirmed entry.

The kinds are `preference`, `rule`, and `decision`. Confirmed entries provide
user context. Each MCP tool's separate permission still applies. The MCP
activity log omits the arguments and error details of both memory tools.

## Tools

| Tool | What it does | Available in read-only mode |
|---|---|---|
| `get_library_context` | Calibreno version, current library and its ID, write permission, conversion capabilities, and AI memory availability. | ✓ |
| `search_books` | Searches and filters books by query, author, series, tag, publisher, language, format, recent status, type ID or unclassified status. Returns sorted results with type IDs, 50 at a time by default. | ✓ |
| `get_book` | Catalog metadata, including the description and type IDs, plus local file and cover paths. | ✓ |
| `list_facets` | Authors, series, tags, publishers, languages or formats, with how many books have each. | ✓ |
| `list_book_types` | Lists type IDs, names and whether each is custom, including types with no assigned books. | ✓ |

| `preview_book_updates` | Shows the field changes a metadata patch would make to each book. | ✓ |
| `scan_duplicate_formats` | Groups byte-identical files of the same format. | ✓ |
| `list_import_batches` | Lists saved import batches for the open library. Available while the desktop app runs. | ✓ |
| `get_import_batch` | Shows a saved batch's item states, matches and missing metadata. Available while the desktop app runs. | ✓ |
| `search_ai_memory` | Searches confirmed AI memories. Requires the current library's AI memory permission. | ✓ |
| `propose_ai_memory` | Queues an AI memory suggestion for review in Settings. Requires the current library's AI memory permission. | ✓ |
| `update_books` | Patches book metadata and adds or removes type IDs or tags. Optionally supply the expected `library_id`. | |
| `set_cover` | Replaces a book's cover with an image file or URL. | |
| `add_books` | Adds e-book files or scans folders for e-books. Reports detected duplicates separately. | |
| `remove_books` | Moves books to the Trash. | |
| `add_format` | Copies a local file from outside the library. Replaces any existing file of that format. | |
| `remove_format` | Permanently deletes the selected format file and its record. | |
| `find_books` | Searches the first page of each configured, searchable OPDS catalog available in Get books. | |
| `download_book` | Imports a cached `find_books` result from a currently available catalog. | |
| `find_metadata` | Looks a book up with the metadata plugins. | |
| `list_plugins` | The plugins: loaded, off, waiting for you to allow them, or failed and why. | |
| `create_plugin` | Starts a plugin in an empty folder from the template. | |
| `add_plugin` | Adds a plugin from its folder; you are asked to allow what it reaches. | |
| `reload_plugins` | Loads the plugins again after an edit. | |
| `test_plugin` | Calls a supported function of a loaded plugin and returns the result, logs and errors. | |
| `enable_plugin` | Turns a plugin on or off. | |
| `remove_plugin` | Removes a plugin added from a folder; the folder stays. | |
| `list_actions` | Lists what the plugins can do with books and the library: their actions. | |
| `run_action` | Previews an action by default. With `apply: true`, it can modify the library or write to a device the plugin is allowed to use. Supply form values in `answers`. | |
| `convert_book` | Starts a native conversion or PDF page preview for a book in the current library. | |
| `get_conversion_job` | Returns the conversion job's state, progress, result or error. | |
| `cancel_conversion_job` | Requests cancellation of a conversion job. | |

| `list_transfer_targets` | Lists KOReader, BOOXDrop and WeRead destinations with readiness and accepted formats. | |
| `send_books` | Starts a transfer of existing formats to the selected destination. | |
| `get_transfer_status` | Returns recorded progress and per-book outcomes for a transfer. | |
Settings › MCP & memory › MCP lists them too.

## Read only

With AI memory access off, the desktop build documented here offers 33
tools with changes allowed and 9 in read-only mode. Older builds may expose
fewer tools. Turn off
**Let agents edit, add and remove books** in Settings › MCP & memory › MCP to restrict
access and request cancellation of any active MCP conversion or transfer.
The offline stdio bridge offers 7 read-only tools from the last library.
The import-batch and memory tools require the running app. AI memory has its
own library-specific permission independent of the setting that governs
changes to books.

## See what agents did

While an agent works, the MCP button shows it: its icon (or initials)
and name. Its popover lists the agents and their latest calls in words,
as "Searched “Dune” · 1 book"; click a call for its arguments. The list
holds the last 500 calls while Calibreno runs.
