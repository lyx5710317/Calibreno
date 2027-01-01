import { variants } from './reader-variants.js'
import { cleanDocument } from './book-content.js'
import * as CFI from './foliate/epubcfi.js'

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

// A stored quotation starts at its locator, but can extend past the current
// page. Only complete text ranges produced by this reader are admissible.
// Resolve both endpoints and round-trip each range against its own section:
// a missing anchor must never silently turn into a point or a shorter span.
export async function rangesRead(view, ranges, cancelled = () => false) {
    try {
        if (!Array.isArray(ranges) || !ranges.length || ranges.length > 64 || cancelled()) return false
        const edge = readBoundary(view)
        if (!edge) return false
        const groups = new Map()
        for (const span of new Set(ranges)) {
            if (typeof span !== 'string' || span.length > 16384 || !CFI.isCFI.test(span)) return false
            const parts = CFI.parse(span)
            if (parts.parent?.length !== 2 || parts.start.length !== 1 || parts.end.length !== 1 ||
                !parts.start[0].length || !parts.end[0].length ||
                CFI.compare(CFI.collapse(parts), CFI.collapse(parts, true)) >= 0) return false
            const { index, anchor } = view.resolveCFI(span)
            if (!Number.isInteger(index) || index < 0 || index > edge.index ||
                !view.book.sections[index] || view.book.sections[index].linear === 'no') return false
            if (!groups.has(index)) groups.set(index, [])
            groups.get(index).push({ span, anchor })
        }
        for (const [index, group] of groups) {
            if (cancelled()) return false
            const current = index === edge.index
            const doc = current ? edge.doc : cleanDocument(await view.book.sections[index].createDocument())
            if (!doc?.body || cancelled()) return false
            for (const { span, anchor } of group) {
                const r = anchor(doc)
                if (!r || r.collapsed || !doc.body.contains(r.startContainer) || !doc.body.contains(r.endContainer) ||
                    view.getCFI(index, r) !== span) return false
                if (current && !edge.range.isPointInRange(r.endContainer, r.endOffset)) return false
            }
        }
        // Detached documents may have loaded while the reader turned back.
        return !cancelled() && withinReadBoundary(view, edge.locator)
    } catch { return false }
}

const maxHits = 12
const chunkSize = 512
const overlap = 64
const maxQuote = 120
const layoutSpace = /[\s\u0085]/u
const compact = s => s.replace(/[\s\u0085]+/gu, '')

function textBlock(doc, node) {
    const parent = node.parentElement
    if (!parent || parent.closest('script, style, nav, noscript, template, svg, rt, rp, [hidden], [aria-hidden="true"], [role="navigation"], [role="doc-toc"], [*|type~="toc"]')) return null
    if (doc.defaultView && parent.checkVisibility && !parent.checkVisibility({ visibilityProperty: true })) return null
    // Detached documents have no layout engine. Respect inline hiding there too.
    for (let el = parent; el && el !== doc.documentElement; el = el.parentElement) {
        if (el.style?.display === 'none' || el.style?.visibility === 'hidden') return null
    }
    return parent.closest('p, div, li, h1, h2, h3, h4, h5, h6, blockquote, td, th, section, article, pre, figcaption, dt, dd') ?? doc.body
}

// Concatenate inline nodes for literal matches split by formatting. Keep
// UTF-16 coordinates alongside Unicode characters until a hit is selected.
function* excerpts(doc, boundary, budget) {
    const walker = doc.createTreeWalker(doc.body, 4)
    let block, chars = [], positions = [], carried = 0, gap = false
    const emit = () => {
        if (budget) {
            if (chars.length <= carried) return null
            return { text: chars.join(''), positions, carriedUnits: chars.slice(0, carried).join('').length }
        }
        let start = 0, end = chars.length
        while (start < end && !chars[start].trim()) start++
        while (end > start && !chars[end - 1].trim()) end--
        if (end <= carried || end <= start) return null
        const first = positions[start], last = positions[end - 1]
        return { text: chars.slice(start, end).join(''), first, last }
    }
    for (let node; (node = walker.nextNode());) {
        if (budget) {
            budget.units -= node.length
            if (budget.units < 0 || --budget.nodes < 0) throw Error('Quotation scan limit')
            if (budget.nodes % 256 === 0) yield null
        }
        if (boundary && !boundary.intersectsNode(node)) continue
        const owner = textBlock(doc, node)
        if (!owner) continue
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
            if (budget && layoutSpace.test(ch)) {
                gap = true
                if (++offset % 4096 === 0) yield null
                continue
            }
            chars.push(ch)
            positions.push({ node, offset, end: offset + ch.length, gap })
            gap = false
            offset += ch.length
            if (chars.length === chunkSize) {
                yield emit()
                carried = budget ? maxQuote - 1 : overlap
                chars = chars.slice(-carried)
                positions = positions.slice(-carried)
            }
        }
        if (node === boundary?.endContainer) break
    }
    // Include empty documents in cancellation and deadline checks.
    if (chars.length || budget) yield emit()
}

