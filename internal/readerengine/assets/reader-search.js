import { cleanDocument } from './book-content.js'

// The search scope is a document boundary, never an estimate from the
// percentage slider. Capture it before awaiting any detached document.
function readBoundary(view) {
    view.renderer.flushWheelPosition?.()
    const index = view.lastLocation?.index
    const doc = view.renderer.getContents().find(x => x.index === index)?.doc
    const page = view.renderer.getPageRange?.()
    if (!Number.isInteger(index) || index < 0 || !view.book.sections[index] ||
        !doc?.body || !page || page.collapsed || !doc.body.contains(page.endContainer)) return null
    const range = doc.createRange()
    range.setStart(doc.body, 0)
    range.setEnd(page.endContainer, page.endOffset)
    if (range.collapsed) return null
    const point = range.cloneRange()
    point.collapse(false)
    return { index, doc, range, locator: view.getCFI(index, point) }
}

// A page turn forward can only leave the reviewed snapshot unchanged.
// After a jump backwards, reject the old scope before contacting a provider.
export function withinReadBoundary(view, locator) {
    try {
        const now = readBoundary(view)
        const saved = view.resolveCFI(locator)
        if (!now || !Number.isInteger(saved?.index) || saved.index < 0) return false
        if (saved.index !== now.index) return saved.index < now.index
        const point = saved.anchor(now.doc)
        return point?.collapsed && now.range.isPointInRange(point.startContainer, point.startOffset)
    } catch { return false }
}

const maxHits = 12
const chunkSize = 512
const overlap = 64

// Concatenate inline nodes for literal matches split by formatting. Keep
// UTF-16 coordinates alongside Unicode characters until a hit is selected.
function* excerpts(doc, boundary) {
    const walker = doc.createTreeWalker(doc.body, 4)
    let block, chars = [], positions = [], carried = 0
    const emit = () => {
        let start = 0, end = chars.length
        while (start < end && !chars[start].trim()) start++
        while (end > start && !chars[end - 1].trim()) end--
        if (end <= carried || end <= start) return null
        const first = positions[start], last = positions[end - 1]
        return { text: chars.slice(start, end).join(''), first, last }
    }
    for (let node; (node = walker.nextNode());) {
        if (boundary && !boundary.intersectsNode(node)) continue
        const parent = node.parentElement
        if (!parent || parent.closest('script, style, nav, noscript, template, svg, rt, rp, [hidden], [aria-hidden="true"]')) continue
        if (doc.defaultView && parent.checkVisibility && !parent.checkVisibility({ visibilityProperty: true })) continue
        const owner = parent.closest('p, div, li, h1, h2, h3, h4, h5, h6, blockquote, td, section')
        if (owner !== block && chars.length) {
            yield emit()
            chars = []
            positions = []
            carried = 0
        }
        block = owner
        let end = boundary?.endContainer === node ? boundary.endOffset : node.length
        if (end && /[\uD800-\uDBFF]/.test(node.data[end - 1])) end--
        let offset = 0
        for (const ch of node.data.slice(0, end)) {
            chars.push(ch)
            positions.push({ node, offset, end: offset + ch.length })
            offset += ch.length
            if (chars.length === chunkSize) {
                yield emit()
                chars = chars.slice(-overlap)
                positions = positions.slice(-overlap)
                carried = overlap
            }
        }
        if (node === boundary?.endContainer) break
    }
    if (chars.length) yield emit()
}

function spread(items, count) {
    if (items.length <= count) return items
    if (count < 2) return items.slice(0, count)
    return Array.from({ length: count }, (_, i) =>
        items[Math.round(i * (items.length - 1) / (count - 1))])
}

// Keep a bounded pool of text and CFIs only. No detached document or
// document-wide text index survives the search.
export async function findEvidence(view, terms, whole, cancelled) {
    if (view.isFixedLayout || !view.book?.sections?.length) return null
    const edge = whole ? null : readBoundary(view)
    if (!whole && !edge) return null
    const last = whole ? view.book.sections.length - 1 : edge.index
    const words = terms.map(s => s.toLowerCase())
    // Prefer passages containing more distinct terms. Within each rank,
    // spread matches across the eligible text so a frequent name does not
    // crowd out later evidence. Retain at most 96 samples per rank.
    const ranks = Array.from({ length: words.length + 1 }, () =>
        ({ items: [], keys: new Set(), stride: 1, count: 0 }))
    let partial = false, yielded = Date.now()
    for (let index = 0; index <= last; index++) {
        if (cancelled()) return null
        const section = view.book.sections[index]
        if (section?.linear === 'no') continue
        try {
            const current = edge?.index === index
            const doc = current ? edge.doc : cleanDocument(await section.createDocument())
            if (!doc?.body) { partial = true; continue }
            for (const snippet of excerpts(doc, current ? edge.range : null)) {
                if (Date.now() - yielded > 15) {
                    await new Promise(resolve => setTimeout(resolve, 0))
                    yielded = Date.now()
                }
                if (cancelled()) return null
                if (!snippet) continue
                const key = snippet.text.toLowerCase().replace(/\s+/g, ' ')
                const score = words.filter(w => key.includes(w)).length
                if (words.length && !score) continue
                const rank = ranks[score]
                if (rank.keys.has(key)) continue
                const sequence = rank.count++
                if (sequence % rank.stride) continue
                const { first, last: end, text } = snippet
                const r = doc.createRange()
                r.setStart(first.node, first.offset)
                r.collapse(true)
                const locator = view.getCFI(index, r)
                r.setEnd(end.node, end.end)
                const range = view.getCFI(index, r)
                if (!locator || !range || r.collapsed) { partial = true; continue }
                rank.items.push({ key, source: { text, locator, range, section: index + 1 } })
                rank.keys.add(key)
                if (rank.items.length >= 96) {
                    rank.stride *= 2
                    rank.items = rank.items.filter((_, i) => i % 2 === 0)
                    rank.keys = new Set(rank.items.map(x => x.key))
                }
            }
        } catch { partial = true }
    }
    if (cancelled() || (edge && !withinReadBoundary(view, edge.locator))) return null
    const sources = []
    for (const rank of ranks.reverse()) {
        sources.push(...spread(rank.items, maxHits - sources.length).map(x => x.source))
        if (sources.length === maxHits) break
    }
    return { whole, partial, boundary: edge?.locator, through: last + 1, sources }
}
