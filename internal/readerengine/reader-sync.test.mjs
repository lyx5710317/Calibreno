import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import vm from 'node:vm'
import { bookSource } from './assets/reader-file.js'

// Run the same public commands as the WebView, with a synthetic renderer and
// local position endpoint. Keep the real navigation, timer and save queues.
async function reader(initial) {
    const source = readFileSync(new URL('./assets/reader.js', import.meta.url), 'utf8')
        .replace(/^import .*$/gm, '')
    const saved = []
    const timers = new Set()
    const events = {}
    const view = {
        isFixedLayout: true,
        addEventListener: (name, fn) => { events[name] = fn },
        open(book) { this.book = book },
        resolveCFI: () => ({ index: 0 }),
        init() {},
        goTo: async locator => !!locator,
        async next() {
            events.relocate({ detail: { cfi: 'epubcfi(/6/8)', fraction: 0.8 } })
        },
    }
    const env = {
        addEventListener(name, fn) { events[name] = fn },
        document: { createElement: () => view, body: { append() {} }, addEventListener() {} },
        createWheelPager: () => () => {}, bookSource, makeBook: async () => ({ sections: [{}] }), restrictBookContent() {},
        setTimeout(fn) { timers.add(fn); return fn },
        clearTimeout(fn) { timers.delete(fn) },
        fetch: async (path, opts) => {
            if (path === './config.json') return { ok: true, json: async () => ({ book: 'test.epub', position: initial }) }
            assert.equal(path, './position')
            if (env.fail) return { ok: false, status: 500 }
            saved.push(JSON.parse(opts.body))
            return { ok: true }
        },
    }
    view.goToFraction = async fraction => {
        events.relocate({ detail: { cfi: 'epubcfi(/6/6)', fraction } })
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
    env.document.createElementNS = env.document.createElement = () => ({
        setAttribute() {}, style: {}, offsetWidth: 60, offsetHeight: 34,
        append(child) { this.textContent = child.textContent },
        addEventListener: (k, f) => { clicks[k] = f },
        remove() { button = null },
    })
    env.document.body.append = b => { button = b }
    env.selectionSnapshot = () => { reads++; return { text: 'private selection' } }
    api.snapshot(false, 'Ask AI')
    events.load({ detail: { doc } })
    handlers.selectionchange()
    assert.equal(button.textContent, 'Ask AI')
    assert.equal(button.style.top, '58px')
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
    sel.isCollapsed = false
    api.snapshot(false, 'Ask AI', 'Note')
    handlers.selectionchange()
    assert.equal(button.textContent, 'Note')
    clicks.click({ isTrusted: true })
    const note = JSON.parse(api.snapshot())
    assert.equal(note.noteSelection, true)
    assert.equal(JSON.parse(api.takeSelection(note.selectionID)).text, 'private selection')
})

