# Calibreno MCP server

Implementation notes for Calibreno developers.

## Goals

1. **The user's own agent can work on their library.** Claude Code,
   Claude Desktop, Cursor and others search it, read and edit metadata,
   review duplicates and imports, add books, convert formats supported
   by the installed runtime, and send books to configured destinations.
2. **What the agent changes shows in the window right away.** Edits go
   through the same path the UI's edits take.
3. **Local access.** The HTTP server requires a token from a client on
   this computer. The user can restrict the available tools to read-only
   operations.
4. The MCP server is part of the Calibreno binary and uses the Go SDK.

## Where it runs

In the app, like sharing the library over OPDS
([opds.go](../../internal/app/opds.go), `applyShare`): a Streamable HTTP
endpoint at `http://127.0.0.1:<port>/mcp`, started and stopped by a
setting.

| Option | Why not |
|---|---|
| A separate process opening `metadata.db` | The window doesn't watch the database. The app manages OPDS catalogs, metadata plugins, consent and keychain secrets. |

For clients that only start stdio servers, the app binary takes an `mcp`
argument (checked in `main` before `mygo.App.Run`) and bridges stdio to
the running app:

```json
{ "command": "/Applications/Calibreno.app/Contents/MacOS/Calibreno", "args": ["mcp"] }
```

When the app isn't running, the bridge opens the last library with
`calibre.OpenReadOnly` and serves the read tools only.

