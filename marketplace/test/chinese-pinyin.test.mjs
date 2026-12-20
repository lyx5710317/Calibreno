// Run after node build.mjs chinese-pinyin. Use Calibreno's real tokenizer,
// action forms, file sandbox and ZIP writer on a generated EPUB.
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { spawnSync } from "node:child_process";
import { strFromU8, strToU8, unzipSync, zipSync } from "fflate";
import { readings } from "../src/chinese-pinyin/annotate.js";

const plugin = fileURLToPath(new URL("../plugins/chinese-pinyin", import.meta.url));
const cli = process.env.DALIBRE_PLUGIN || "dalibre-plugin";
const ruby = (c, sound) => '<ruby data-calibreno-pinyin="1">' + c + "<rt>" + sound + "</rt></ruby>";
const opaque = '<ruby>银<rt>yín</rt></ruby><code>中文</code><pre>中文</pre><nav>中文</nav>' +
  '<span epub:type="toc">中文</span><math><mi>中文</mi></math><svg><text>中文</text></svg>' +
  '<p lang="ja">銀行</p><p xml:lang="en">中文</p><p id="原有属性" title="书名">123 &amp; xyz</p>' +
  '<p><ruby data-calibreno-pinyin="1" class="edited">字<rt>zì</rt></ruby></p>' +
  '<code>' + ruby("银", "yín") + '</code><!-- 中文 --><script>let s="书";</script>';
const chapter = (s) => '<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops">' +
  '<head><title>标题</title><style>body{writing-mode:vertical-rl}</style></head><body>' + s + '</body></html>';
const first = chapter('<p>银<em>行</em>行长</p><p>「&#x9f98;」 &amp; 𪚥</p>' + opaque);
const second = chapter('<p xml:lang="zh-Hant">銀行行長</p>');

