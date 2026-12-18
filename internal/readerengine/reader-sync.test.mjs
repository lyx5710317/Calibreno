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
    return { api, timers, saved, env, events, view }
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

test('a genuine click freezes one selection before reflow and polling never exports text', async () => {
    const { api, env, events, view } = await reader()
    const handlers = {}, clicks = {}
    const frameElement = { getBoundingClientRect: () => ({ top: -30, left: 40 }) }
    const range = { getBoundingClientRect: () => ({ top: 60, bottom: 80, left: 8, width: 90, height: 20 }) }
    const sel = { isCollapsed: false, rangeCount: 1, getRangeAt: () => range }
    const doc = { addEventListener: (k, f) => { handlers[k] = f },
        defaultView: { frameElement, getSelection: () => sel }, body: { contains: () => true } }
    view.lastLocation = { index: 1 }
    view.renderer = { getContents: () => [{ index: 1, doc }] }
    let button, reads = 0
    env.innerWidth = 320
    env.innerHeight = 240
    env.document.createElement = () => ({
        style: {}, offsetWidth: 60, offsetHeight: 34,
        addEventListener: (k, f) => { clicks[k] = f },
        remove() { button = null },
    })
    env.document.body.append = b => { button = b }
    env.passage = () => { reads++; return { text: 'private selection' } }
    api.snapshot(false, 'Ask AI')
    events.load({ detail: { doc } })
    handlers.selectionchange()
    assert.equal(button.textContent, 'Ask AI')
    assert.equal(button.style.top, '57px')
    clicks.click({ isTrusted: false })
    assert.equal(reads, 0)
    assert.equal(JSON.parse(api.snapshot()).selectionID, undefined)
    clicks.click({ isTrusted: true })
    assert.equal(reads, 1)
    assert.equal(button, null)
    sel.isCollapsed = true
    handlers.selectionchange()
    const snapshot = api.snapshot()
    assert.ok(!snapshot.includes('private selection'))
    const id = JSON.parse(snapshot).selectionID
    assert.ok(id > 0)
    assert.equal(api.takeSelection(id + 1), null)
    assert.equal(JSON.parse(api.takeSelection(id)).text, 'private selection')
    assert.equal(api.takeSelection(id), null)
    assert.equal(JSON.parse(api.snapshot()).selectionID, undefined)
})

test('multiple citation visits retain the original reading point until return', async () => {
    const { api, events, view } = await reader()
    const visits = []
    view.goTo = async locator => {
        visits.push(locator)
        events.relocate({ detail: { cfi: locator, fraction: 0.3 } })
        return true
    }
    await api.next()
    await api.visitCitation('epubcfi(/6/2)')
    await api.visitCitation('epubcfi(/6/4)')
    assert.equal(JSON.parse(api.snapshot()).canReturn, true)
    await api.returnFromCitation()
    await api.returnFromCitation()
    assert.deepEqual(visits, ['epubcfi(/6/2)', 'epubcfi(/6/4)', 'epubcfi(/6/8)'])
    assert.equal(JSON.parse(api.snapshot()).canReturn, false)
})
