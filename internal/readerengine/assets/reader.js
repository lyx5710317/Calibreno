import { makeBook } from './foliate/view.js'
import { Overlayer } from './foliate/overlayer.js'
import { cleanDocument, restrictBookContent } from './book-content.js'
import { bookSource } from './reader-file.js'
import { canScrollInside, createWheelPager } from './reader-wheel.js'
import { findInBook, searchRange, findBookQuotes, findEvidence, quoteRange, rangesRead, withinReadBoundary } from './reader-search.js'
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
let lastSection
let warmTimer
let activeHref = ''
let rightToLeft = false
let navigation = Promise.resolve()
let turningWithKeyboard = false
let returnPoint = ''
let invalidBookmark = ''
let citationError = 0
let clearCitation
let askLabel = ''
let selectionID = 0
let pendingSelection = null
let selectionMenu = null
let noteLabel = ''
const annotationColor = '#526ce1'
let noteRanges = new Map()
let markLabels
const chosenColors = { highlight: null, underline: null }
const markPalette = { yellow: '#e8b528', green: '#40b778', blue: '#5d87ef', orange: '#ef8b42', purple: '#af80e8' }
function setMarkColor(kind, color) {
    if (Object.hasOwn(chosenColors, kind) && Object.hasOwn(markPalette, color)) chosenColors[kind] = color
}
function markNotice(text) {
    const notice = document.createElement('div')
    notice.className = 'mark-notice'
    notice.textContent = text
    document.body.append(notice)
    setTimeout(() => notice.remove(), 2600)
}
let noteEvent
let noteSerial = 0
let findRequest = 0
let findStep = 0
let findStepID = 0
let findID
let searchID
let quoteScan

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

// A different column count can put earlier text at the top of the new
// spread. Keep the pre-resize CFI until an actual scroll or navigation.
// The paginator reuses its own DOM anchor to keep that text in view.
globalThis.addEventListener('resize', () => {
    if (state !== 'ready' || reflowing || view.isFixedLayout || finishing) return
    view.renderer?.flushWheelPosition?.()
    if (position?.locator) layoutAnchor ??= position
})

// Follow the last direction of travel. Delay speculation until reflow and
// rapid TOC jumps settle, and skip non-linear spine items such as footnotes.
function warmAdjacent(index) {
    if (!Number.isInteger(index) || index === lastSection) return
    const direction = index < lastSection ? -1 : 1
    lastSection = index
    clearTimeout(warmTimer)
    if (finishing) return
    const sections = view.book.sections
    let next = index + direction
    while (sections[next]?.linear === 'no') next += direction
    if (!sections[next]?.prefetch) return
    warmTimer = setTimeout(() => {
        if (!finishing && lastSection === index) void sections[next].prefetch()
    }, 45)
}

