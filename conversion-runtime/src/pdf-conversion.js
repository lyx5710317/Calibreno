import { createHash } from 'node:crypto';
import { createReadStream, createWriteStream } from 'node:fs';
import { mkdir } from 'node:fs/promises';
import path from 'node:path';
import { pipeline } from 'node:stream/promises';
import { extractPdfPages } from './convert-pdf.js';
import { writeEpub } from './convert-ebook.js';
import { recognizePDFImage } from './pdf-ai.js';
import { createPdfWorkspaces } from './pdf-workspace.js';

const id = 'document';

async function writeTextExport(output, sections, format, signal) {
  function* chunks() {
    for (const { text, label } of sections) {
      signal.throwIfAborted();
      if (format === 'MD') {
        // Treat transcribed material as literal text, even if it contains HTML or Markdown syntax.
        const literal = text.replace(/[!-/:-@\[-`{-~]/gu, '\\$&');
        yield `## ${label}\n\n${literal}\n\n`;
      } else {
        yield `${text}\n\n`;
      }
    }
  }
  await pipeline(chunks(), createWriteStream(output, { flags: 'wx' }), { signal });
}

export async function convertPdfWithCheckpoints(options) {
  const { input, output, workspace, pages, title, author, language, signal, format, pdfAI, apiKey } = options;
  const ocr = Boolean(options.ocr);
  const layout = options.sourceLayout || 'horizontal';
  const pdfLanguage = options.pdfLanguage || 'auto';
  const defaults = { layout, language: pdfLanguage, ocr };
  const store = createPdfWorkspaces(workspace);
  const hash = createHash('sha256');
  for await (const chunk of createReadStream(input, { signal })) hash.update(chunk);
  const digest = hash.digest('hex');
  let info = await store.metadata(id);
  if (info && info.sourceDigest !== digest) {
    throw new Error('此工作区属于另一份 PDF，请选择对应的原件或新建工作区。');
  }
  const requested = pages ?? (info ? await store.missingPages(id, info, defaults, signal) : undefined);
  const failedPages = [];
  let retainedPrevious = false;
  let previewDirectory;
  if (pages) {
    previewDirectory = path.join(store.directory(id), 'previews');
    await mkdir(previewDirectory, { recursive: true });
  }
  if (!requested || requested.length > 0) {
    await extractPdfPages({
      ...options, ocr, layout, pdfLanguage, pages: requested, previewDirectory,
      continueOnPageError: true, deferOcr: Boolean(pdfAI),
      async onPage(frame, ocrImage) {
        if (!info) {
          await store.initialize(id, digest, frame.total, { author, language });
          info = await store.metadata(id);
        }
        if (frame.total !== info.total) throw new Error('PDF 页数与工作区记录不一致。');
        if (pdfAI && ocrImage && !frame.warning) {
          try {
            frame.text = await recognizePDFImage(pdfAI, apiKey, ocrImage, { layout, language: pdfLanguage, signal });
            frame.ai = 'recognized';
            if (!frame.text) frame.warning = 'EMPTY';
          } catch (error) {
            signal.throwIfAborted();
            frame.warning = 'PAGE_READ';
            const saved = await store.savePage(id, frame, defaults);
            const previous = saved ? '' : '已保留此前可用的识别结果。';
            throw new Error(`PDF 第 ${frame.page} 页识别失败。${error.message}${previous}`);
          }
        }
        const saved = await store.savePage(id, frame, defaults);
        if (pages && frame.warning === 'PAGE_READ') {
          failedPages.push(frame.page);
          if (!saved) retainedPrevious = true;
        }
      },
    });
  }
  if (pages) {
    if (failedPages.length > 0) {
      const previous = retainedPrevious ? '已保留此前可用的识别结果。' : '';
      throw new Error(`PDF 第 ${failedPages.join('、')} 页重跑失败。${previous}`);
    }
    return store.overview(id, { includeReview: true });
  }
  const records = await store.loadPages(id, info, defaults, signal);
  const sections = records.filter(frame => frame.text).map(frame => ({ text: frame.text, label: `第 ${frame.page} 页` }));
  if (!sections.length) throw new Error('没有识别到可转换的文字，请检查扫描件。');
  if (format === 'TXT' || format === 'MD') {
    await writeTextExport(output, sections, format, signal);
  } else {
    await writeEpub(output, sections, { title, author, language: pdfLanguage === 'auto' ? language : pdfLanguage, signal });
  }
  return { total: records.length };
}
