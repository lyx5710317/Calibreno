import { makeBook } from './foliate/view.js'
import { Overlayer } from './foliate/overlayer.js'
import { restrictBookContent } from './book-content.js'
import { canScrollInside, createWheelPager } from './reader-wheel.js'
import { findEvidence, withinReadBoundary } from './reader-search.js'
import { passage, selectionSnapshot, visiblePage } from './reader-passage.js'

const view = document.createElement('foliate-view')
document.body.append(view)

let state = 'starting'
let error = ''
let toc = []
let position = null
let pendingPosition = null
let checkpointPosition
let saving = null
let saveTimer = null
let finishing = null
let fontSize = 100
let pageMode = 'single'
let writingMode = 'original'
let canSetWritingMode = false
let reflowing = false
let layoutAnchor = null
let activeHref = ''
let rightToLeft = false
let navigation = Promise.resolve()
let turningWithKeyboard = false
let returnPoint = ''
let askLabel = ''
let selectionID = 0
let pendingSelection = null
let selectionMenu = null
let noteLabel = ''
let noteRanges = new Set()
let noteEvent
let noteSerial = 0
let searchID

async function request(path, options) {
    const response = await fetch(path, options)
    if (!response.ok) throw new Error(`Reader request failed (${response.status})`)
    return response
}

function tableOfContents(items) {
    const chapters = []
    const stack = [{ items, index: 0 }]
    while (stack.length) {
        const group = stack.at(-1)
        if (group.index >= group.items.length) {
            stack.pop()
            continue
        }
        const item = group.items[group.index++]
        if (typeof item?.label !== 'string') continue
        chapters.push({
            label: item.label,
            href: typeof item.href === 'string' ? item.href : '',
            depth: stack.length - 1,
        })
        if (item.subitems?.length) stack.push({ items: item.subitems, index: 0 })
    }
    return chapters
}

function writePosition() {
    if (!saving && pendingPosition) {
        const newest = pendingPosition
        pendingPosition = null
        saving = request('./position', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(newest),
        }).catch(err => {
            pendingPosition ??= newest
            throw err
        }).finally(() => { saving = null })
    }
    return saving ?? Promise.resolve()
}

function schedulePositionSave() {
    if (saveTimer !== null || finishing) return
    // Coalesce rapid scroll events while still saving periodically during a long gesture.
    saveTimer = setTimeout(() => {
        saveTimer = null
        const scheduled = pendingPosition
        void writePosition().then(() => {
            if (pendingPosition) schedulePositionSave()
        }).catch(err => {
            console.warn('Could not save reading position', err)
            if (pendingPosition && pendingPosition !== scheduled) schedulePositionSave()
        })
    }, 350)
}

view.addEventListener('relocate', ({ detail }) => {
    selectionMenu?.remove()
    const fraction = Number.isFinite(detail.fraction)
        ? Math.min(1, Math.max(0, detail.fraction))
        : 0
    if (!reflowing && detail.reason !== 'anchor') layoutAnchor = null
    position = layoutAnchor ?? { locator: detail.cfi ?? '', fraction }
    activeHref = detail.tocItem?.href ?? ''
    // Initialization can relocate more than once while resolving a saved CFI.
    if (state === 'ready' && !reflowing) savePosition()
})

function savePosition() {
    if (!position?.locator) return
    pendingPosition = position
    schedulePositionSave()
}

view.addEventListener('external-link', event => event.preventDefault())

function keyboard(event) {
    if (state !== 'ready' || event.defaultPrevented || event.altKey ||
        event.target?.closest?.('a, button, input, textarea')) return
    if (event.ctrlKey || event.metaKey) {
        if (view.isFixedLayout) return
        switch (event.key) {
            case '+':
            case '=': changeFont(10); break
            case '-': changeFont(-10); break
            case '0': setFontSize(100); break
            default: return
        }
        event.preventDefault()
        return
    }
    let turn
    switch (event.key) {
        case 'ArrowLeft': turn = () => rightToLeft ? view.next() : view.prev(); break
        case 'ArrowRight': turn = () => rightToLeft ? view.prev() : view.next(); break
        case 'ArrowUp':
        case 'PageUp': turn = () => view.prev(); break
        case 'ArrowDown':
        case 'PageDown': turn = () => view.next(); break
        case ' ': turn = event.shiftKey ? () => view.prev() : () => view.next(); break
        default: return
    }
    event.preventDefault()
    if (turningWithKeyboard) return
    turningWithKeyboard = true
    void navigate(turn).catch(err => console.warn('Could not turn the page', err))
        .finally(() => { turningWithKeyboard = false })
}

