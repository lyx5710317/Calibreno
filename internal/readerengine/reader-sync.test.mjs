import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import vm from 'node:vm'

// Run the same public commands as the WebView, with a synthetic renderer and
// local position endpoint. Keep the real navigation, timer and save queues.
async function reader() {
    const source = readFileSync(new URL('./assets/reader.js', import.meta.url), 'utf8')
        .replace(/^import .*$/gm, '')
    const saved = []
    const timers = new Set()
    const events = {}
    const view = {
        isFixedLayout: true,
        addEventListener: (name, fn) => { events[name] = fn },
        open(book) { this.book = book },
        init() {},
        goTo: async locator => !!locator,
        async next() {
            events.relocate({ detail: { cfi: 'epubcfi(/6/8)', fraction: 0.8 } })
        },
    }
    const env = {
        document: { createElement: () => view, body: { append() {} }, addEventListener() {} },
        createWheelPager: () => () => {}, makeBook: async () => ({}), restrictBookContent() {},
        setTimeout(fn) { timers.add(fn); return fn },
        clearTimeout(fn) { timers.delete(fn) },
        fetch: async (path, opts) => {
            if (path === './config.json') return { ok: true, json: async () => ({ book: 'test.epub' }) }
            assert.equal(path, './position')
            if (env.fail) return { ok: false, status: 500 }
            saved.push(JSON.parse(opts.body))
            return { ok: true }
        },
    }
    vm.runInNewContext(source, env)
    await new Promise(resolve => setImmediate(resolve))
    const api = env.calibrenoReader
    assert.equal(JSON.parse(api.snapshot()).status, 'ready')
    return { api, timers, saved, env }
}

test('sync flushes queued turns without freezing navigation or periodic saves', async () => {
    const { api, timers, saved } = await reader()
    void api.next()
    assert.equal(await api.checkpoint(), true)
    assert.equal(saved.length, 1)
    assert.equal(timers.size, 0)
    assert.equal(await api.syncPosition({ locator: 'epubcfi(/6/4)', fraction: 0.4 }), true)
    assert.equal(JSON.parse(api.snapshot()).progress, 0.4)
    await api.next()
    assert.equal(timers.size, 1)
    for (const callback of timers) callback()
    await new Promise(resolve => setImmediate(resolve))
    assert.equal(saved.length, 2)
    assert.equal(saved[1].fraction, 0.8)
    await api.next()
    assert.equal(JSON.parse(await api.finish()).status, 'ready')
    assert.equal(saved.length, 3)
    assert.equal(await api.checkpoint(), false)
})

test('failed save blocks sync and the next checkpoint retries it', async () => {
    const { api, env, saved } = await reader()
    env.fail = true
    await api.next()
    await assert.rejects(api.checkpoint(), /500/)
    env.fail = false
    assert.equal(await api.checkpoint(), true)
    assert.equal(saved.length, 1)
})
