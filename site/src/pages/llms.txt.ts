import type { APIRoute } from "astro";

export const GET: APIRoute = ({ site }) => {
  const docsUrl = (path: string) => site ? new URL(path, site).href : path;
  return new Response(
    `# Calibreno

> Calibreno is a lightweight desktop e-book manager that reads and writes calibre libraries. The Calibreno Marketplace offers sandboxed JavaScript plugins for metadata lookup, file types and library actions. Calibreno serves the library to AI agents over MCP and sends books to KOReader through calibre's wireless device connection.

## Docs

- [Calibreno and KOReader](${docsUrl("/docs/koreader.md")}): sending books from Calibreno to KOReader over Wi‑Fi.
- [Calibreno MCP](${docsUrl("/docs/mcp.md")}): connecting AI agents to a Calibreno library over MCP, with examples and every tool.
- [Writing Calibreno plugins](${docsUrl("/docs/plugins.md")}): the complete plugin guide and API reference (plugin API 1).
`,
    { headers: { "Content-Type": "text/plain; charset=utf-8" } },
  );
};