const turnWithWheel = direction => navigate(() => direction > 0 ? view.next() : view.prev())
const wheel = createWheelPager({
    isEnabled: () => state === 'ready' && !reflowing && !view.renderer?.scrolled,
    turn: turnWithWheel,
})
const chapterEdgeWheel = createWheelPager({
    isEnabled: () => state === 'ready' && !reflowing && view.renderer?.scrolled,
    turn: turnWithWheel,
})

function handleWheel(event) {
    if (!view.renderer?.scrolled) {
        wheel(event)
        return
    }
    if (state !== 'ready' || reflowing || event.defaultPrevented || event.ctrlKey ||
        event.metaKey || event.shiftKey) return
    const mode = event.deltaMode
    const { deltaX, deltaY } = event
    if (!Number.isFinite(deltaY) || !deltaY || Math.abs(deltaX) > Math.abs(deltaY) ||
        canScrollInside(event, Math.sign(deltaY))) return
    const pixels = deltaY * (mode === 1 ? 16 : mode === 2 ? view.renderer.size : 1)
    if (view.renderer.scrollByWheel(pixels)) {
        if (event.cancelable) event.preventDefault()
    } else {
        chapterEdgeWheel(event)
    }
}

function bindInput(doc) {
    doc.addEventListener('keydown', keyboard)
    doc.addEventListener('wheel', handleWheel, { passive: false })
}

bindInput(document)
// Only original book ranges cross this bridge. Notes, generated text,
// user reflections and record identifiers stay in the native store.
function paintNotes() {
    for (const { index, doc, overlayer } of view.renderer?.getContents() ?? []) {
        if (!overlayer || !doc) continue
        for (const value of noteRanges) {
            try {
                const resolved = view.resolveCFI(value)
                if (resolved?.index !== index) continue
                const range = resolved.anchor(doc)
                if (range?.collapsed || !doc.body.contains(range?.commonAncestorContainer)) continue
                const writingMode = doc.defaultView.getComputedStyle(doc.body).writingMode
                overlayer.add(value, range, Overlayer.underline, { color: '#526ce1', writingMode })
            } catch { /* A stale anchor must not stop the other notes. */ }
        }
    }
}

function setNoteRanges(ranges) {
    const next = new Set(ranges)
    if (next.size === noteRanges.size && ranges.every(value => noteRanges.has(value))) return
    for (const { overlayer } of view.renderer?.getContents() ?? []) {
        if (!overlayer) continue
        for (const old of noteRanges) overlayer.remove(old)
    }
    noteRanges = next
    paintNotes()
}

view.addEventListener('create-overlay', () => Promise.resolve().then(paintNotes))

// Selection actions live in the trusted viewport, outside the book iframe.
// Only a real click reads text. Selection changes just position the menu.
function bindSelection(doc) {
    doc.addEventListener('click', event => {
        if (!event.isTrusted || !noteRanges.size || !doc.defaultView.getSelection()?.isCollapsed) return
        const content = view.renderer?.getContents()?.find(x => x.doc === doc)
        const [value] = content?.overlayer?.hitTest(event) ?? []
        if (noteRanges.has(value)) noteEvent = { serial: ++noteSerial, range: value }
    })
    const hide = () => selectionMenu?.remove()
    doc.addEventListener('pointerdown', hide)
    doc.addEventListener('keydown', event => {
        if (event.key === 'Escape') hide()
    })
    doc.addEventListener('selectionchange', () => {
        const active = view.renderer?.getContents()?.find(x => x.index === view.lastLocation?.index)
        if (active?.doc !== doc) return
        hide()
        const sel = doc.defaultView.getSelection()
        if (!askLabel || state !== 'ready' || reflowing || !sel?.rangeCount || sel.isCollapsed) return
        const range = sel.getRangeAt(0)
        if (!doc.body.contains(range.commonAncestorContainer)) return
        const rect = range.getBoundingClientRect()
        const frame = doc.defaultView.frameElement?.getBoundingClientRect()
        if (!frame || (!rect.width && !rect.height)) return
        const button = document.createElement('div')
        button.className = 'ask-selection'
        const add = (label, note) => {
            const action = document.createElement('button')
            action.textContent = label
            action.addEventListener('pointerdown', e => e.preventDefault())
            action.addEventListener('mousedown', e => e.preventDefault())
            action.addEventListener('click', event => {
                if (!event.isTrusted || state !== 'ready' || reflowing || button !== selectionMenu) return
                const selected = selectionSnapshot(view)
                pendingSelection = { id: ++selectionID, value: selected, note }
                hide()
            })
            button.append(action)
        }
        add(askLabel, false)
        if (noteLabel) add(noteLabel, true)
        selectionMenu = button
        document.body.append(button)
        const x = frame.left + rect.left + (rect.width - button.offsetWidth) / 2
        const above = frame.top + rect.top - button.offsetHeight - 7
        const y = above >= 6 ? above : frame.top + rect.bottom + 7
        button.style.left = Math.max(6, Math.min(innerWidth - button.offsetWidth - 6, x)) + 'px'
        button.style.top = Math.max(6, Math.min(innerHeight - button.offsetHeight - 6, y)) + 'px'
    })
}
view.addEventListener('load', ({ detail }) => {
    bindInput(detail.doc)
    bindSelection(detail.doc)
})

