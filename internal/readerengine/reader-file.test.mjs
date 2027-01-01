import test from 'node:test'
import assert from 'node:assert/strict'
import { bookSource } from './assets/reader-file.js'
import { BlobReader } from './assets/foliate/vendor/zip.js'

const block = 256 * 1024
const size = 20 * block + 23
const name = 'book.epub'
const data = Uint8Array.from({ length: size }, (_, i) => i % 251)
data.set([80, 75, 3, 4])

function fixture() {
    const calls = []
    const get = async (url, { headers: { Range } }) => {
        assert.equal(url, name)
        const [, from, to] = /^bytes=(\d+)-(\d+)$/.exec(Range)
        const start = Number(from), end = Number(to)
        assert.ok(start <= end && end < size && end - start < block)
        calls.push(start)
        return new Response(data.subarray(start, end + 1), {
            status: 206, headers: { 'Content-Range': `bytes ${start}-${end}/${size}` },
        })
    }
    return { calls, get }
}

test('large EPUB uses the bundled BlobReader without transferring the full archive', async () => {
    const { calls, get } = fixture()
    const source = await bookSource(name, size, get)
    const reader = new BlobReader(source)
    assert.equal(reader.size, size)
    const head = await reader.readUint8Array(0, 4)
    head.fill(0)
    assert.deepEqual(await reader.readUint8Array(0, 4), data.slice(0, 4))
    assert.deepEqual(await reader.readUint8Array(size - 22, 22), data.slice(-22))
    assert.deepEqual(calls, [0, 20 * block])
    const start = block - 5
    const reads = await Promise.all([reader.readUint8Array(start, 11), reader.readUint8Array(block, 100)])
    assert.deepEqual(reads[0], data.slice(start, start + 11))
    assert.deepEqual(reads[1], data.slice(block, block + 100))
    assert.deepEqual(calls, [0, 20 * block, block])
    assert.deepEqual(new Uint8Array(await source.slice(-9).arrayBuffer()), data.slice(-9))
    assert.equal((await source.slice(size, size + 3).arrayBuffer()).byteLength, 0)
})

test('evict cold blocks, retain hot blocks, and return a full independent buffer when needed', async () => {
    const { calls, get } = fixture()
    const source = await bookSource(name, size, get)
    const read = i => source.slice(i * block, i * block + 4).arrayBuffer()
    for (let i = 1; i <= 7; i++) await read(i)
    await read(0)
    await read(8)
    await read(0)
    await read(1)
    assert.equal(calls.filter(x => x === 0).length, 1)
    assert.equal(calls.filter(x => x === block).length, 2)
    assert.deepEqual(new Uint8Array(await source.arrayBuffer()), data)
})

test('skip small or non-EPUB files and reuse a complete response when ranges are ignored', async () => {
    let requests = 0
    const get = async () => { requests++; return new Response(data) }
    for (const [url, bytes] of [[name, undefined], [name, 24576], ['book.mobi', size], ['book.azw3', size]])
        assert.equal(await bookSource(url, bytes, get), url)
    assert.equal(requests, 0)
    const file = await bookSource(name, size, get)
    assert.equal(file.size, size)
    assert.deepEqual(new Uint8Array(await file.slice(-5).arrayBuffer()), data.slice(-5))
    assert.equal(requests, 1)
    assert.equal(await bookSource(name, size, async () => { throw new TypeError() }), name)
})

test('a wrong revision, malformed range or incomplete response cannot poison the cache', async () => {
    const { get } = fixture()
    for (const bad of [
        new Response('changed', { status: 409 }),
        new Response('short', { status: 206, headers: { 'Content-Range': `bytes 0-${block-1}/${size}` } }),
        new Response(data.subarray(0,block), { status: 206, headers: { 'Content-Range': 'bytes 0-262143/9999999' } }),
        new Response('truncated'),
    ]) await assert.rejects(bookSource(name, size, async () => bad))
    let n = 0
    const file = await bookSource(name, size, async (...args) =>
        ++n === 2 ? new Response('changed', { status: 409 }) : get(...args))
    await assert.rejects(file.slice(block, block + 10).arrayBuffer())
    assert.deepEqual(new Uint8Array(await file.slice(block, block + 10).arrayBuffer()), data.slice(block, block + 10))
})

test('overlapping image reads share requests and respect a per-book limit', async () => {
    const { calls, get } = fixture()
    let active = 0, peak = 0
    const source = await bookSource(name, size, async (...args) => {
        peak = Math.max(peak, ++active)
        await new Promise(resolve => setImmediate(resolve))
        active--
        return get(...args)
    })
    const ranges = [[block + 8, 5 * block], [block * 2, block * 6 + 9], [block * 6, block * 8]]
    const reads = ranges.map(([a, b]) => source.slice(a, b).arrayBuffer())
    await source.prefetch(10 * block)
    const results = await Promise.all(reads)
    for (const [i, [start, end]] of ranges.entries())
        assert.deepEqual(new Uint8Array(results[i]), data.slice(start, end))
    assert.equal(peak, 3)
    assert.deepEqual(calls.sort((a, b) => a - b), Array.from({ length: 8 }, (_, i) => i * block))
})

test('prefetch ignores bad offsets, retries failures and shares the cache', async () => {
    const { calls, get } = fixture()
    let fail = false, failed = 0
    const source = await bookSource(name, size, (...args) => {
        if (fail) { failed++; return new Response(null, { status: 409 }) }
        return get(...args)
    })
    for (const at of [undefined, -2, 1.2, size, size + 8]) await source.prefetch(at)
    fail = true
    await source.prefetch(block)
    fail = false
    const value = await source.slice(block, block + 5).arrayBuffer()
    assert.equal(failed, 1)
    assert.deepEqual(new Uint8Array(value), data.slice(block, block + 5))
    await source.prefetch(size - 1)
    await source.slice(-1).arrayBuffer()
    assert.deepEqual(calls, [0, block, 20 * block])
})