function eligibleQuote(text) {
    return typeof text === 'string' && text.length <= 2 * maxQuote &&
        Array.from(text).length <= maxQuote && Array.from(compact(text)).length >= 6
}

// Verify the text and both anchors, not just their section index. A CFI can
// still resolve after the book's text has moved. Use the same text rules for
// the detached lookup and the mounted document (including ruby annotations).
export function quoteRange(view, doc, index, locator, span, text) {
    if (!eligibleQuote(text)) return null
    return searchRange(view, doc, index, locator, span, text)
}

export function searchRange(view, doc, index, locator, span, text) {
    if (typeof text !== 'string' || !text || text.length > 240 || !doc?.body || !view.book.sections[index] ||
        view.book.sections[index].linear === 'no') return null
    const resolved = view.resolveCFI(span)
    if (resolved?.index !== index) return null
    const range = resolved.anchor(doc)
    if (!range || range.collapsed || range.startContainer?.nodeType !== 3 || range.endContainer?.nodeType !== 3 ||
        !doc.body.contains(range.startContainer) ||
        !doc.body.contains(range.endContainer) || view.getCFI(index, range) !== span) return null
    const point = range.cloneRange()
    point.collapse(true)
    if (view.getCFI(index, point) !== locator) return null
    const block = textBlock(doc, range.startContainer)
    if (!block || textBlock(doc, range.endContainer) !== block) return null
    const walker = doc.createTreeWalker(doc.body, 4)
    walker.currentNode = range.startContainer
    const expected = compact(text)
    let actual = ''
    for (let node = range.startContainer; node; node = walker.nextNode()) {
        const owner = textBlock(doc, node)
        if (!owner) continue
        if (owner !== block) return null
        const start = node === range.startContainer ? range.startOffset : 0
        const end = node === range.endContainer ? range.endOffset : node.length
        actual += compact(node.data.slice(start, end))
        if (node === range.endContainer) return actual === expected ? range : null
        if (actual.length > expected.length) return null
    }
    return null
}

// A partial scan cannot establish uniqueness. Unlike ranked evidence search,
// compare every eligible passage and count duplicate (even overlapping) hits.
export async function findBookQuotes(view, quotes, cancelled = () => false) {
    const sections = view.book?.sections
    if (!Array.isArray(quotes) || !quotes.length || quotes.length > 8 || !quotes.every(eligibleQuote) ||
        view.isFixedLayout || !sections?.length || sections.length > 4096) return null
    const budget = { units: 16 * 1024 * 1024, nodes: 500000 }
    const needles = quotes.map(compact)
    const hits = new Array(quotes.length)
    let lastYield = Date.now()
    try {
        for (const [sectionIndex, section] of sections.entries()) {
            if (cancelled()) return null
            if (section.linear === 'no') continue
            const doc = cleanDocument(await section.createDocument())
            if (!doc?.body || cancelled()) return null
            for (const chunk of excerpts(doc, null, budget)) {
                if (Date.now() - lastYield >= 12) {
                    await new Promise(resolve => setTimeout(resolve, 0))
                    lastYield = Date.now()
                }
                if (cancelled()) return null
                if (!chunk) continue
                const { text, positions, carriedUnits } = chunk
                for (const [index, needle] of needles.entries()) {
                    if (hits[index] === false) continue
                    // Matches ending inside the overlap were already counted.
                    const start = text.indexOf(needle, Math.max(0, carriedUnits - needle.length + 1))
                    if (start < 0) continue
                    if (hits[index] || text.indexOf(needle, start + 1) >= 0) {
                        hits[index] = false
                        continue
                    }
                    const offset = Array.from(text.slice(0, start)).length
                    const match = locate(view, sectionIndex, { text: quotes[index], first: positions[offset],
                        last: positions[offset + Array.from(needle).length - 1] })
                    if (!match || !quoteRange(view, doc, sectionIndex, match.locator, match.range, match.text)) return null
                    hits[index] = { index, text: match.text, locator: match.locator, range: match.range }
                }
            }
        }
        return cancelled() ? null : hits.filter(Boolean)
    } catch { return null }
}

