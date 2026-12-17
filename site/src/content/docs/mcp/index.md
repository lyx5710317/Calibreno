---
title: MCP
description: Let your own AI agents, such as Claude Code, Claude Desktop and Cursor, search and change your Calibreno library over MCP. Setup, examples and every tool. Also available as plain Markdown at /docs/mcp.md.
---

Calibreno serves the open library to AI agents on your computer over the
[Model Context Protocol](https://modelcontextprotocol.io). Your agent can
search the library, retrieve catalog metadata and local file paths,
review duplicates and imports, edit metadata, add books and formats,
convert files, and send books to a configured destination.

| What agents can do | Tools |
|---|---|
| Inspect, search and read the library | `get_library_context`, `search_books`, `get_book`, `list_facets`, `list_book_types` |
| Review updates, duplicate formats and saved imports | `preview_book_updates`, `scan_duplicate_formats`, `list_import_batches`, `get_import_batch` |
| Change the library | `update_books`, `set_cover`, `add_books`, `remove_books`, `add_format`, `remove_format` |
| Convert formats | `convert_book`, `get_conversion_job`, `cancel_conversion_job` |
| Transfer books | `list_transfer_targets`, `send_books`, `get_transfer_status` |
| Search and import from configured OPDS catalogs, or look up metadata | `find_books`, `download_book`, `find_metadata` |
| Write plugins and try them | `list_plugins`, `create_plugin`, `add_plugin`, `reload_plugins`, `test_plugin`, `enable_plugin`, `remove_plugin` |
| Run plugins’ actions | `list_actions`, `run_action` |

## Turn it on

Click the **MCP** button in the toolbar and turn on its switch, or open
Settings › MCP. The server listens on `http://127.0.0.1:8765/mcp`; the
port is in Settings › MCP.

Only programs on this computer can connect, and only with the server's
token. **New token** in Settings › MCP makes a new one at once; agents
set up with the old one need the new setup.

## Connect an agent

Settings › MCP › Connect an agent has the setup for each agent with your
token in it. **Copy** copies it.

### Claude Code

Run it in a terminal:

```sh
claude mcp add --transport http calibreno http://127.0.0.1:8765/mcp --header "Authorization: Bearer <token>"
```

### Claude Desktop

For a local Claude Desktop connection, run the `Calibreno mcp`
bridge over stdio. The bridge reads the HTTP token from Calibreno's
settings. Copy the configuration into `claude_desktop_config.json`,
then restart Claude Desktop.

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

That is the path on macOS; the snippet in Settings › MCP has the path on
your computer. When Calibreno is closed, the bridge opens the last
library in read-only mode.

### Cursor

Add it to `~/.cursor/mcp.json`:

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

### Other agents

Any MCP client that speaks Streamable HTTP can connect to
`http://127.0.0.1:8765/mcp` with the header
`Authorization: Bearer <token>`. One that only starts stdio servers can
run `Calibreno mcp`, as Claude Desktop does for a local connection.

## Examples

Ask in your own words; the agent picks the tools. Under each request is
what it calls.

### Find and read

Call `get_library_context {}` to check the Calibreno version, current
library name and ID, write permission, and the conversion routes available
on this computer. Book IDs refer to the current library. Check
`library_open` before using a book ID, and `allows_changes` before writing.

> What do I have by Ursula K. Le Guin that I haven't rated?

`search_books {"author": "Ursula K. Le Guin"}`, then the books with no
`rating`.

> Which series am I missing books from?

`list_facets {"kind": "series"}`, then
`search_books {"series": "…", "sort": "series"}` for each, comparing
`series_index`.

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
then `update_books` with the values it trusts:
`{"publisher": "Tor Books", "identifiers": {"isbn": "9780765382030"}}`.

> Use ~/Downloads/piranesi.jpg as the cover of Piranesi.

`set_cover {"id": 7, "path": "/Users/me/Downloads/piranesi.jpg"}`, or
`"url"` for an image on the web.

### Convert formats

Calibreno can convert books through MCP, in the desktop app and with the
`convert` command. MCP conversion requires the running desktop app and
permission to change the library. Check `get_library_context` for
`conversion.available` and supported inputs and outputs in
`conversion.routes`. The first EPUB to AZW3 conversion can download
its converter.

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
dialog after review, then omit `pages` and keep the same recognition
settings to request the full book. Calibreno reuses usable saved pages
for the same source. If you change the recognition settings, rerun the
affected pages first so their saved text reflects the new settings.

A full job adds a new format to the same book and preserves the source.
If the target format exists, the desktop conversion dialog can export a
separate file. The current server runs one conversion at a time and
remembers up to 64 jobs.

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

> Write a metadata plugin for a local test book, and try it.

The agent reads the [plugin docs](/docs/plugins/), then
`create_plugin {"path": "/Users/me/example-metadata", "id": "io.github.me.examplemetadata"}`.
It applies the example metadata manifest in the plugin guide to
`plugin.json`, exports `identify` in `main.js`, and calls
`add_plugin {"path": "/Users/me/example-metadata"}`. The app prompts you
to approve the requested permissions. The agent can then call
`test_plugin {"id": "io.github.me.examplemetadata", "call": "identify", "book": {"title": "Dune"}}`,
read the result and logs, and use `reload_plugins` after an edit. The
loaded plugin appears in **Edit metadata › Fetch metadata**.

## Tools

| Tool | What it does | Available in read-only mode |
|---|---|---|
| `get_library_context` | Calibreno version, current library and its ID, write permission, and conversion capabilities for this computer. | ✓ |
| `search_books` | Searches and filters by words, bibliographic fields, recently added status, type ID or unclassified status. Returns sorted pages of 50 by default. | ✓ |
| `get_book` | Catalog metadata, including the description and type IDs, plus local file and cover paths. | ✓ |
| `list_facets` | Authors, series, tags, publishers, languages or formats, with how many books have each. | ✓ |
| `list_book_types` | Lists current built-in and custom types, with their IDs. | ✓ |

| `preview_book_updates` | Shows the field changes a metadata patch would make to each book. | ✓ |
| `scan_duplicate_formats` | Groups byte-identical files of the same format. | ✓ |
| `list_import_batches` | Lists saved import batches for the open library. Available while the desktop app runs. | ✓ |
| `get_import_batch` | Shows a saved batch's item states, matches and missing metadata. Available while the desktop app runs. | ✓ |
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
Settings › MCP lists them too.

## Read only

The desktop build documented here offers 33 tools with changes allowed
and 9 in read-only mode. Older builds may expose fewer tools. Turn off
**Let agents edit, add and remove books** in Settings › MCP to restrict
access and request cancellation of any active MCP conversion or transfer.
The offline stdio bridge offers 7 read-only tools from the last library.
The two import-batch tools require the running app.

## See what agents did

While an agent works, the MCP button shows it, with its icon or initials
and its name. Its popover lists the agents and their latest calls in
words, such as "Searched “Dune” · 1 book"; click a call to see its
arguments. Calibreno keeps the last 500 calls while it runs.

Edits an agent makes show in the window at once, as your own do.