function validPageMode(mode) {
    return ['single', 'double', 'scroll'].includes(mode)
}

function validWritingMode(mode) {
    return ['original', 'horizontal', 'vertical'].includes(mode)
}

function readerStyles(size, writing) {
    const font = size === 100 ? '' :
        `html { font-size: ${size}% !important; } body { font-size: 1rem !important; }`
    if (writing === 'original') return font
    const cssMode = writing === 'vertical' ? 'vertical-rl' : 'horizontal-tb'
    return `${font}\nhtml, body { writing-mode: ${cssMode} !important; }`
}

function currentTextPosition() {
    view.renderer?.flushWheelPosition?.()
    if (layoutAnchor) return layoutAnchor
    const { range, index } = view.lastLocation ?? {}
    if (!range || index == null || !position) return position
    const point = range.cloneRange()
    point.collapse(true)
    return { ...position, locator: view.getCFI(index, point) }
}

function applyDirection() {
    rightToLeft = writingMode === 'vertical' || (writingMode === 'original' && view.book.dir === 'rtl')
}

async function reflow({ size = fontSize, mode = pageMode, writing = writingMode }) {
    if (state !== 'ready' || view.isFixedLayout) return
    if (size === fontSize && mode === pageMode && writing === writingMode) return
    const anchor = currentTextPosition()
    const target = anchor?.locator ? view.resolveNavigation(anchor.locator) : null
    if (!target) return
    reflowing = true
    layoutAnchor = anchor
    wheel.reset()
    chapterEdgeWheel.reset()
    try {
        await view.renderer.setReaderLayout(mode, readerStyles(size, writing), target)
        fontSize = size
        pageMode = mode
        writingMode = writing
        applyDirection()
        savePosition()
    } finally {
        reflowing = false
    }
}

function changeLayout(layout) {
    return navigate(() => reflow(layout())).catch(err => console.warn('Could not change reading layout', err))
}

function setFontSize(size) {
    if (!Number.isFinite(size)) return
    return changeLayout(() => ({ size: Math.min(200, Math.max(70, Math.round(size))) }))
}

function changeFont(delta) {
    return changeLayout(() => ({ size: Math.min(200, Math.max(70, fontSize + delta)) }))
}

function setPageMode(mode) {
    if (validPageMode(mode)) return changeLayout(() => ({ mode }))
}

function setWritingMode(writing) {
    if (canSetWritingMode && validWritingMode(writing)) return changeLayout(() => ({ writing }))
}

function navigate(action) {
    if (finishing) return finishing
    const task = navigation.catch(() => {}).then(action)
    navigation = task
    return task
}

async function flushPosition() {
    view.renderer?.flushWheelPosition?.()
    clearTimeout(saveTimer)
    saveTimer = null
    // Retry the newest position if an earlier background write failed.
    await saving?.catch(() => {})
    do {
        await writePosition()
    } while (pendingPosition)
}

// Sync must wait for page turns and fail on write errors, while leaving the
// navigation queue and periodic saving active for the rest of this session.
function checkpoint() {
    if (finishing || state !== 'ready') return false
    return navigate(async () => {
        await flushPosition()
        checkpointPosition = position
        return true
    })
}

function finish() {
    finishing ??= navigation.catch(() => {}).then(flushPosition)
        .catch(err => console.warn('Could not save reading position', err)).then(() => snapshot(false))
    return finishing
}

async function restore(saved) {
    if (saved?.locator) {
        try {
            const target = await view.goTo(saved.locator)
            if (target && position?.locator) {
                position = layoutAnchor = saved
                return
            }
        } catch (err) {
            console.warn('Could not restore the saved locator', err)
        }
    }
    if (saved?.fraction > 0) {
        try {
            await view.goToFraction(saved.fraction)
            if (position?.locator) return
        } catch (err) {
            console.warn('Could not restore the saved reading fraction', err)
        }
    }
    await view.init({ showTextStart: true })
}

