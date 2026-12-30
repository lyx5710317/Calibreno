// Capture the renderer's visible spread, including both columns in double
// mode. A missing range (e.g. a fixed-layout image) never means "whole book".
export function visiblePage(view, limit = 8000) {
    if (view.isFixedLayout) return null
    view.renderer?.flushWheelPosition?.()
    const range = view.renderer?.getPageRange?.()
    if (!range || range.collapsed) return null
    const result = extract(view, range, 0, limit)
    return result?.parts > 1 ? { tooLong: true } : result
}

// Extract only on explicit action, never in the polling snapshot.
// Returned locations are local CFIs. Never put provider credentials in the page.
export function passage(view, chapter, part = 0, limit = 8000, toc = []) {
    if (part < 0 && !(chapter && part === -1)) return null
    const index = view.lastLocation?.index
    const doc = view.renderer?.getContents()?.find(x => x.index === index)?.doc
    if (chapter) {
        if (!doc?.body) return null
        const bounds = chapterBounds(view, doc, toc)
        if (!bounds) return null
        return extract(view, bounds.range, part, limit, !bounds.range)
    }
    return selected(view, doc, part, limit)
}

// Freeze the entire selection before focus leaves the page. The host
// pages these excerpts locally and only sends the reviewed excerpt.
export function selectionSnapshot(view, limit = 8000, range = null) {
    const index = view.lastLocation?.index
    const doc = view.renderer?.getContents()?.find(x => x.index === index)?.doc
    const parts = range ? extract(view, range, -1, limit) : selected(view, doc, -1, limit)
    return parts?.length === 1 ? parts[0] : parts
}

function selected(view, doc, part, limit) {
    const sel = doc?.defaultView?.getSelection()
    if (!sel?.rangeCount || sel.isCollapsed) return null
    return extract(view, sel.getRangeAt(0), part, limit)
}

// An EPUB spine item can contain several chapters. Stay in the active
// document and stop before the next TOC anchor, including nested headings.
// Missing or inconsistent anchors must not widen the range.
function chapterBounds(view, doc, toc) {
    const { book, lastLocation } = view
    const section = book?.sections?.[lastLocation.index]?.id
    if (section == null || !toc.length) return { range: null }
    const anchors = new Map()
    try {
        for (const { href } of toc) {
            if (!href || anchors.has(href)) continue
            const [id, fragment] = book.splitTOCHref(href)
            if (id !== section) continue
            const node = fragment ? book.getTOCFragment(doc, fragment) : doc.body
            if (!node || !doc.body.contains(node)) return null
            anchors.set(href, node)
        }
        if (!anchors.size) return { range: null }
        const start = anchors.get(lastLocation.tocItem?.href)
        if (!start) return null
        // DOCUMENT_POSITION_FOLLOWING = 4. Navigation order need not
        // match document order. Use the closest following anchor.
        let end
        for (const node of anchors.values()) {
            if (!(start.compareDocumentPosition(node) & 4)) continue
            if (!end || (node.compareDocumentPosition(end) & 4)) end = node
        }
        const range = doc.createRange()
        range.selectNodeContents(doc.body)
        if (start !== doc.body) range.setStartBefore(start)
        if (end) range.setEndBefore(end)
        return range.collapsed ? null : { range }
    } catch {
        return null
    }
}

function extract(view, selection, part, limit, sectionOnly = false) {
    const { index, tocItem, fraction } = view.lastLocation ?? {}
    const doc = view.renderer?.getContents()?.find(x => x.index === index)?.doc
    if (!doc?.body || index == null) return null
    if (selection && !doc.body.contains(selection.commonAncestorContainer)) return null
    const all = part === -1
    const chunks = []
    // Local template metadata belongs to the captured passage, not a later
    // position after a resize or a page turn. Never copy the entire TOC.
    const metadata = sectionOnly ? { sectionOnly: true, chapter: '' } : { chapter: tocItem?.label ?? '' }
    if (!sectionOnly && tocItem?.href) metadata.href = tocItem.href
    if (Number.isFinite(fraction)) metadata.fraction = fraction
    const walker = doc.createTreeWalker(doc.body, 4) // NodeFilter.SHOW_TEXT
    let text = '', locator = '', size = 0, page = 0, paragraph = null
    let first, last, begin, end
    const chunk = () => {
        const out = { text: text.trim(), locator, ...metadata, part: page }
        if (first && last) {
            const range = doc.createRange()
            range.setStart(first, begin)
            range.setEnd(last, end)
            out.range = view.getCFI(index, range)
        }
        return out
    }
    const append = (s, node, start) => {
        let offset = start
        for (const ch of s) {
            if (size === limit) {
                if (all) {
                    if (chunks.length === 32) return false
                    chunks.push(chunk())
                    text = locator = ''
                }
                page++
                size = 0
            }
            if (!size && !ch.trim()) {
                offset += ch.length
                continue
            }
            if (all || page === part) {
                if (!locator) {
                    if (all && page >= 32) return false
                    const point = doc.createRange()
                    point.setStart(node, offset)
                    point.collapse(true)
                    locator = view.getCFI(index, point)
                    first = node
                    begin = offset
                }
                if (ch.trim()) {
                    last = node
                    end = offset + ch.length
                }
                text += ch
            }
            size++
            offset += ch.length
        }
        return true
    }
    for (let node; (node = walker.nextNode());) {
        if (selection && !selection.intersectsNode(node)) continue
        const parent = node.parentElement
        if (!parent || parent.closest('script, style, noscript, svg, rt, rp, [hidden], [aria-hidden="true"]')) continue
        if (parent.checkVisibility && !parent.checkVisibility({ visibilityProperty: true })) continue
        let from = selection?.startContainer === node ? selection.startOffset : 0
        let to = selection?.endContainer === node ? selection.endOffset : node.length
        // Renderer offsets use UTF-16. Never send a split surrogate pair.
        if (from && /[\uDC00-\uDFFF]/.test(node.data[from])) from++
        if (to < node.length && /[\uD800-\uDBFF]/.test(node.data[to - 1])) to--
        const value = node.data.slice(from, to)
        if (!value) continue
        const block = parent.closest('p, div, li, h1, h2, h3, h4, h5, h6, blockquote, td, section')
        if (size && size < limit && paragraph && paragraph !== block) append('\n', node, from)
        paragraph = block
        if (!append(value, node, from)) return { tooLong: true }
    }
    if (all) {
        if (text.trim()) chunks.push(chunk())
        return chunks.length ? chunks.map(chunk => ({ ...chunk, parts: chunks.length })) : null
    }
    if (!text.trim() || !locator) return null
    return { ...chunk(), part, parts: page + (size ? 1 : 0) }
}
