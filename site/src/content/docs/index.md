---
title: Calibreno docs
description: Guides and references for Calibreno, the lightweight e-book manager for calibre libraries, and for the plugins that extend it.
---

Calibreno opens your existing calibre library to organize and read your
e-books, update metadata, convert supported formats and send books to
your reading apps and devices. You can connect a local AI agent over MCP
or extend the app with plugins.

## KOReader

Enable the wireless connection under **Settings › Transfer settings ›
KOReader**. Connect from KOReader's Calibre menu, then send books from the
**Transfer** option in Calibreno's book menu.

[**KOReader**](/docs/koreader/) has how to connect, send and remove
books, and set a password. As plain Markdown:
[`/docs/koreader.md`](/docs/koreader.md).

## MCP

Your own AI agents, such as Claude Code, Claude Desktop and Cursor, can
use your library over MCP: search it, edit metadata, add books, and
convert formats with their own tools.

[**MCP**](/docs/mcp/) has the setup for each agent, examples of what to
ask, and every tool. As plain Markdown: [`/docs/mcp.md`](/docs/mcp.md).

## Plugins

A plugin is a folder with a `plugin.json` and a JavaScript file. It
teaches Calibreno where to find books, how to look them up, what to do
with their files, or new actions to run on the library, and never draws
UI of its own. Plugins › Marketplace, in the toolbar, has calibre's most
used plugins ported to Calibreno.

[**Writing plugins**](/docs/plugins/) has everything on one page: an
overview, a quick start that builds a working metadata plugin, and the full
reference for `plugin.json`, metadata sources, file type
plugins, actions, the runtime, permissions, the CLI, publishing and every
type. The `dalibre-plugin` CLI has it too: `npx dalibre-plugin docs`. To start one,
use [dalibre-plugin-template](https://github.com/djyde/dalibre-plugin-template) on GitHub.

Working with an AI assistant? Give it
[`/docs/plugins.md`](/docs/plugins.md), the same page as plain Markdown,
or point it at [`/llms.txt`](/llms.txt).

## calibre compatibility

Calibreno reads and writes calibre's own library format: `metadata.db`,
folder and file names, and `metadata.opf` next to each book. You can
open the same library in either app, any day. Nothing to import, nothing
to export.