function spread(items, count) {
    if (items.length <= count) return items
    if (count < 2) return items.slice(0, count)
    return Array.from({ length: count }, (_, i) =>
        items[Math.round(i * (items.length - 1) / (count - 1))])
}

function locate(view, index, { first, last, text }) {
    const r = first.node.ownerDocument.createRange()
    r.setStart(first.node, first.offset)
    r.collapse(true)
    const locator = view.getCFI(index, r)
    r.setEnd(last.node, last.end)
    const range = view.getCFI(index, r)
    if (!locator || !range || r.collapsed) return null
    return { text, locator, range, section: index + 1 }
}

function rankedMatches(ranks) {
    const sources = []
    for (const rank of ranks.reverse()) {
        sources.push(...spread(rank.items, maxHits - sources.length).map(x => x.source))
        if (sources.length === maxHits) break
    }
    return sources
}

// Reserve the ends and a representative from each intervening section.
// Fill any remaining slots by splitting the largest gaps in reading order.
function overview(items, sections, tail) {
    const chosen = new Map()
    const add = item => { if (item && !chosen.has(item.key)) chosen.set(item.key, item) }
    const first = items[0] ?? sections[0]
    add(first)
    add(tail)
    const middle = sections.filter(x => x.source.section !== first?.source.section &&
        x.source.section !== tail?.source.section)
    for (const item of spread(middle, maxHits - chosen.size)) add(item)
    while (chosen.size < maxHits) {
        let best, distance = -1
        for (const item of items) {
            if (chosen.has(item.key)) continue
            let gap = Infinity
            for (const other of chosen.values()) gap = Math.min(gap, Math.abs(item.sequence - other.sequence))
            if (gap > distance) { best = item; distance = gap }
        }
        if (!best) break
        add(best)
    }
    return [...chosen.values()].sort((a, b) => a.sequence - b.sequence).map(x => x.source)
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
    // A separate bounded pool protects short sections when long sections
    // force paragraph thinning. Keep the final passage outside both pools.
    let sections = [], sectionStride = 1, sectionCount = 0, tail
    let partial = false, yielded = Date.now()
    for (let index = 0; index <= last; index++) {
        if (cancelled()) return null
        const section = view.book.sections[index]
        if (section?.linear === 'no') continue
        try {
            const current = edge?.index === index
            const doc = current ? edge.doc : cleanDocument(await section.createDocument())
            if (!doc?.body) { partial = true; continue }
            let representative, end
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
                if (!words.length) {
                    end = { key, sequence, snippet, source: null }
                    // Prefer a substantial passage over a short heading.
                    if (!representative || snippet.text.length > representative.snippet.text.length)
                        representative = end
                }
                if (sequence % rank.stride) continue
                const source = locate(view, index, snippet)
                if (!source) { partial = true; continue }
                if (end) end.source = source
                rank.items.push({ key, sequence, source })
                rank.keys.add(key)
                if (rank.items.length >= 96) {
                    rank.stride *= 2
                    rank.items = rank.items.filter((_, i) => i % 2 === 0)
                    rank.keys = new Set(rank.items.map(x => x.key))
                }
            }
            if (end) {
                const source = end.source ?? locate(view, index, end.snippet)
                if (source) tail = { key: end.key, sequence: end.sequence, source }
                else partial = true
                if (sectionCount++ % sectionStride) continue
                const item = representative === end ? source :
                    representative.source ?? locate(view, index, representative.snippet)
                if (!item) { partial = true; continue }
                sections.push({ key: representative.key, sequence: representative.sequence, source: item })
                if (sections.length >= maxHits * 2) {
                    sectionStride *= 2
                    sections = sections.filter((_, i) => i % 2 === 0)
                }
            }
        } catch { partial = true }
    }
    if (cancelled() || (edge && !withinReadBoundary(view, edge.locator))) return null
    const sources = words.length ? rankedMatches(ranks) : overview(ranks[0].items, sections, tail)
    return { whole, partial, boundary: edge?.locator, through: last + 1, sources }
}