async function start() {
    const config = await (await request('./config.json')).json()
    const book = await makeBook(config.book)
    restrictBookContent(book)
    await view.open(book)
    if (!view.isFixedLayout) {
        canSetWritingMode = config.book.endsWith('.epub') && ['zh', 'ja'].includes(view.language.locale?.language)
        if (Number.isFinite(config.fontSize)) fontSize = Math.min(200, Math.max(70, Math.round(config.fontSize)))
        if (validPageMode(config.pageMode)) pageMode = config.pageMode
        if (canSetWritingMode && validWritingMode(config.writingMode)) writingMode = config.writingMode
        await view.renderer.setReaderLayout(pageMode, readerStyles(fontSize, writingMode))
    }
    toc = tableOfContents(book.toc ?? [])
    applyDirection()
    await restore(config.position)
    state = 'ready'
}

function snapshot(includeTOC, label, annotate) {
    if (typeof annotate === 'string') noteLabel = annotate
    if (typeof label === 'string') askLabel = label
    return JSON.stringify({
        status: state, error, toc: includeTOC && state === 'ready' ? toc : undefined,
        noteEvent, noteSelection: pendingSelection?.note,
        progress: position?.fraction, selectionID: pendingSelection?.id, canReturn: !!returnPoint,
        fontSize, fixedLayout: view.isFixedLayout, activeHref, rightToLeft,
        pageMode, writingMode, canSetWritingMode, doubleSpread: !!view.renderer?.doubleSpread,
    })
}

globalThis.calibrenoReader = Object.freeze({
    snapshot,
    checkpoint,
    setNoteRanges,
    visitNote: locator => navigate(async () => {
        try {
            const previous = position?.locator
            const resolved = view.resolveCFI(locator)
            if (view.book.sections[resolved?.index] && await view.goTo(locator)) {
                const content = view.renderer.getContents().find(x => x.index === resolved.index)
                if (content?.doc && resolved.anchor(content.doc)?.startContainer) {
                    returnPoint ||= previous || ''
                    return true
                }
            }
        } catch { /* report an invalid location without altering the note */ }
        noteEvent = { serial: ++noteSerial, invalid: true }
        return false
    }),
    takeSelection: id => {
        if (!pendingSelection || id !== pendingSelection.id) return null
        const { value } = pendingSelection
        pendingSelection = null
        return JSON.stringify(value)
    },
    visitCitation: locator => navigate(async () => {
        const previous = position?.locator
        if (await view.goTo(locator)) returnPoint ||= previous || ''
    }),
    returnFromCitation: () => navigate(async () => {
        if (returnPoint && await view.goTo(returnPoint)) returnPoint = ''
    }),
    searchBook: async (id, terms, whole) => {
        if (state !== 'ready' || reflowing || finishing) return null
        searchID = id
        const cancelled = () => searchID !== id || state !== 'ready' || !!finishing
        const result = await findEvidence(view, terms, whole, cancelled)
        return cancelled() ? null : JSON.stringify(result)
    },
    cancelSearch: id => { if (searchID === id) searchID = undefined },
    withinReadBoundary: locator => state === 'ready' && !reflowing && !finishing &&
        withinReadBoundary(view, locator),
    visiblePage: () => JSON.stringify(state === 'ready' && !reflowing ? visiblePage(view) : null),
    passage: (chapter, part) => {
        if (state !== 'ready' || reflowing) return null
        return JSON.stringify(!chapter && part === 0 ? selectionSnapshot(view) :
            passage(view, chapter, part, undefined, toc))
    },
    locations: points => JSON.stringify(points.map(point => {
        if (!point) return null
        try {
            const { index } = view.resolveCFI(point.locator)
            if (!Number.isInteger(index) || !view.book.sections[index]) return null
            const label = view.lastLocation?.index === index ? view.lastLocation.tocItem?.label : ''
            return { section: index + 1, title: label ?? '' }
        } catch { return null }
    })),
    syncPosition: saved => navigate(async () => {
        // A delayed cloud response must never jump over a newer local
        // turn, including a turn still waiting for the debounce timer.
        view.renderer?.flushWheelPosition?.()
        if (position !== checkpointPosition || pendingPosition || saving) return false
        checkpointPosition = undefined
        reflowing = true
        try {
            const target = await view.goTo(saved.locator)
            if (!target) await view.goToFraction(saved.fraction)
            position = layoutAnchor = saved
            return true
        } finally {
            reflowing = false
        }
    }),
    next: () => navigate(() => view.next()),
    prev: () => navigate(() => view.prev()),
    goTo: href => navigate(() => view.goTo(href)),
    setFontSize,
    changeFont,
    setPageMode,
    setWritingMode,
    nativeWheel: input => handleWheel(input),
    finish,
})

void start().catch(err => {
    error = err instanceof Error ? err.message : String(err)
    state = 'error'
})
