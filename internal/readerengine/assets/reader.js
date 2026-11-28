import { makeBook } from './foliate/view.js'
import { restrictBookContent } from './book-content.js'

const view = document.createElement('foliate-view')
document.body.append(view)

let state = 'starting'
let error = ''
let toc = []
let position = null
let pendingPosition = null
let saving = null
let fontSize = 100
let activeHref = ''
let rightToLeft = false
let navigation = Promise.resolve()

async function request(path, options) {
    const response = await fetch(path, options)
    if (!response.ok) throw new Error(`Reader request failed (${response.status})`)
    return response
}

function tableOfContents(items = []) {
    return items.filter(item => typeof item.label === 'string').map(item => ({
        label: item.label,
        href: typeof item.href === 'string' ? item.href : '',
        children: tableOfContents(item.subitems ?? []),
    }))
}

function flush() {
    if (!saving && pendingPosition) {
        saving = (async () => {
            try {
                while (pendingPosition) {
                    const newest = pendingPosition
                    pendingPosition = null
                    try {
                        await request('./position', {
                            method: 'POST',
                            headers: { 'Content-Type': 'application/json' },
                            body: JSON.stringify(newest),
                        })
                    } catch (err) {
                        pendingPosition ??= newest
                        throw err
                    }
                }
            } finally {
                saving = null
            }
        })()
    }
    return saving ?? Promise.resolve()
}

view.addEventListener('relocate', ({ detail }) => {
    const fraction = Number.isFinite(detail.fraction)
        ? Math.min(1, Math.max(0, detail.fraction))
        : 0
    position = { locator: detail.cfi ?? '', fraction }
    activeHref = detail.tocItem?.href ?? ''
    // Initialization can relocate more than once while resolving a saved CFI.
    if (state !== 'ready') return
    pendingPosition = position
    void flush().catch(err => console.warn('Could not save reading position', err))
})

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
        case 'ArrowLeft': turn = () => view.goLeft(); break
        case 'ArrowRight': turn = () => view.goRight(); break
        case 'ArrowUp':
        case 'PageUp': turn = () => view.prev(); break
        case 'ArrowDown':
        case 'PageDown': turn = () => view.next(); break
        case ' ': turn = event.shiftKey ? () => view.prev() : () => view.next(); break
        default: return
    }
    event.preventDefault()
    void navigate(turn).catch(err => console.warn('Could not turn the page', err))
}

document.addEventListener('keydown', keyboard)
view.addEventListener('load', ({ detail }) => detail.doc.addEventListener('keydown', keyboard))

function setFontSize(sizePercent) {
    if (view.isFixedLayout || !Number.isFinite(sizePercent)) return
    fontSize = Math.min(200, Math.max(70, Math.round(sizePercent)))
    const style = fontSize === 100 ? ''
        : `html { font-size: ${fontSize}% !important; } body { font-size: 1rem !important; }`
    view.renderer?.setStyles?.(style)
}

function changeFont(delta) {
    setFontSize(fontSize + delta)
}

function navigate(action) {
    const task = navigation.catch(() => {}).then(action)
    navigation = task
    return task
}

function finish() {
    return navigation.catch(() => {}).then(flush).then(() => view.isFixedLayout ? 0 : fontSize)
}

async function restore(saved) {
    if (saved?.locator) {
        try {
            await view.init({ lastLocation: saved.locator })
            if (position?.locator) return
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
    setFontSize(config.fontSize)
    toc = tableOfContents(book.toc ?? [])
    rightToLeft = book.dir === 'rtl'
    await restore(config.position)
    state = 'ready'
}

globalThis.calibrenoReader = Object.freeze({
    get state() { return state },
    get error() { return error },
    get toc() { return toc },
    get position() { return position },
    get fixedLayout() { return view.isFixedLayout },
    get fontSize() { return fontSize },
    snapshot: includeTOC => JSON.stringify({
        status: state, error, toc: includeTOC ? toc : undefined, position,
        fontSize, fixedLayout: view.isFixedLayout, activeHref, rightToLeft,
    }),
    next: () => navigate(() => view.next()),
    prev: () => navigate(() => view.prev()),
    goTo: href => navigate(() => view.goTo(href)),
    setFontSize,
    changeFont,
    flush,
    finish,
})

void start().catch(err => {
    error = err instanceof Error ? err.message : String(err)
    state = 'error'
})