// Search folding never changes ebook text or coordinates. A match carries
// the literal text back to searchRange, including its original spelling.
const simplified = new Map()
for (let i = 0; i < variants.length; i += 2) simplified.set(variants[i], variants[i + 1])

function headingFor(view, toc) {
    const headings = new Map()
    for (const item of toc) {
        if (!item.href || !item.label) continue
        try {
            const [id, fragment] = view.book.splitTOCHref(item.href)
            if (!headings.has(id)) headings.set(id, [])
            headings.get(id).push({ fragment, label: item.label.slice(0, 150) })
        } catch { /* Fall back to the section number for a broken TOC. */ }
    }
    return (doc, section) => {
        const anchors = []
        for (const { fragment, label } of headings.get(section.id) ?? []) {
            try {
                const el = fragment ? view.book.getTOCFragment(doc, fragment) : doc.body
                if (el) anchors.push({ el, label })
            } catch { /* Missing chapter anchor. */ }
        }
        return node => {
            let title = ''
            for (const { el, label } of anchors) {
                if (el === doc.body || el.contains(node) || (el.compareDocumentPosition(node) & 4)) title = label
            }
            return title
        }
    }
}

// Count every match but serialize only one page of CFIs. Match positions
// refer to Unicode code points, while the locator offsets stay UTF-16.
export async function findInBook(view, toc, query, fold, offset, cancelled = () => false) {
    if (view.isFixedLayout || !Number.isSafeInteger(offset) || offset < 0 ||
        typeof query !== 'string' || query.length > 240) return null
    const normalize = ch => {
        const lower = ch.toLowerCase()
        return fold ? simplified.get(lower) ?? lower : lower
    }
    const needle = Array.from(compact(query), normalize)
    if (!needle.length || needle.length > maxQuote) return null
    const term = needle.join('')
    const budget = { units: 64 * 1024 * 1024, nodes: 2000000 }
    const result = { hits: [], total: 0 }
    let lastYield = Date.now()
    const heading = headingFor(view, toc)
    try {
        for (const [index, section] of view.book.sections.entries()) {
            if (cancelled()) return null
            if (section.linear === 'no') continue
            const doc = cleanDocument(await section.createDocument())
            if (!doc?.body || cancelled()) return null
            const title = heading(doc, section)
            for (const chunk of excerpts(doc, null, budget)) {
                if (Date.now() - lastYield >= 12) {
                    await new Promise(resolve => setTimeout(resolve, 0))
                    lastYield = Date.now()
                }
                if (cancelled()) return null
                if (!chunk) continue
                const { text, positions, carriedUnits } = chunk
                const chars = Array.from(text)
                const folded = chars.map(normalize)
                const normalized = folded.join('')
                // Avoid producing a CFI for just half of a case expansion.
                if (!normalized.includes(term)) continue
                const carried = Array.from(text.slice(0, carriedUnits)).length
                let unit = 0
                for (let start = 0; start + needle.length <= chars.length; unit += folded[start++].length) {
                    const end = start + needle.length
                    if (end <= carried || !normalized.startsWith(term, unit) ||
                        folded.slice(start, end).join('') !== term) continue
                    if (result.total++ < offset || result.hits.length === 40) continue
                    const first = positions[start], last = positions[end - 1]
                    const match = locate(view, index, { first, last, text: chars.slice(start, end).join('') })
                    if (!match) return null
                    const snippet = (a, b) => chars.slice(a, b)
                        .map((ch, i) => (positions[a + i].gap ? ' ' : '') + ch).join('')
                    const before = snippet(Math.max(0, start - 16), start).trimStart() + (first.gap ? ' ' : '')
                    const after = snippet(end, end + 22)
                    result.hits.push({ ...match, chapter: title(first.node), before, after })
                }
            }
        }
        return cancelled() ? null : result
    } catch { return null }
}