test('multiple citation visits retain the original reading point until return', async () => {
    const { api, events, view } = await reader()
    const visits = []
    view.book.sections = [{}, {}]
    view.resolveCFI = locator => ({ index: locator === 'epubcfi(/6/2)' ? 0 : 1 })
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

test('a missing text anchor cannot save a transient page or consume a previous return point', async () => {
    for (const command of ['visitNote', 'visitCitation', 'visitBookmark']) {
        const { api, events, saved, view, timers } = await reader()
        await api.next()
        const first = JSON.parse(api.snapshot()).locator
        const good = 'epubcfi(/6/2!/4/2:0)', stale = 'epubcfi(/6/4!/4/9998:0)'
        view.isFixedLayout = false
        view.book.sections = [{}, {}]
        view.renderer = { getContents: () => [{ index: 0, doc: {} }, { index: 1, doc: {} }] }
        view.resolveCFI = loc => ({
            index: loc === stale ? 1 : 0,
            anchor: () => loc === stale ? null : { startContainer: {} },
        })
        view.goTo = async loc => {
            events.relocate({ detail: { cfi: loc, fraction: loc === stale ? 0.9 : 0.3 } })
            if (loc === stale) {
                // A chapter can be mounted before its inner text position is checked.
                for (const callback of [...timers]) callback()
                await new Promise(resolve => setImmediate(resolve))
            }
            return true
        }
        await api.visitCitation(good)
        await api.checkpoint()
        await api[command](stale)
        const after = JSON.parse(api.snapshot())
        assert.equal(after.locator, good, command)
        assert.equal(after.canReturn, true)
        if (command === 'visitNote') assert.ok(after.noteEvent.invalid)
        if (command === 'visitBookmark') assert.equal(after.invalidBookmark, stale)
        if (command === 'visitCitation') assert.equal(after.citationError, 1)
        await api.checkpoint()
        assert.ok(saved.every(p => p.locator !== stale), command)
        await api.returnFromCitation()
        assert.equal(JSON.parse(api.snapshot()).locator, first)
    }
})

test('a stale saved locator falls back to a valid point, including zero progress', async () => {
    for (const fraction of [0, 0.7]) {
        const { api, saved } = await reader({ locator: 'epubcfi(/6/9998)', fraction })
        await api.checkpoint()
        assert.deepEqual(saved.at(-1), { locator: 'epubcfi(/6/6)', fraction })
    }
})

test('sync keeps the actual fallback locator when the remote chapter is missing', async () => {
    const { api, view, saved } = await reader()
    await api.next()
    await api.checkpoint()
    view.resolveCFI = () => ({ index: -1 })
    view.goTo = async () => false
    assert.equal(await api.syncPosition({ locator: 'epubcfi(/6/9998)', fraction: 0.6 }), true)
    assert.equal(JSON.parse(api.snapshot()).locator, 'epubcfi(/6/6)')
    await api.checkpoint()
    assert.deepEqual(saved.at(-1), { locator: 'epubcfi(/6/6)', fraction: 0.6 })
})

test('notes redraw on section change and only real clicks open a local mark', async () => {
    const { api, env, events, view } = await reader()
    const handlers = {}
    // Only the platform SVG and layout are fixtures. Use Foliate's drawing
    // and hit testing so a coordinate outside the range cannot open a note.
    env.document.createElementNS = () => ({
        style: {}, children: new Set(), setAttribute() {},
        append(el) { this.children.add(el) }, removeChild(el) { this.children.delete(el) },
    })
    const overlaySource = readFileSync(new URL('./assets/foliate/overlayer.js', import.meta.url), 'utf8')
    vm.runInNewContext(overlaySource.replace('export class Overlayer', 'globalThis.Overlayer = class Overlayer'), env)
    const rect = { left: 12, right: 42, top: 20, bottom: 32, width: 30, height: 12 }
    const range = { collapsed: false, startContainer: {}, getBoundingClientRect:()=>rect, getClientRects: () => [rect] }
    const mark = 'epubcfi(/6/4!/4,/2:1,/2:3)'
    const doc = {
        addEventListener: (name, f) => { handlers[name] = f },
        body: { contains: () => true },
        defaultView: { getComputedStyle: () => ({ writingMode: 'horizontal-tb' }), getSelection: () => ({ isCollapsed: true }) },
    }
    let overlayer = new env.Overlayer()
    view.book.sections = [{}, {}]
    view.renderer = { getContents: () => [{ index: 1, doc, overlayer }] }
    view.resolveCFI = value => {
        if (value === 'epubcfi(/6/8)') return { index: 0 } // original page
        if (value !== mark) throw Error('bad CFI')
        return { index: 1, anchor: () => range }
    }
    events.load({ detail: { doc } })
    api.setNoteRanges(['broken', mark])
    assert.equal(overlayer.element.children.size, 1)
    overlayer = new env.Overlayer()
    events['create-overlay']()
    await Promise.resolve()
    assert.equal(overlayer.element.children.size, 1)
    let toolbar
    env.innerHeight = 500
    env.innerWidth = 700
    env.document.createElement = () => ({
        style: {}, events: {}, children: [], remove() {}, append(child){this.children.push(child)},
        setAttribute() {}, addEventListener(k,fn){this.events[k]=fn},
    })
    env.document.body.append = el => { toolbar = el }
    doc.defaultView.frameElement = { getBoundingClientRect:()=>rect }
    api.snapshot(false, '', 'Note')
    const hit = { isTrusted: true, x: 15, y: 26 }
    handlers.click({ ...hit, isTrusted: false })
    handlers.click({ ...hit, x: 48 })
    assert.equal(JSON.parse(api.snapshot()).noteEvent, undefined)
    handlers.click(hit)
    assert.equal(JSON.parse(api.snapshot()).noteEvent,undefined)
    assert.equal(toolbar.children[0].title,'Note')
    toolbar.children[0].events.click(hit)
    const opened = JSON.parse(api.snapshot()).noteEvent
    assert.equal(opened.action,'note')
    assert.equal(opened.range, mark)
    api.setNoteRanges([])
    assert.equal(overlayer.element.children.size, 0)
    handlers.click(hit)
    assert.equal(JSON.parse(api.snapshot()).noteEvent.serial, opened.serial)
    await api.next()
    assert.equal(await api.visitNote(mark), true)
    assert.equal(JSON.parse(api.snapshot()).canReturn, true)
    await api.returnFromCitation()
    assert.equal(JSON.parse(api.snapshot()).canReturn, false)
    assert.equal(await api.visitNote('broken'), false)
    assert.ok(JSON.parse(api.snapshot()).noteEvent.invalid)
})

test('a late cloud reply cannot undo a page turn after the checkpoint', async () => {
    const { api, events, saved, view } = await reader()
    await api.next()
    await api.checkpoint()
    let jumps = 0
    view.goTo = () => { jumps++; return true }
    events.relocate({ detail: { cfi: 'epubcfi(/6/10)', fraction: 0.9 } })
    const cloud = { locator: 'epubcfi(/6/4)', fraction: 0.4 }
    assert.equal(await api.syncPosition(cloud), false)
    assert.equal(jumps, 0)
    assert.equal(JSON.parse(api.snapshot()).progress, 0.9)
    await api.checkpoint()
    assert.equal(saved.at(-1).fraction, 0.9)
    assert.equal(await api.syncPosition(cloud), true)
    assert.equal(jumps, 1)
})

test('bookmark navigation keeps a return point and requires explicit fallback', async () => {
    const { api, view, env } = await reader()
    await api.next()
    const page = JSON.parse(api.snapshot()).locator
    env.visiblePage = () => ({ text: 'A short   line.' })
    assert.equal(api.bookmarkExcerpt(page), 'A short line.')
    assert.equal(api.bookmarkExcerpt('stale'), '')
    assert.equal(api.snapshot().includes('short'), false)
    view.book.sections = [{}]
    view.resolveCFI = loc => ({ index: loc === 'expired' ? 1 : 0 })
    const jumps = []
    view.goTo = async loc => { jumps.push(loc); return true }
    view.goToFraction = async value => jumps.push(value)
    await api.visitBookmark('expired', null)
    assert.equal(JSON.parse(api.snapshot()).invalidBookmark, 'expired')
    assert.deepEqual(jumps, [])
    await api.visitBookmark('expired', 0.43)
    assert.equal(JSON.parse(api.snapshot()).canReturn, true)
    await api.returnFromCitation()
    await api.visitBookmark('epubcfi(/6/2)', null)
    await api.returnFromCitation()
    assert.deepEqual(jumps, [0.43, page, 'epubcfi(/6/2)', page])
})

test('citation highlights the exact source briefly, then returns or reports a stale location', async () => {
    const { api, view, env, timers } = await reader()
    await api.next()
    view.isFixedLayout = false
    view.book.sections = [{}]
    const jumps = [], marks = new Set()
    const doc = { body: { contains: () => true } }
    const overlayer = { add(id) { marks.add(id) }, remove(id) { marks.delete(id) } }
    view.renderer = { getContents() { return [{ index: 0, doc, overlayer }] } }
    env.Overlayer = { highlight() {} }
    view.resolveCFI = loc => ({
        index: loc === 'expired' ? 1 : 0,
        anchor: () => ({ startContainer: doc.body, commonAncestorContainer: doc.body }),
    })
    view.goTo = async loc => { jumps.push(loc); return true }
    await api.visitCitation('source', 'full range')
    assert.equal(marks.size, 1)
    await api.returnFromCitation()
    assert.equal(marks.size, 0)
    await api.visitCitation('expired')
    assert.equal(JSON.parse(api.snapshot()).citationError, 1)
    assert.deepEqual(jumps, ['source', 'epubcfi(/6/8)'])
    assert.equal(timers.size, 1) // only the normal automatic position save
})

test('book quote scans support cancellation and supersession without cancelling evidence searches', async () => {
    const { api, env, timers } = await reader()
    const scans = []
    env.findBookQuotes = (view, quotes, cancelled) => new Promise(resolve => scans.push({ resolve, cancelled }))
    const first = api.matchQuotes(1, ['第一次核对短引'])
    api.cancelSearch(1)
    api.cancelQuotes(2)
    assert.equal(scans[0].cancelled(), false)
    const second = api.matchQuotes(2, ['第二次核对短引'])
    assert.equal(await first, null)
    assert.equal(scans[0].cancelled(), true)
    api.cancelQuotes(2)
    assert.equal(await second, null)
    assert.equal(scans[1].cancelled(), true)
    const third = api.matchQuotes(3, ['第三次核对短引'])
    const hit = { index: 0, text: '第三次核对短引', locator: 'start', range: 'exact' }
    scans[2].resolve([hit])
    assert.deepEqual(JSON.parse(await third), [hit])
    assert.equal(timers.size, 0)
    const timeout = api.matchQuotes(4, ['超时应结束查找'])
    for (const callback of timers) callback()
    assert.equal(await timeout, null)
    assert.equal(scans[3].cancelled(), true)
    assert.equal(timers.size, 0)
    const closing = api.matchQuotes(5, ['关闭阅读器应立即取消'])
    await api.finish()
    assert.equal(await closing, null)
    assert.equal(scans[4].cancelled(), true)
})

test('an unresponsive quotation document does not lock the page turn queue', async () => {
    const { api, view, timers, env } = await reader()
    view.isFixedLayout = false
    view.book.sections = [{ createDocument: () => new Promise(() => {}) }]
    env.cleanDocument = doc => doc
    const jump = api.visitQuote('start', 'exact', '他听见三次鸣笛。')
    const turn = api.next()
    await new Promise(resolve => setImmediate(resolve))
    for (const callback of timers) callback()
    await Promise.all([jump, turn])
    const after = JSON.parse(api.snapshot())
    assert.equal(after.citationError, 1)
    assert.equal(after.canReturn, false)
    assert.equal(after.progress, 0.8)
})

test('book quotes verify before moving, recheck mounted text and keep the original return point', async () => {
    const { api, view, env } = await reader()
    await api.next()
    const original = JSON.parse(api.snapshot()).locator
    const excerpt = '他听见三次鸣笛。'
    const detached = { value: excerpt }
    const mounted = { value: excerpt }
    const jumps = [], marks = new Map()
    view.isFixedLayout = false
    view.book.sections = [{ createDocument: async () => detached }]
    view.resolveCFI = () => ({ index: 0, anchor: () => ({ startContainer: {} }) })
    view.goTo = async locator => { jumps.push(locator); return true }
    env.cleanDocument = doc => doc
    env.quoteRange = (_, doc, index, loc, span, text) =>
        index === 0 && loc === 'start' && span === 'exact' && text === doc.value ? { doc } : null
    env.Overlayer = { highlight() {} }
    const overlayer = { add(id, range) { marks.set(id, range.doc) }, remove(id) { marks.delete(id) } }
    view.renderer = { getContents: () => [{ index: 0, doc: mounted, overlayer }] }
    await api.visitQuote('start', 'exact', '他听见两次鸣笛。')
    assert.deepEqual(jumps, [])
    assert.equal(JSON.parse(api.snapshot()).citationError, 1)
    mounted.value = '文字发生变化'
    await api.visitQuote('start', 'exact', excerpt)
    assert.deepEqual(jumps, ['start', original])
    assert.equal(JSON.parse(api.snapshot()).canReturn, false)
    assert.equal(JSON.parse(api.snapshot()).citationError, 2)
    assert.equal(marks.size, 0)
    mounted.value = excerpt
    await api.visitQuote('start', 'exact', excerpt)
    assert.equal(marks.get('calibreno-citation'), mounted)
    assert.equal(JSON.parse(api.snapshot()).canReturn, true)
    await api.returnFromCitation()
    assert.equal(marks.size, 0)
    assert.equal(JSON.parse(api.snapshot()).canReturn, false)
    assert.deepEqual(jumps, ['start', original, 'start', original])
})

test('selection can annotate without an assistant button in Lite', async () => {
    const { api, env, events, view } = await reader()
    const element = () => ({
        events: {}, children: [], style: {}, remove() {}, setAttribute(k,v){this[k]=v},
        append(child) { this.children.push(child) },
        addEventListener(name, fn) { this.events[name] = fn },
    })
    const rect = { top: 30, left: 42, width: 120, height: 18 }
    const doc = element()
    doc.body = { contains: () => true }
    doc.defaultView = {
        frameElement: { getBoundingClientRect: () => rect },
        getSelection: () => ({
            rangeCount: 1, isCollapsed: false,
            getRangeAt: () => ({ getBoundingClientRect: () => rect }),
        }),
    }
    view.lastLocation = { index: 0 }
    view.renderer = { getContents: () => [{ index: 0, doc }] }
    env.innerHeight = 640
    env.innerWidth = 800
    env.document.createElementNS = env.document.createElement = element
    env.document.body = element()
    env.selectionSnapshot = () => ({ text: 'selected' })
    events.load({ detail: { doc } })
    api.snapshot(false, '', 'Note')
    doc.events.selectionchange()
    const menu = env.document.body.children.at(-1)
    assert.deepEqual(menu.children.map(x => x.title), ['Note'])
    menu.children[0].events.click({ isTrusted: true })
    const state = JSON.parse(api.snapshot())
    assert.equal(state.noteSelection, true)
    assert.equal(JSON.parse(api.takeSelection(state.selectionID)).text, 'selected')
    api.snapshot(false, 'Ask', 'Note')
    doc.events.selectionchange()
    assert.deepEqual(env.document.body.children.at(-1).children.map(x => x.title), ['Ask', 'Note'])
    api.snapshot(false, '', {note:'Note',highlight:'Highlight',underline:'Underline',copy:'Copy',more:'More',colors:['Yellow','Green','Blue','Orange','Purple'],clear:'Remove'})
    doc.events.selectionchange()
    const list = env.document.body.children.at(-1).children
    assert.deepEqual(list.slice(0,4).map(b=>b.title), ['Copy','Highlight','Underline','Note'])
    const trusted = {isTrusted:true}
    const palette = list.at(-1)
    assert.equal(palette.hidden,true)
    list[1].events.click(trusted)
    assert.equal(palette.hidden,false)
    assert.equal(palette.children.length,5)
    list[2].events.click(trusted)
    assert.equal(list[2]['aria-pressed'],'true')
    list[1].events.click(trusted)
    palette.children[1].events.click({isTrusted:false})
    assert.equal(JSON.parse(api.snapshot()).selectionID,undefined)
    palette.children[1].events.click(trusted)
    const selected=JSON.parse(api.snapshot())
    assert.equal(selected.selectionColor,'green')
    assert.equal(selected.selectionAction,'highlight')
    assert.equal(JSON.parse(api.takeSelection(selected.selectionID)).text,'selected')
})

test('style updates repaint the same CFI and retain default legacy underlines', async () => {
    const { api, env, view } = await reader()
    const calls = []
    const overlayer = { add(id, range, draw, args) { calls.push([id, draw, args.color]) }, remove(id) { calls.push([id]) } }
    const doc = { body: { contains: () => true }, defaultView: { getComputedStyle: () => ({ writingMode: 'horizontal-tb' }) } }
    view.renderer = { getContents: () => [{ index: 0, doc, overlayer }] }
    view.resolveCFI = () => ({ index: 0, anchor: () => ({ collapsed: false }) })
    env.Overlayer = { highlight: 'bright', underline: 'line' }
    api.setNoteRanges(['old'])
    assert.deepEqual(calls[0], ['old', 'line', '#526ce1'])
    const style = {range:'old',style:'highlight',color:'green'}
    api.setNoteRanges([style])
    api.setNoteRanges([style])
    assert.deepEqual(calls.slice(1), [['old'],['old','bright','#40b778']])
    api.setNoteRanges([])
    assert.deepEqual(calls.at(-1), ['old'])
})

test('sidebar resizing keeps the exact location without saving each newly visible spread', async () => {
    const { api, view, events, saved, timers } = await reader()
    view.isFixedLayout = false
    const location = 'epubcfi(/6/2!/4/112/1:35)'
    events.relocate({ detail: { cfi: location, fraction: 0.31, reason: 'page' } })
    await api.checkpoint()
    for (const fraction of [0.27, 0.3, 0.28]) {
        events.resize()
        events.relocate({ detail: { cfi: 'epubcfi(/6/2!/4/98)', fraction, reason: 'anchor' } })
        const current = JSON.parse(api.snapshot())
        assert.equal(current.locator, location)
        assert.equal(current.progress, 0.31)
    }
    assert.equal(timers.size, 0)
    assert.equal(saved.length, 1)
    events.relocate({ detail: { cfi: 'epubcfi(/6/4)', fraction: 0.42, reason: 'scroll' } })
    await api.checkpoint()
    assert.equal(saved.length, 2)
    assert.equal(saved[1].fraction, 0.42)
})

test('prefetch follows chapter direction, skips non-linear sections and stops on close', async () => {
    const { api, timers, events, view } = await reader()
    const warmed = []
    view.book.sections = [0, 1, 2, 3].map(i => ({
        linear: i === 1 ? 'no' : 'yes', prefetch() { warmed.push(i) },
    }))
    const move = index => events.relocate({ detail: { index, fraction: index / 4 } })
    move(0)
    for (const callback of timers) callback()
    move(3)
    move(2)
    for (const callback of timers) callback()
    move(0)
    await api.finish()
    for (const callback of timers) callback()
    assert.deepEqual(warmed, [2, 0])
})

test('a mismatched return target preserves the original location for retry', async () => {
    const { api, view } = await reader()
    await api.next()
    view.book.sections = [{}, {}]
    view.resolveCFI = locator => ({ index: locator === 'mark' ? 1 : 0 })
    view.lastLocation = { index: 1 }
    assert.equal(await api.visitNote('mark'), true)
    await api.returnFromCitation()
    assert.equal(JSON.parse(api.snapshot()).canReturn, true)
    assert.equal(JSON.parse(api.snapshot()).citationError, 1)
    view.lastLocation = { index: 0 }
    await api.returnFromCitation()
    assert.equal(JSON.parse(api.snapshot()).canReturn, false)
})

test('closing waits for queued navigation and disposes the final book only once', async () => {
    const { view, api, saved } = await reader()
    const calls = []
    view.close = () => calls.push(['close', saved.length])
    view.book.destroy = () => calls.push(['destroy', saved.length])
    void api.next()
    const [a, b] = await Promise.all([api.finish(), api.finish()])
    assert.equal(a, b)
    assert.equal(JSON.parse(a).progress, 0.8)
    assert.deepEqual(calls, [['close', 1], ['destroy', 1]])
    assert.equal(view.book, null)
})