function fixture(t, docs = [first, second], lang = "zh-CN", extras = {}) {
  const dir = mkdtempSync(join(tmpdir(), "calibreno-test-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const input = join(dir, "original.epub");
  const files = {
    mimetype: [strToU8("application/epub+zip"), { level: 0 }],
    "META-INF/container.xml": strToU8('<container><rootfiles><rootfile full-path="OPS/book.opf"/></rootfiles></container>'),
    "OPS/nav.xhtml": strToU8(chapter('<nav epub:type="toc"><a href="1.xhtml">第一章</a></nav>')),
    "OPS/style.css": strToU8('p { font-family: "宋体"; }'),
    "OPS/cover.jpg": Uint8Array.of(255, 216, 255, 217),
    ...extras,
  };
  let items = '<item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>';
  let spine = '<itemref idref="nav"/>';
  docs.forEach((s, i) => {
    const id = String(i + 1);
    items += '<item id="c' + id + '" media-type="application/xhtml+xml" href="' + id + '.xhtml"/>';
    spine += '<itemref idref="c' + id + '"/>';
    files["OPS/" + id + ".xhtml"] = strToU8(s);
  });
  files["OPS/book.opf"] = strToU8('<package xmlns:dc="http://purl.org/dc/elements/1.1/"><metadata><dc:language>' +
    lang + '</dc:language></metadata><manifest>' + items + '</manifest><spine>' + spine + '<itemref idref="c1"/></spine></package>');
  const bytes = zipSync(files);
  writeFileSync(input, bytes);
  function run(answers = {}, path = input, error = null) {
    const out = mkdtempSync(join(dir, "out-"));
    const args = ["run", plugin, "annotate", path, "-o", out, "--json"];
    for (const [key, value] of Object.entries({ mode: "full", scope: "all", ...answers })) {
      args.push("--answer", key + "=" + (Array.isArray(value) ? JSON.stringify(value) : value));
    }
    const res = spawnSync(cli, args, { encoding: "utf8", timeout: 60000 });
    if (res.error) throw res.error;
    assert.deepEqual(readFileSync(input), Buffer.from(bytes));
    if (error) {
      assert.notEqual(res.status, 0);
      assert.match(res.stderr, error);
      return;
    }
    assert.equal(res.status, 0, res.stderr.slice(-1000));
    const { formats, message } = JSON.parse(res.stdout);
    const output = formats?.[0]?.path;
    return { path: output, message, files: output && unzipSync(readFileSync(output)) };
  }
  return { run, original: unzipSync(bytes) };
}

test("polyphones, marked vowels, traditional lookup and rare filter", () => {
  for (const s of ["银行行长", "銀行行長"]) assert.deepEqual(readings(s, "full"), ["yín", "háng", "háng", "zhǎng"]);
  assert.deepEqual(readings("女绿", "full"), ["nǚ", "lǜ"]);
  assert.deepEqual(readings("龍龘𪚥", "rare"), ["", "dá", null]);
});

test("select, preview, annotate across tags, rerun, switch mode, remove", t => {
  const { run, original } = fixture(t);
  const empty = run({ scope: "selected", chapters: [] });
  assert.equal(empty.path, undefined);
  assert.equal(run({ apply: [] }).path, undefined);
  const result = run({ scope: "selected", chapters: ["1"], apply: ["1"] });
  assert.match(result.message, /1 个字无法确定/);
  const expected = chapter('<p>' + ruby("银", "yín") + '<em>' + ruby("行", "háng") + '</em>' +
    ruby("行", "háng") + ruby("长", "zhǎng") + '</p><p>「' + ruby("&#x9f98;", "dá") + '」 &amp; 𪚥</p>' + opaque);
  assert.equal(strFromU8(result.files["OPS/1.xhtml"]), expected);
  for (const key of Object.keys(original)) {
    if (key !== "OPS/1.xhtml") assert.deepEqual(result.files[key], original[key], key);
  }
  const same = run({ scope: "selected", chapters: ["1"] }, result.path);
  assert.equal(same.path, undefined);
  const rare = run({ mode: "rare", apply: ["1"] }, result.path);
  assert.equal(strFromU8(rare.files["OPS/1.xhtml"]), first.replace("&#x9f98;", ruby("&#x9f98;", "dá")));
  const removed = run({ mode: "remove", apply: ["1"] }, rare.path);
  assert.deepEqual(removed.files, original);
});

test("deselect from preview, keep vertical text, traditional glyphs and inline punctuation", t => {
  const { run } = fixture(t, [first, second, chapter('<p>女，<b>绿。</b>龘！</p>')]);
  const result = run({ apply: ["2", "3"] });
  assert.equal(strFromU8(result.files["OPS/1.xhtml"]), first);
  assert.equal(strFromU8(result.files["OPS/2.xhtml"]), second.replace("銀行行長",
    ruby("銀", "yín") + ruby("行", "háng").repeat(2) + ruby("長", "zhǎng")));
  assert.equal(strFromU8(result.files["OPS/3.xhtml"]), chapter('<p>' + ruby("女", "nǚ") +
    '，<b>' + ruby("绿", "lǜ") + '。</b>' + ruby("龘", "dá") + '！</p>'));
});

test("respect OPF language, local overrides and unsupported encoding", t => {
  const skip = '<?xml version="1.0" encoding="GBK"?>' + first;
  const { run } = fixture(t, [first, second, skip], "ja");
  const result = run({ apply: ["2"] });
  assert.equal(strFromU8(result.files["OPS/1.xhtml"]), first);
  assert.match(strFromU8(result.files["OPS/2.xhtml"]), /<rt>zhǎng<\/rt>/);
  assert.equal(strFromU8(result.files["OPS/3.xhtml"]), skip);
  assert.match(result.message, /已跳过 1/);
});

test("encrypted, unlabelled multilingual and long chapters survive a round trip", t => {
  const paragraph = "<p>銀行行長，女绿。龘，银行行长。</p>";
  const large = "\uFEFF" + chapter(paragraph.repeat(1000));
  const { run, original } = fixture(t, [first, chapter("<p>銀行です。</p>"), large], "und", {
    "META-INF/encryption.xml": strToU8('<encryption><enc:CipherReference URI="OPS/1.xhtml"/></encryption>'),
  });
  // The encrypted first file isn't offered as a selectable chapter.
  const result = run({ apply: ["2"] });
  assert.deepEqual(result.files["OPS/1.xhtml"], original["OPS/1.xhtml"]);
  assert.deepEqual(result.files["OPS/2.xhtml"], original["OPS/2.xhtml"]);
  assert.equal((strFromU8(result.files["OPS/3.xhtml"]).match(/<rt>/g) ?? []).length, 11000);
  assert.deepEqual(run({ mode: "remove", apply: ["2"] }, result.path).files, original);
});

test("over 500 files use ranges, reject wrong ranges, page final checks", t => {
  const { run } = fixture(t, Array(501).fill(chapter("<p>银</p>")));
  run({ scope: "selected", range: "2-502" }, undefined, /章节序号/);
  const result = run({ scope: "selected", range: "1,500-501", apply: ["1", "501"] });
  assert.match(strFromU8(result.files["OPS/501.xhtml"]), /<rt>yín/);
  assert.doesNotMatch(strFromU8(result.files["OPS/500.xhtml"]), /<rt>/);
  const paged = run({ apply: [], apply2: ["501"] });
  assert.doesNotMatch(strFromU8(paged.files["OPS/1.xhtml"]), /<rt>/);
  assert.match(strFromU8(paged.files["OPS/501.xhtml"]), /<rt>yín/);
});
