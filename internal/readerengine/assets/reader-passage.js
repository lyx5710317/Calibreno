// Extract only on an explicit native command, never in the polling snapshot.
// Returned locations are local CFIs. Never put provider credentials in the page.
export function passage(view, chapter, part = 0, limit = 8000) {
    const { index, tocItem } = view.lastLocation ?? {}
    const doc = view.renderer?.getContents()?.find(x => x.index === index)?.doc
    if (!doc?.body || index == null || part < 0) return null
    let selection
    if (!chapter) {
        const sel = doc.defaultView.getSelection()
        if (!sel?.rangeCount || sel.isCollapsed) return null
        selection = sel.getRangeAt(0)
        if (!doc.body.contains(selection.commonAncestorContainer)) return null
    }
    const walker = doc.createTreeWalker(doc.body, 4) // NodeFilter.SHOW_TEXT
    let text = '', locator = '', size = 0, page = 0, paragraph = null
    const append = (s, node, start) => {
        let offset = start
        for (const ch of s) {
            if (size === limit) {
                page++
                size = 0
            }
            if (!size && !ch.trim()) {
                offset += ch.length
                continue
            }
            if (page === part) {
                if (!locator) {
                    const point = doc.createRange()
                    point.setStart(node, offset)
                    point.collapse(true)
                    locator = view.getCFI(index, point)
                }
                text += ch
            }
            size++
            offset += ch.length
        }
    }
    for (let node; (node = walker.nextNode());) {
        if (selection && !selection.intersectsNode(node)) continue
        const parent = node.parentElement
        if (!parent || parent.closest('script, style, noscript, svg, rt, rp, [hidden], [aria-hidden="true"]')) continue
        if (parent.checkVisibility && !parent.checkVisibility({ visibilityProperty: true })) continue
        const from = selection?.startContainer === node ? selection.startOffset : 0
        const to = selection?.endContainer === node ? selection.endOffset : node.length
        const value = node.data.slice(from, to)
        if (!value) continue
        const block = parent.closest('p, div, li, h1, h2, h3, h4, h5, h6, blockquote, td, section')
        if (size && size < limit && paragraph && paragraph !== block) append('\n', node, from)
        paragraph = block
        append(value, node, from)
    }
    if (!text.trim() || !locator) return null
    return { text: text.trim(), locator, chapter: tocItem?.label ?? '', part, parts: page + (size ? 1 : 0) }
}
