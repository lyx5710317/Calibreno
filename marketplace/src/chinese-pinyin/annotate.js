// @ts-check
import { pinyin } from "pinyin-pro";
import { ConverterFactory } from "opencc-js/core";
import fromTw from "opencc-js/from/tw";
import toCn from "opencc-js/to/cn";
import { unescape } from "../shared/epub.js";
import { protectedTags, voidTags, blockTags } from "../shared/ruby.js";
import levelOne from "./common.generated.js";

const common = new Set(levelOne);
const simplify = ConverterFactory(fromTw, toCn);
const han = /^\p{Script=Han}$/u;
const syllable = /^[a-zāáǎàēéěèīíǐìōóǒòūúǔùüǖǘǚǜńňǹḿê\u0300-\u030c]+$/u;
const marker = '<ruby data-calibreno-pinyin="1">';

/** @typedef {"full"|"rare"|"remove"} Mode */
/** @typedef {ReturnType<typeof dalibre.html.tokens>} Tokens */
/** @typedef {{index: number, raw: string, old: string}} Part */

/** @param {string} raw */
export function languageOf(raw) {
  const primary = raw.trim().toLowerCase().split(/[-_]/)[0];
  if (["zh", "zho", "chi", "cmn", "yue", "lzh"].includes(primary)) return "zh";
  return !primary || primary === "und" || primary === "mul" ? "" : "other";
}

// Match the complete output shape. Keep publisher ruby, nested ruby and
// manually edited markup (extra attributes, notes, etc.) opaque.
/** @param {Tokens} tokens @param {number} i */
function previousReading(tokens, i) {
  if (tokens[i].raw !== marker || tokens[i+1]?.type !== "text" ||
      !han.test(tokens[i+1].text ?? "") || tokens[i+2]?.raw !== "<rt>" ||
      tokens[i+3]?.type !== "text" || !syllable.test(tokens[i+3].raw) ||
      tokens[i+4]?.raw !== "</rt>" || tokens[i+5]?.raw !== "</ruby>") return "";
  return tokens[i+3].raw;
}

/** @param {string} word @param {Mode} mode */
export function readings(word, mode) {
  const chars = [...word];
  let lookup = [...simplify(word)];
  if (lookup.length !== chars.length) lookup = chars;
  const sounds = pinyin(lookup.join(""), { type: "array", toneType: "symbol" });
  return lookup.map((c, i) => {
    if (mode === "rare" && common.has(c)) return "";
    if (sounds.length !== chars.length || !syllable.test(sounds[i])) return null;
    return sounds[i];
  });
}

/** @param {string} source @param {string} defaultLanguage @param {Mode} mode */
export function annotateDocument(source, defaultLanguage, mode) {
  const tokens = dalibre.html.tokens(source);
  const output = tokens.map(t => t.raw);
  if (output.join("") !== source) throw dalibre.error("invalid", "无法完整读取 EPUB 正文标签。");
  const stack = [{ name: "", language: defaultLanguage, body: false, blocked: false }];
  /** @type {Part[]} */
  let parts = [];
  let added = 0, removed = 0, skipped = 0;
  /** @type {string[]} */
  const sample = [];

  // Ask the dictionary about contiguous Han runs across inline elements.
  // Replace only their original spans, keeping entity spelling and tag order.
  function flush() {
    const group = parts;
    parts = [];
    if (!group.length || (!stack.at(-1)?.language &&
        group.some(p => /[ぁ-ヺ가-힣]/u.test(unescape(p.raw))))) return;
    /** @type {{part: Part, char: string, raw: string, at: number}[]} */
    let run = [];
    /** @type {Part | undefined} */
    let current;
    let cursor = 0;
    function finishWord() {
      if (!run.length) return;
      const sounds = readings(run.map(r => r.char).join(""), mode);
      for (let k = 0; k < run.length; k++) {
        const { part, char, raw, at } = run[k];
        const sound = sounds[k];
        if (sound === null) skipped++;
        if (!sound) continue;
        if (current !== part) {
          if (current) output[current.index] += current.raw.slice(cursor);
          current = part;
          output[part.index] = "";
          cursor = 0;
        }
        output[part.index] += part.raw.slice(cursor, at) + marker + raw + "<rt>" + sound + "</rt></ruby>";
        cursor = at + raw.length;
        added++;
        if (sample.length < 4) sample.push(char + "(" + sound + ")");
      }
      run = [];
    }
    for (const part of group) {
      if (part.old) {
        removed++;
        output[part.index] = part.raw;
        output.fill("", part.index + 1, part.index + 6);
        if (mode === "remove" && sample.length < 4) sample.push(unescape(part.raw) + "(" + part.old + ")");
      }
      if (mode === "remove") continue;
      let end = 0;
      for (const m of part.raw.matchAll(/\p{Script=Han}|&#(?:x[\da-f]+|\d+);/giu)) {
        const char = unescape(m[0]);
        if (m.index !== end || !han.test(char)) finishWord();
        end = m.index + m[0].length;
        if (han.test(char)) run.push({ part, char, raw: m[0], at: m.index });
      }
      if (end !== part.raw.length) finishWord();
    }
    finishWord();
    if (current) output[current.index] += current.raw.slice(cursor);
  }

  for (let i = 0; i < tokens.length; i++) {
    const t = tokens[i], current = stack[stack.length - 1];
    const eligible = current.body && !current.blocked && current.language !== "other";
    if (t.type === "text") {
      if (eligible) parts.push({ index: i, raw: t.raw, old: "" });
      continue;
    }
    const name = t.name?.split(":").pop() ?? "";
    if (t.type === "start" || t.type === "self") {
      const old = eligible && name === "ruby" && previousReading(tokens, i);
      if (old) {
        parts.push({ index: i, raw: tokens[i+1].raw, old });
        i += 5;
        continue;
      }
      const language = languageOf(t.attrs?.["xml:lang"] ?? t.attrs?.lang ?? "") || current.language;
      const blocked = current.blocked || protectedTags.has(name) || name === "object" ||
        /(?:^|\s)(?:toc|landmarks|page-list|cover)(?:\s|$)/i.test(t.attrs?.["epub:type"] ?? "") ||
        /(?:^|\s)(?:doc-toc|navigation)(?:\s|$)/i.test(t.attrs?.role ?? "");
      if (blockTags.has(name) || blocked !== current.blocked || language !== current.language) flush();
      if (t.type === "start" && !voidTags.has(name)) {
        stack.push({ name, language, body: current.body || name === "body", blocked });
      }
    } else if (t.type === "end") {
      const at = stack.findLastIndex(f => f.name === name);
      if (at < 1) continue;
      const parent = stack[at - 1];
      if (blockTags.has(name) || parent.body !== current.body || parent.blocked !== current.blocked ||
          parent.language !== current.language) flush();
      stack.length = at;
    } else {
      flush();
    }
  }
  flush();
  return { html: output.join(""), added, removed, skipped, sample: sample.join(" ") };
}
