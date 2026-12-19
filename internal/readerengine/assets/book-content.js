// Chapter documents use blob URLs and remain isolated from the reader runtime.
const chapterPolicy = "default-src 'none'; style-src 'unsafe-inline' blob: data:; " +
    "img-src blob: data:; font-src blob: data:; media-src blob: data:; form-action 'none'"

const markupTypes = new Set(['application/xhtml+xml', 'text/html', 'image/svg+xml'])

// The detached search document must have the same body child indices as
// the mounted document or the CFI of a match can point at different text.
export function cleanDocument(doc) {
    if (doc.querySelector('parsererror')) throw new Error('Invalid ebook markup')
    doc.querySelectorAll('script, iframe, frame, object, embed, base, meta[http-equiv]')
        .forEach(node => node.remove())
    return doc
}

function cleanMarkup(markup, type) {
    const doc = cleanDocument(new DOMParser().parseFromString(markup, type))
    if (type !== 'image/svg+xml') {
        let head = doc.querySelector('head')
        if (!head) {
            head = doc.createElementNS(doc.documentElement.namespaceURI, 'head')
            doc.documentElement.prepend(head)
        }
        const policy = doc.createElementNS(head.namespaceURI, 'meta')
        policy.setAttribute('http-equiv', 'Content-Security-Policy')
        policy.setAttribute('content', chapterPolicy)
        head.prepend(policy)
    }
    return type === 'text/html' ? '<!doctype html>' + doc.documentElement.outerHTML
        : new XMLSerializer().serializeToString(doc)
}

function restrictMobiSections(book) {
    // Legacy MOBI uses its own cached section URLs and has no transform hook.
    for (const section of book.sections) {
        const load = section.load?.bind(section)
        if (!load) continue
        const unload = section.unload?.bind(section)
        let chapter
        section.load = async () => {
            if (chapter) return chapter
            const response = await fetch(await load())
            const type = response.headers.get('Content-Type')?.split(';', 1)[0] ?? 'text/html'
            const content = cleanMarkup(await response.text(), type)
            chapter = URL.createObjectURL(new Blob([content], { type }))
            return chapter
        }
        section.unload = () => {
            if (chapter) URL.revokeObjectURL(chapter)
            chapter = null
            unload?.()
        }
    }
}

export function restrictBookContent(book) {
    if (!book.transformTarget) {
        restrictMobiSections(book)
        return
    }
    book.transformTarget.addEventListener('load', ({ detail }) => {
        if (detail.isScript) detail.allow = false
    })
    book.transformTarget.addEventListener('data', ({ detail }) => {
        if (!markupTypes.has(detail.type)) return
        detail.data = Promise.resolve(detail.data).then(async data =>
            cleanMarkup(typeof data === 'string' ? data : await data.text(), detail.type))
    })
}