view.addEventListener('relocate', ({ detail }) => {
    selectionMenu?.remove()
    const fraction = Number.isFinite(detail.fraction)
        ? Math.min(1, Math.max(0, detail.fraction))
        : 0
    const crossed = Number.isInteger(detail.index) && lastSection != null && detail.index !== lastSection
    if (!reflowing && (crossed || detail.reason !== 'anchor')) layoutAnchor = null
    warmAdjacent(detail.index)
    const previous = position
    position = layoutAnchor ?? { locator: detail.cfi ?? '', fraction }
    activeHref = detail.tocItem?.href ?? ''
    // Initialization can relocate more than once while resolving a saved CFI.
    if (state === 'ready' && !reflowing && position !== previous) savePosition()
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
    if (event.key === 'F3' && !view.isFixedLayout) {
        findStep = event.shiftKey ? -1 : 1
        findStepID++
        event.preventDefault()
        return
    }
    if (event.ctrlKey || event.metaKey) {
        if (view.isFixedLayout) return
        switch (event.key) {
            case 'F':
            case 'f': findRequest++; break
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
        for (const [value, style] of noteRanges) {
            try {
                const resolved = view.resolveCFI(value)
                if (resolved?.index !== index) continue
                const range = resolved.anchor(doc)
                if (range?.collapsed || !doc.body.contains(range?.commonAncestorContainer)) continue
                const writingMode = doc.defaultView.getComputedStyle(doc.body).writingMode
                const [kind, name] = style.split('/')
                const color = Object.hasOwn(markPalette, name) ? markPalette[name] : annotationColor
                const draw = kind === 'highlight' ? Overlayer.highlight : Overlayer.underline
                overlayer.add(value, range, draw, { color, writingMode })
            } catch { /* A stale anchor must not stop the other notes. */ }
        }
    }
}

function setNoteRanges(ranges) {
    const next = new Map()
    for (const mark of ranges) {
        const key = typeof mark === 'string' ? mark : mark.range
        if (!next.has(key)) next.set(key, (mark.style || 'underline') + '/' + (mark.color || ''))
    }
    if (next.size === noteRanges.size && [...next].every(([k, v]) => noteRanges.get(k) === v)) return
    for (const { overlayer } of view.renderer?.getContents() ?? []) {
        if (!overlayer) continue
        for (const old of noteRanges.keys()) overlayer.remove(old)
    }
    noteRanges = next
    paintNotes()
}

view.addEventListener('create-overlay', () => Promise.resolve().then(paintNotes))

// Selection actions live in the trusted viewport, outside the book iframe.
// Only a real click reads text. Selection changes just position the menu.
const selectionIcons = {
    copy: 'M9 9h12v12H9z M15 6V3H3v12h3',
    highlight: 'm10 17-4-4 9-10 6 6-10 9-1-1ZM3 21l2-5 3 3Z',
    underline: 'M6 3v7a6 6 0 0 0 12 0V3M4 21h16',
    note: 'M4 16 17 3a2.8 2.8 0 0 1 4 4L8 20l-5 1 1-5ZM15 5l4 4M13 21h8',
    ask: 'M4 3h16q2 0 2 2v11q0 2-2 2H8l-6 4V5q0-2 2-2ZM12 7l1 2.5 2.5 1-2.5 1-1 2.5-1-2.5-2.5-1 2.5-1Z',
}
function selectionIcon(kind) {
    const ns = 'http://www.w3.org/2000/svg'
    const svg = document.createElementNS(ns, 'svg')
    svg.setAttribute('aria-hidden', 'true')
    svg.setAttribute('viewBox', '0 0 24 24')
    const path = document.createElementNS(ns, 'path')
    path.setAttribute('d', selectionIcons[kind])
    svg.append(path)
    return svg
}

function bindSelection(doc) {
    const hide = () => {
        selectionMenu?.remove()
        selectionMenu = null
    }
    doc.addEventListener('pointerdown', hide)
    doc.addEventListener('keydown', event => {
        if (event.key === 'Escape') hide()
    })
    doc.addEventListener('click', event => {
        if (!event.isTrusted || !noteRanges.size || !doc.defaultView.getSelection()?.isCollapsed) return
        const content = view.renderer?.getContents()?.find(x => x.doc === doc)
        const [value, range] = content?.overlayer?.hitTest(event) ?? []
        if (range && noteRanges.has(value)) show(range, value)
    })
    doc.addEventListener('selectionchange', () => {
        const active = view.renderer?.getContents()?.find(x => x.index === view.lastLocation?.index)
        if (active?.doc !== doc) return
        const sel = doc.defaultView.getSelection()
        if (!sel?.rangeCount || sel.isCollapsed) {
            if (!selectionMenu?.existingMark) hide()
            return
        }
        show(sel.getRangeAt(0))
    })
    function show(range, mark) {
        hide()
        if ((!askLabel && !noteLabel) || state !== 'ready' || reflowing) return
        if (!doc.body.contains(range.commonAncestorContainer)) return
        const rect = range.getBoundingClientRect()
        const frame = doc.defaultView.frameElement?.getBoundingClientRect()
        if (!frame || (!rect.width && !rect.height)) return
        const button = document.createElement('div')
        button.className = 'ask-selection'
        button.existingMark = mark
        const [original, color] = (noteRanges.get(mark) || '').split('/')
        let style = original
        const pickers = new Map(), dots = new Map()
        const palette = document.createElement('div')
        palette.className = 'mark-palette'
        palette.hidden = true
        function layout() {
            palette.hidden = !style
            for (const [kind, el] of pickers) el.setAttribute('aria-pressed', String(kind === style))
            const current = style === original && color ? color : chosenColors[style]
            for (const [name, el] of dots) el.setAttribute('aria-pressed', String(name === current))
            const x = frame.left + rect.left + (rect.width - button.offsetWidth) / 2
            const above = frame.top + rect.top - button.offsetHeight - 8
            const below = frame.top + rect.bottom + 8
            const y = above >= 6 || (below + button.offsetHeight > innerHeight - 6 && above + button.offsetHeight > innerHeight - below) ? above : below
            button.style.left = Math.max(6, Math.min(innerWidth - button.offsetWidth - 6, x)) + 'px'
            button.style.top = Math.max(6, Math.min(innerHeight - button.offsetHeight - 6, y)) + 'px'
        }
        function commit(kind, choice) {
            if (mark && kind !== 'ask' && kind !== 'copy') {
                if (noteRanges.has(mark)) noteEvent = { serial: ++noteSerial, range: mark, action: kind, color: choice }
            } else {
                const selected = selectionSnapshot(view, 8000, mark ? range : null)
                const extra = kind === 'note' || kind === 'ask' ? undefined : kind
                pendingSelection = { id: ++selectionID, value: selected, note: kind === 'note', action: extra, color: choice }
            }
            hide()
            if (kind !== 'note' && kind !== 'ask') doc.defaultView.getSelection()?.removeAllRanges?.()
        }
        const add = (label, kind, parent = button) => {
            const action = document.createElement('button')
            action.title = label
            action.setAttribute('aria-label', label)
            action.className = kind
            if (parent === button) action.append(selectionIcon(kind))
            if (Object.hasOwn(markPalette, kind)) {
                action.style.backgroundColor = markPalette[kind]
                dots.set(kind, action)
            } else {
                const text = document.createElement('span')
                text.textContent = label
                action.append(text)
            }
            if (Object.hasOwn(chosenColors, kind)) pickers.set(kind, action)
            action.addEventListener('pointerdown', e => e.preventDefault())
            action.addEventListener('mousedown', e => e.preventDefault())
            action.addEventListener('click', event => {
                if (!event.isTrusted || state !== 'ready' || reflowing || button !== selectionMenu) return
                if (pickers.has(kind)) {
                    style = kind
                    layout()
                } else if (dots.has(kind)) {
                    if (!style) return
                    setMarkColor(style, kind)
                    commit(style, kind)
                } else commit(kind)
            })
            parent.append(action)
        }
        if (markLabels) {
            add(markLabels.copy, 'copy')
            add(markLabels.highlight, 'highlight')
            add(markLabels.underline, 'underline')
        }
        if (askLabel && !markLabels) add(askLabel, 'ask')
        if (noteLabel) add(noteLabel, 'note')
        if (askLabel && markLabels) add(askLabel, 'ask')
        if (markLabels) {
            button.append(palette)
            Object.keys(markPalette).forEach((name, i) => add(markLabels.colors[i], name, palette))
            if (mark) add(markLabels.clear, 'clear', palette)
        }
        button.addEventListener('keydown', e => { if (e.key === 'Escape') hide() })
        selectionMenu = button
        document.body.append(button)
        layout()
    }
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
    clearTimeout(warmTimer)
    findID = searchID = undefined
    quoteScan?.cancel()
    finishing ??= navigation.catch(() => {}).then(flushPosition)
        .catch(err => console.warn('Could not save reading position', err)).then(() => {
            const result = snapshot(false)
            clearCitation?.()
            selectionMenu?.remove()
            selectionMenu = pendingSelection = null
            noteRanges.clear()
            toc = []
            // Closing is final. Preserve the last layout for the native host
            // before disconnecting observers, frames and book resources.
            try { view.close?.() } finally {
                view.book?.destroy?.()
                view.book = null
            }
            return result
        })
    return finishing
}

// Foliate may relocate to a chapter before resolving its text anchor.
// Only commit the new reading position after the mounted document agrees.
async function moveToLocation(locator, fraction, resume = false, validate) {
    const approximate = Number.isFinite(fraction) && fraction >= 0 && fraction <= 1
    const target = approximate ? null : view.resolveCFI(locator)
    if (!approximate && !view.book.sections[target?.index]) throw Error('Missing section')
    view.renderer?.flushWheelPosition?.()
    const previous = position, anchor = layoutAnchor, href = activeHref
    reflowing = true
    layoutAnchor = null
    try {
        let content
        if (approximate) {
            await view.goToFraction(fraction)
        } else {
            if (!(await view.goTo(locator))) throw Error('Missing location')
            if (Number.isInteger(view.lastLocation?.index) && view.lastLocation.index !== target.index)
                throw Error('Unexpected section')
            if (!view.isFixedLayout) {
                content = view.renderer.getContents().find(x => x.index === target.index)
                if (!content?.doc || !target.anchor(content.doc)?.startContainer) throw Error('Missing text')
                if (validate && !validate(content.doc, target.index)) throw Error('Quotation changed')
            }
        }
        if (!resume) returnPoint ||= previous?.locator || ''
        if (position !== previous && (!resume || approximate)) savePosition()
        return content
    } catch (err) {
        try {
            if (previous?.locator) await view.goTo(previous.locator)
        } finally {
            position = previous
            layoutAnchor = anchor
            activeHref = href
        }
        throw err
    } finally {
        reflowing = false
    }
}

// Keep quotation matching independent from the reader's own search and
// navigation queues. Even a section load that stalls cannot hold up the UI.
async function matchQuotes(id, quotes) {
    if (state !== 'ready' || finishing) return null
    quoteScan?.cancel()
    const task = { id }
    const stop = new Promise(resolve => {
        task.cancel = () => {
            if (quoteScan === task) quoteScan = null
            resolve(null)
        }
    })
    quoteScan = task
    const cancelled = () => quoteScan !== task || state !== 'ready' || !!finishing
    const timer = setTimeout(task.cancel, 12000)
    try {
        const result = await Promise.race([findBookQuotes(view, quotes, cancelled), stop])
        return !result || cancelled() ? null : JSON.stringify(result)
    } finally {
        clearTimeout(timer)
        if (quoteScan === task) quoteScan = null
    }
}

// A stalled detached load must not hold subsequent page turns indefinitely.
async function quotationDocument(section) {
    let timer
    try {
        const timeout = new Promise((_, reject) => {
            timer = setTimeout(() => reject(Error('Quotation check timed out')), 5000)
        })
        return cleanDocument(await Promise.race([section.createDocument(), timeout]))
    } finally {
        clearTimeout(timer)
    }
}

function visitCitation(locator, span, validate) {
    return navigate(async () => {
        clearCitation?.()
        try {
            let range
            if (validate) {
                const index = view.resolveCFI(locator)?.index
                const section = view.book.sections[index]
                if (view.isFixedLayout || !section || section.linear === 'no') throw Error('Missing section')
                const doc = await quotationDocument(section)
                if (!validate(doc, index) || finishing) throw Error('Quotation moved')
            }
            const verifyMounted = validate && ((doc, index) => {
                range = validate(doc, index)
                return !!range
            })
            const content = await moveToLocation(locator, null, false, verifyMounted)
            if (!content?.overlayer || !span) return
            const { doc, overlayer, index } = content
            // A missing text range must not invalidate an otherwise valid location.
            try {
                if (!range) {
                    const resolved = view.resolveCFI(span)
                    if (resolved.index !== index) return
                    range = resolved.anchor(doc)
                    if (!range || range.collapsed || !doc.body.contains(range.commonAncestorContainer)) return
                }
                const id = 'calibreno-citation'
                overlayer.add(id, range, Overlayer.highlight, { color: annotationColor })
                const timer = setTimeout(() => clearCitation?.(), 1800)
                clearCitation = () => {
                    clearTimeout(timer)
                    clearCitation = null
                    overlayer.remove(id)
                }
            } catch { /* Older citations may not have a complete range. */ }
        } catch {
            citationError++
        }
    })
}

async function restore(saved) {
    if (saved?.locator) {
        try {
            await moveToLocation(saved.locator, null, true)
            if (position?.locator) {
                position = layoutAnchor = saved
                return true
            }
        } catch (err) {
            console.warn('Could not restore the saved locator', err)
        }
    }
    if (saved && (saved.locator || saved.fraction > 0) &&
        Number.isFinite(saved.fraction) && saved.fraction >= 0 && saved.fraction <= 1) {
        try {
            const before = position
            await moveToLocation(null, saved.fraction, true)
            return position !== before && !!position?.locator
        } catch (err) {
            console.warn('Could not restore the saved reading fraction', err)
        }
    }
    return false
}

async function start() {
    const config = await (await request('./config.json')).json()
    const book = await makeBook(await bookSource(config.book, config.size))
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
    if (!await restore(config.position)) await view.init({ showTextStart: true })
    state = 'ready'
}

function snapshot(includeTOC, label, annotate) {
    if (typeof annotate === 'string') {
        noteLabel = annotate
        markLabels = undefined
    } else if (annotate?.note) {
        markLabels = annotate
        noteLabel = annotate.note
        if (!chosenColors.highlight) setMarkColor('highlight', annotate.highlightColor || 'yellow')
        if (!chosenColors.underline) setMarkColor('underline', annotate.underlineColor || 'green')
    }
    if (typeof label === 'string') askLabel = label
    return JSON.stringify({
        status: state, error, toc: includeTOC && state === 'ready' ? toc : undefined,
        findRequest, findStep, findStepID, noteEvent, noteSelection: pendingSelection?.note,
        selectionAction: pendingSelection?.action, selectionColor: pendingSelection?.color,
        locator: position?.locator, invalidBookmark, citationError, progress: position?.fraction, selectionID: pendingSelection?.id, canReturn: !!returnPoint,
        fontSize, fixedLayout: view.isFixedLayout, activeHref, rightToLeft,
        pageMode, writingMode, canSetWritingMode, doubleSpread: !!view.renderer?.doubleSpread,
    })
}

globalThis.calibrenoReader = Object.freeze({
    snapshot,
    checkpoint,
    setNoteRanges, setMarkColor, markNotice,
    bookmarkExcerpt: locator => {
        if (state !== 'ready' || reflowing || !locator || position?.locator !== locator) return ''
        const page = visiblePage(view)
        if (position?.locator !== locator || !page?.text) return ''
        return Array.from(page.text.trim().replace(/\s+/g, ' ')).slice(0, 72).join('')
    },
    visitBookmark: (locator, fraction) => navigate(async () => {
        invalidBookmark = ''
        try {
            await moveToLocation(locator, fraction)
        } catch {
            invalidBookmark = locator
        }
    }),
    dismissBookmarkError: () => { invalidBookmark = '' },
    visitNote: locator => navigate(async () => {
        try {
            await moveToLocation(locator)
            return true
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
    findInBook: async (id, query, fold, offset) => {
        if (state !== 'ready' || finishing) return null
        findID = id
        const cancelled = () => findID !== id || state !== 'ready' || !!finishing
        const result = await findInBook(view, toc, query, fold, offset, cancelled)
        return !result || cancelled() ? null : JSON.stringify(result)
    },
    cancelFind: id => { if (findID === id) findID = undefined },
    visitFind: (locator, span, text) => visitCitation(locator, span,
        (doc, index) => searchRange(view, doc, index, locator, span, text)),
    matchQuotes,
    cancelQuotes: id => { if (quoteScan?.id === id) quoteScan?.cancel() },
    visitCitation: (locator, span) => visitCitation(locator, span),
    visitQuote: (locator, span, text) => visitCitation(locator, span,
        (doc, index) => quoteRange(view, doc, index, locator, span, text)),
    returnFromCitation: () => navigate(async () => {
        clearCitation?.()
        if (!returnPoint) return
        try {
            await moveToLocation(returnPoint, null)
            returnPoint = ''
        } catch {
            citationError++
        }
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
    rangesRead: ranges => rangesRead(view, ranges, () => state !== 'ready' || !!reflowing || !!finishing),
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
        return restore(saved)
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
