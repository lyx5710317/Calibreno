// @ts-check
import { writeFile } from "node:fs/promises";
import {
  attr, build, dc, docTitle, openEpub, parseEpub, resolve, setText,
  spineDocs, text, toc,
} from "../shared/epub.js";
import { annotateDocument, languageOf } from "./annotate.js";

/** @typedef {import("../shared/epub.js").Epub} Epub */
/** @typedef {{id: string, path: string, title: string}} Chapter */
/** @typedef {Chapter & ReturnType<typeof annotateDocument>} Change */
const limit = 500;

/** @param {string} s @param {number} length */
function shorten(s, length) {
  const chars = [...s];
  return chars.length > length ? chars.slice(0, length - 1).join("").trimEnd() + "…" : s;
}

/** @param {Epub} epub */
function chapters(epub) {
  const labels = new Map();
  for (const entry of toc(epub)) {
    if (entry.label && !labels.has(entry.path)) labels.set(entry.path, entry.label);
  }
  const protectedPaths = new Set([...text(epub, "META-INF/encryption.xml")
    .matchAll(/<(?:\w+:)?CipherReference\b[^>]*>/gi)].map(([tag]) => resolve("", attr(tag, "URI"))));
  for (const tag of epub.opf.match(/<(?:\w+:)?reference\b[^>]*>/gi) ?? []) {
    if (/^(toc|cover)$/i.test(attr(tag, "type"))) protectedPaths.add(resolve(epub.opfDir, attr(tag, "href")));
  }
  const seen = new Set();
  /** @type {Chapter[]} */
  const docs = [];
  let skipped = 0;
  for (const { item } of spineDocs(epub)) {
    if (!item || seen.has(item.path) || /\bnav\b/.test(item.props) ||
        !/^(application\/xhtml\+xml|text\/html)$/i.test(item.type)) continue;
    seen.add(item.path);
    if (protectedPaths.has(item.path)) {
      skipped++;
      continue;
    }
    const source = text(epub, item.path);
    if (!source || /<\?xml\b[^>]*encoding\s*=\s*["'](?!utf-?8["'])/i.test(source) ||
        source.includes("\u0000") || source.includes("\uFFFD")) {
      skipped++;
      continue;
    }
    const label = labels.get(item.path) || docTitle(source.replace(/<rt\b[^>]*>[^<]*<\/rt>/gi, "")) ||
      item.path.split("/").pop() || item.id;
    docs.push({ id: String(docs.length + 1), path: item.path, title: shorten(label, 21) });
  }
  return { docs, skipped };
}

/** @param {Chapter[]} docs */
async function choose(docs) {
  if (docs.length <= limit) {
    const { chapters } = await dalibre.form({
      submit: "预览", note: "按 EPUB 正文文件划分",
      fields: [{ key: "chapters", title: "选择章节", type: "multiselect", value: [],
        options: docs.map(d => ({ value: d.id, title: d.id + ". " + d.title })) }],
    });
    const ids = new Set(Array.isArray(chapters) ? chapters : []);
    return docs.filter(d => ids.has(d.id));
  }
  const { range } = await dalibre.form({
    submit: "预览", note: "可输入 1,3-6",
    fields: [{ key: "range", title: "章节序号（1–" + docs.length + "）", type: "text" }],
  });
  const ids = new Set();
  if (!String(range).trim()) return [];
  for (const part of String(range).split(/[,，]/)) {
    const match = /^\s*(\d+)(?:\s*[-–]\s*(\d+))?\s*$/.exec(part);
    const first = Number(match?.[1]), last = Number(match?.[2] ?? first);
    if (!match || first < 1 || first > last || last > docs.length) {
      throw dalibre.error("invalid", "章节序号超出范围或格式错误，请按 1,3-6 的格式输入。");
    }
    for (let i = first; i <= last; i++) ids.add(String(i));
  }
  return docs.filter(d => ids.has(d.id));
}

/** @param {Change[]} changes @param {boolean} removing */
async function preview(changes, removing) {
  const confirmed = [];
  for (let offset = 0; offset < changes.length; offset += limit) {
    const page = changes.slice(offset, offset + limit);
    const key = "apply" + (offset ? offset / limit + 1 : "");
    const title = (removing ? "待移除的拼音" : "读音预览") + " · 只更新勾选章节";
    const result = await dalibre.form({
      submit: offset + limit < changes.length ? "下一页" : removing ? "移除拼音" : "写入 EPUB",
      note: "保留原件，完成后可撤销",
      fields: [{ key, type: "multiselect", title, value: page.map(d => d.id),
        options: page.map(d => ({
          value: d.id,
          title: d.id + ". " + shorten(d.title, 8) + " · " + (d.sample || "移除旧注音"),
        })) }],
    });
    const ids = result[key];
    if (Array.isArray(ids)) confirmed.push(...page.filter(d => ids.includes(d.id)));
  }
  return confirmed;
}

/** @param {string} _action @param {Dalibre.ActionInput} input @returns {Promise<Dalibre.ActionResult>} */
export async function run(_action, input) {
  const book = input.books[0];
  const file = book && input.files?.[book.id];
  if (input.books.length !== 1 || file?.format !== "EPUB") {
    throw dalibre.error("invalid", "请选择一本带 EPUB 格式的书。");
  }
  const epub = await openEpub(file.path);
  const { docs, skipped } = chapters(epub);
  const notice = skipped ? " 已跳过 " + skipped + " 个受保护、非正文或编码不支持的文件。" : "";
  if (!docs.length) return { message: "没有可处理的 EPUB 正文。" + notice };
  const answer = await dalibre.form({
    submit: "下一步", note: "离线处理，写入前可预览",
    fields: [
      { key: "mode", title: "注音方式", type: "select", value: "full", options: [
        { value: "full", title: "全部汉字" }, { value: "rare", title: "仅生僻字" },
        { value: "remove", title: "移除本插件的拼音" },
      ] },
      { key: "scope", title: "处理范围", type: "select", value: "all", options: [
        { value: "all", title: "全书（" + docs.length + " 个正文文件）" },
        { value: "selected", title: "指定章节" },
      ] },
    ],
  });
  const mode = answer.mode === "rare" || answer.mode === "remove" ? answer.mode : "full";
  const selected = answer.scope === "selected" ? await choose(docs) : docs;
  if (!selected.length) return { message: "未选择章节，原书未改动。" };
  const languages = dc(epub, "language").map(languageOf);
  const lang = languages.length === 1 ? languages[0] : "";
  /** @type {Change[]} */
  const changes = [];
  let unknown = 0;
  for (const [index, chapter] of selected.entries()) {
    const data = epub.files[chapter.path];
    let source = text(epub, chapter.path);
    if (data[0] === 0xef && data[1] === 0xbb && data[2] === 0xbf && !source.startsWith("\uFEFF")) source = "\uFEFF" + source;
    const result = annotateDocument(source, lang, mode);
    if (result.html !== source) changes.push({ ...chapter, ...result });
    unknown += result.skipped;
    dalibre.progress(index + 1, selected.length);
  }
  const report = notice + (unknown ? " 有 " + unknown + " 个字无法确定读音，已跳过。" : "");
  if (!changes.length) return { message: "所选章节无需更新。" + report };
  const confirmed = await preview(changes, mode === "remove");
  if (!confirmed.length) return { message: "未勾选章节，原书未改动。" };
  let count = 0;
  for (const chapter of confirmed) {
    setText(epub, chapter.path, chapter.html);
    count += mode === "remove" ? chapter.removed : chapter.added;
  }
  const bytes = build(epub);
  const checked = parseEpub(bytes);
  if (checked.opf !== epub.opf || Object.entries(epub.files).some(([path, before]) => {
    if (path.endsWith("/") || path === "mimetype") return false;
    const after = checked.files[path];
    return !after || after.length !== before.length || before.some((byte, i) => byte !== after[i]);
  })) throw dalibre.error("invalid", "生成的 EPUB 未通过内容校验，原书未改动。");
  const path = "/work/pinyin-" + book.id + ".epub";
  await writeFile(path, bytes);
  const summary = mode === "remove" ? "已移除 " + count + " 处拼音" : "更新后含 " + count + " 处本插件的拼音";
  return { formats: [{ book: book.id, path }], message: "已更新 " + confirmed.length + " 章，" + summary + "。" + report };
}