SDK: [`github.com/modelcontextprotocol/go-sdk`](https://github.com/modelcontextprotocol/go-sdk),
pure Go.

## Layout

```
internal/mcp/        the server and its tools; no UI
  Host               what the app provides: the library, books, writes, sources
internal/app/mcp.go  implements Host; starts and stops the server from settings
cmd/dalibre/mcp.go   the "mcp" stdio bridge
```

Reads use `libShared.Load()`, as the OPDS server does, on any goroutine.
Writes call the library on the handler's goroutine, as
`App.saveMetadata` does, then `a.post(reload)` so the window refreshes and
keeps its selection.

## Tools

Results carry `structuredContent` and the same JSON as text. Lists are
compact; `get_book` has the rest.

### Read (always on)

| Tool | |
|---|---|
| `get_library_context` | App version, library open state and identity, write permission, and available conversion routes. |
| `search_books` | Filters catalog metadata, including by type ID or unclassified status. Sort and page with `sort`, `desc`, `limit` and `offset`. |
| `get_book(id)` | Catalog metadata, description as plain text, identifiers, absolute format paths and file sizes, and the cover path. |
| `list_facets(kind)` | Authors, series, tags, publishers, languages or formats, with counts; from `catalog.Tally`. |
| `list_book_types` | Stable IDs, names and custom status for the current library's book types. |
| `preview_book_updates(ids, patch, library_id?)` | Uses the same input as `update_books`. Returns per-book field changes and failures for the current catalog values. |
| `scan_duplicate_formats(library_id, format?, offset?, limit?, book_offset?)` | Calls the library's duplicate-file scanner and pages byte-identical groups of the same format. Every call starts a fresh scan. |

### Import review (running app)

| Tool | |
|---|---|
| `list_import_batches(library_id, pending_only?, offset?, limit?)` | Lists saved batches and their status counts, newest first. |
| `get_import_batch(library_id, batch_id, pending_only?, offset?, limit?)` | Returns the batch summary and a page of item states, book matches and required metadata. |

The desktop host resolves the batch store for the current library.
These tools read saved snapshots. The app handles batch recovery and
resuming imports. Both tools remain available in online read-only mode.

### Write (unless read only)

| Tool | |
|---|---|
| `update_books(ids, patch, library_id?)` | Patches supplied metadata fields, adds or removes type assignments, and modifies tags. An optional expected library ID prevents writing to a different open library. |
| `set_cover(id, path \| url)` | `SetCover`. |
| `add_books(paths)` | `Prepare` and `Duplicates.Find`; duplicates are reported, not added. |
| `remove_books(ids)` | To the Recycle Bin. |
| `add_format(id, path)` | Adds a file to a book as a format, or replaces the format it has. `AddFormat`. |
| `remove_format(id, format)` | Permanently deletes one format's file and record. `RemoveFormat`. |

Tools that overwrite or delete, including `run_action` with
`apply: true`, carry `destructiveHint`. Reads and source lookups carry
`readOnlyHint`. Tools that can reach external services, including
`set_cover` with a URL, carry `openWorldHint`. The server enforces
permissions separately from these client hints.

`add_format` checks the file before copying it: it exists and is a
regular file, its extension is an e-book format Calibreno knows, it is
under a size limit, and it is not inside the library folder (so one
book's file can't be moved onto another).

### Sources (unless read only)

| Tool | |
|---|---|
| `find_books(query, source?)` | Returns first-page results from configured searchable OPDS catalogs available in Get books. |
| `download_book(source, id, format?)` | Imports a result from the server's cache of up to 1000 `find_books` entries. The source must still be available. |
| `find_metadata(id, source?)` | Candidates from metadata plugins (`plugin.Identify`); the agent picks one and applies it with `update_books`. |

### Plugins (unless read only)

For an agent that writes a plugin ([docs/plugins](../plugins/README.md));
the server's instructions point it at the published docs.

| Tool | |
|---|---|
| `list_plugins` | Each plugin's state: `loaded`, `disabled`, `needs_approval`, `failed`; and the load errors. |
| `create_plugin(path, id, name?)` | The template (`sdk.Init`) in an empty folder. |
| `add_plugin(path)` | Links the folder, as Plugins › Add plugin › From a folder. |
| `reload_plugins` | `loadPlugins`, and waits for it. |
| `test_plugin(id, call, …)` | Calls a loaded plugin's function; returns the result, the log lines (`Plugin.Tap`) and the error with its kind and stack. |
| `enable_plugin(id, enabled?)` | |
| `remove_plugin(id)` | Linked plugins only. |
| `list_actions` | Lists available actions from loaded plugins. |
| `run_action` | Previews an action by default. With `apply: true`, writes can include changes to books, new or replacement formats, and writes to devices the plugin has permission to use. |

The user's consent stays the gate. `add_plugin` shows the consent dialog
and waits for the answer (two minutes, then it reports
`needs_approval`); an edit that asks for more waits unloaded, as any
update does. `test_plugin` only calls loaded plugins, so an agent can't
run code or reach a host the user didn't allow. `add_plugin` refuses an
id another plugin has, which would hand it that plugin's grant and
secrets, and `remove_plugin` leaves installed plugins to the user.

### Conversion (unless read only)

| Tool | |
|---|---|
| `convert_book(library_id, book_id, from, to, …)` | Starts a native conversion or PDF page preview. The library identity is required. |
| `get_conversion_job(job_id)` | Reads the current job state, progress, result or error. |
| `cancel_conversion_job(job_id)` | Requests cancellation. |

The desktop host runs jobs with the installed conversion runtime. Jobs
refer to library book IDs and source and target formats. PDF previews
use 1-based physical pages and return saved and review page numbers.
The desktop dialog can inspect the text in the saved page checkpoints.
Close it before requesting another MCP job. The converter can reuse
saved pages from the same source, including pages recognized with
earlier settings. Rerun affected pages before full conversion when
changing those settings. A successful full conversion adds a new
format and refreshes the library view. A source or library change
during the job, or an existing target format, blocks attachment. The
desktop dialog and CLI can export to a separate file.

The active MCP server owns job IDs. A local agent can alternatively use
the file path returned by `get_book`, convert outside the library, and
attach the result through `add_format`. Check whether that format
already exists before using `add_format`.

The server runs one conversion at a time and remembers up to 64 jobs.
The app shares the desktop conversion slot with the MCP worker. Revoking
write access requests cancellation and removes the conversion tools.

### Transfers (unless read only)

| Tool | |
|---|---|
| `list_transfer_targets` | Discovers KOReader, BOOXDrop and WeRead, with readiness, accepted formats and a current destination ID. |
| `send_books(library_id, target_id, book_ids, format?, request_id?)` | Starts a transfer from the named library to the named destination. Existing formats are selected according to the target unless one is specified. |
| `get_transfer_status(job_id)` | Returns a job snapshot and an outcome for each book processed. |

The desktop host revalidates the library and target before using the
existing transfer providers. A job succeeds when every book is
`confirmed`, and reports `partial` when some books are confirmed.
Per-book states include `pending` and `unconfirmed` when receipt is
uncertain, `login_required` when WeRead needs a login, and `duplicate`
when WeRead has a prior record. `previous_state` shows whether that
record is confirmed or pending.
The result records the attempt. Check the destination before resending
a book whose receipt is uncertain.

Transfers and conversions share the desktop operation slot. The server
retains up to 64 transfer jobs in memory. A retained `request_id` returns
the existing job for matching arguments and rejects changed arguments.
Target IDs can change when the reader or destination changes. Revoking
write access requests cancellation and removes all three transfer tools.

## Safety

- Listens on `127.0.0.1` only and checks `Host` and `Origin` against
  DNS rebinding.
- Each request carries a token kept in the settings; the stdio bridge
  reads it from the same settings file. Other programs and web pages on
  the computer can't call the server.
- This build's app offers 33 tools with changes allowed. Read-only mode
  (`settings.MCP.ReadOnly`) exposes nine tools. The offline stdio bridge
  exposes the seven tools in the read group.
  `remove_books` moves book folders to the system trash.
  `remove_format` permanently deletes the individual format file.

## UI

Figma "13 · Sharing & AI agents".

- **MCP button** in the toolbar (`AgentIndicator`): a bot with
  a green dot while the server runs, red when it can't start. While an
  agent calls tools, or did in the last 30 seconds, it shows that agent:
  its avatar (`AgentAvatar`: the icon from its handshake, else its
  initials) and name, or "2 agents".
- **MCP popover**: the server's switch, status, gear and address;
  the agents, each with when it last worked; Activity, the last calls in
  words, a call's arguments on click, Clear. The log is in memory, the
  last 500 calls. Read only, when on, says so, with Allow changes.
- **OPDS button** for sharing over OPDS, with its own popover. Both
  are named by their protocol in every language.
- **Settings › MCP**: on and off, address and status, read only or allow
  changes, port and token, and config snippets with Copy for Claude
  Code, Claude Desktop and Cursor, then the tools agents get, by group.

## Future work

Chapter extraction and reading progress would require their own tools.
