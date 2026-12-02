import assert from 'node:assert/strict';
import { mkdtemp, realpath, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { test } from 'node:test';
import { recognizePDFImage } from '../src/pdf-ai.js';
import { createPdfWorkspaces } from '../src/pdf-workspace.js';

test('PDF export uses checkpoints from the requested recognition settings', async t => {
  const root = await realpath(tmpdir());
  const directory = await mkdtemp(path.join(root, 'calibreno-pdf-test-'));
  t.after(async () => {
    if (path.dirname(await realpath(directory)) === root) await rm(directory, { recursive: true, force: true });
  });
  const store = createPdfWorkspaces(directory);
  const id = 'document';
  const old = { layout: 'horizontal', language: 'auto', ocr: false };
  const next = { layout: 'vertical-rtl', language: 'ja', ocr: true };
  const { signal } = new AbortController();
  await store.initialize(id, 'a'.repeat(64), 2);
  const info = await store.metadata(id);

  await store.savePage(id, { page: 1, total: 2, text: 'first recognition', ocr: false }, old);
  await store.savePage(id, { page: 2, total: 2, text: 'new second page', ocr: true }, next);
  assert.deepEqual(await store.missingPages(id, info, next, signal), [1]);

  assert.equal(await store.savePage(id, { page: 1, total: 2, text: '', ocr: true, warning: 'PAGE_READ' }, next), false);
  assert.equal((await store.loadPage(id, 1, 2)).text, 'first recognition');
  await assert.rejects(store.loadPages(id, info, next, signal), /第 1 页/);

  await store.savePage(id, { page: 1, total: 2, text: 'new first page', ocr: true }, next);
  assert.deepEqual(await store.missingPages(id, info, next, signal), []);
  assert.deepEqual((await store.loadPages(id, info, next, signal)).map(record => record.text), ['new first page', 'new second page']);
});

test('PDF image completions support the same token fields and text parts as the connection probe', async t => {
  const options = { layout: 'vertical-rtl', language: 'ja', signal: new AbortController().signal };
  const responses = [
    new Response(JSON.stringify({ choices: [{ finish_reason: 'stop', message: { content: [
      { type: 'text', text: 'first\r\n' },
      { type: 'metadata', text: 'ignored' },
      { type: 'text', text: 'second' },
    ] } }] })),
    new Response(JSON.stringify({ choices: [{ finish_reason: 'stop', message: { content: 'provider text' } }] })),
    new Response('provider response', { status: 504 }),
  ];
  const request = t.mock.method(globalThis, 'fetch', async () => responses.shift());
  const official = { endpoint: 'https://api.openai.com/v1/chat/completions', model: 'vision-model' };
  const compatible = { endpoint: 'https://example.invalid/v1/chat/completions', model: 'vision-model' };

  assert.equal(await recognizePDFImage(official, 'test-key', 'sample', options), 'first\nsecond');
  assert.equal(await recognizePDFImage(compatible, '', 'sample', options), 'provider text');
  await assert.rejects(recognizePDFImage(compatible, '', 'sample', options), /识别超时/);

  const [first, second] = request.mock.calls.map(call => call.arguments[1]);
  assert.equal(first.redirect, 'error');
  assert.equal(first.headers.Authorization, 'Bearer test-key');
  assert(!Object.hasOwn(second.headers, 'Authorization'));
  const officialRequest = JSON.parse(first.body);
  assert.equal(officialRequest.max_completion_tokens, 8192);
  assert(!Object.hasOwn(officialRequest, 'max_tokens'));
  assert.equal(officialRequest.messages[0].content[1].image_url.url, 'data:image/jpeg;base64,sample');
  const compatibleRequest = JSON.parse(second.body);
  assert.equal(compatibleRequest.max_tokens, 8192);
  assert(!Object.hasOwn(compatibleRequest, 'max_completion_tokens'));
});
