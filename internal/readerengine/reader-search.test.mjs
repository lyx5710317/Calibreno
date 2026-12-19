import assert from 'node:assert/strict'
import test from 'node:test'
import { findEvidence, withinReadBoundary } from './assets/reader-search.js'
import * as CFI from './assets/foliate/epubcfi.js'

// Minimal text DOM with real Foliate CFI serialization and resolution.
function section(paragraphs) {
    const nodes = []
    const doc = {
        querySelector: () => null, querySelectorAll: () => [],
        createTreeWalker: () => {
            let i = 0
            return { nextNode: () => nodes[i++] }
        },
        createRange: () => ({
            setStart(node, offset) { this.startContainer = node; this.startOffset = offset },
            setEnd(node, offset) { this.endContainer = node; this.endOffset = offset },
            get collapsed() { return this.startContainer === this.endContainer && this.startOffset === this.endOffset },
            collapse(toStart) {
                if (toStart) this.setEnd(this.startContainer, this.startOffset)
                else this.setStart(this.endContainer, this.endOffset)
            },
            cloneRange() {
                const r = doc.createRange()
                r.setStart(this.startContainer, this.startOffset)
                r.setEnd(this.endContainer, this.endOffset)
                return r
            },
            intersectsNode(n) { return nodes.indexOf(n) <= nodes.indexOf(this.endContainer) },
            isPointInRange(n, offset) {
                return this.intersectsNode(n) && (n !== this.endContainer || offset <= this.endOffset)
            },
        }),
    }
    function element(parent) {
        const node = { ownerDocument: doc, nodeType: 1, parentNode: parent, childNodes: [] }
        parent?.childNodes.push(node)
        return node
    }
    doc.documentElement = element()
    doc.body = element(doc.documentElement)
    doc.body.contains = n => nodes.includes(n)
    for (const paragraph of paragraphs) {
        const block = element(doc.body)
        for (const data of Array.isArray(paragraph) ? paragraph : [paragraph]) {
            const parent = element(block)
            parent.closest = selector => selector.startsWith('script') ? null : block
            const n = { ownerDocument: doc, nodeType: 3, nodeValue: data, data, length: data.length,
                parentNode: parent, parentElement: parent }
            parent.childNodes.push(n)
            nodes.push(n)
        }
    }
    return { doc, nodes }
}

function fixture() {
    const sections = [
        section(['阿南是船夫。', '阿南是船夫。']),
        section([['小', '南也叫阿南。后来他加入了密探。'], '阿南拿出令牌。']),
        section(['阿南原来是王子。']),
    ]
    const { doc, nodes } = sections[1]
    const page = doc.createRange(), opened = []
    page.setStart(nodes[0], 0)
    page.setEnd(nodes[1], '南也叫阿南。'.length)
    const view = {
        lastLocation: { index: 1, fraction: 1 },
        renderer: { getPageRange: () => page, getContents: () => [{ doc, index: 1 }] },
        book: { sections: sections.map(({ doc }, i) => ({
            createDocument: async () => { opened.push(i); return doc },
        })) },
        getCFI: (i, r) => CFI.joinIndir(CFI.fake.fromIndex(i), CFI.fromRange(r)),
        resolveCFI(value) {
            const parts = CFI.parse(value)
            const index = CFI.fake.toIndex((parts.parent ?? parts).shift())
            return { index, anchor: d => CFI.toRange(d, parts) }
        },
    }
    return { view, page, nodes, opened, sections }
}

test('cut the page before matching and ranking, exclude later nodes and sections, preserve alias CFIs', async () => {
    const { view, opened, sections, page, nodes } = fixture()
    const terms = ['阿南', '小南', '密探', '王子']
    const part = await findEvidence(view, terms, false, () => false)
    assert.deepEqual(opened, [0])
    assert.deepEqual(part.sources.map(s => s.text), ['小南也叫阿南。', '阿南是船夫。'])
    assert.equal(part.through, 2)
    for (const src of part.sources) {
        const { index, anchor } = view.resolveCFI(src.range)
        assert.equal(index, src.section - 1)
        const range = anchor(sections[index].doc)
        assert.equal(range.startOffset, 0)
        if (index === 1) assert.equal(range.endOffset, page.endOffset)
    }
    assert.equal(withinReadBoundary(view, part.boundary), true)
    page.setEnd(nodes[1], 1)
    assert.equal(withinReadBoundary(view, part.boundary), false)
    assert.deepEqual((await findEvidence(view, ['王子'], false, () => false)).sources, [])
    const all = await findEvidence(view, terms, true, () => false)
    assert.ok(all.sources.some(s => s.text.includes('密探')))
    assert.ok(all.sources.some(s => s.text.includes('王子')))
    assert.equal(all.boundary, undefined)
})

test('a missing position, a cancelled scan and a backward turn do not extend the scope', async () => {
    const { view, opened, page, nodes, sections } = fixture()
    assert.equal(await findEvidence(view, [], false, () => true), null)
    assert.deepEqual(opened, [])
    view.book.sections[0].createDocument = async () => {
        page.setEnd(nodes[1], 1)
        return sections[0].doc
    }
    assert.equal(await findEvidence(view, [], false, () => false), null)
    view.renderer.getPageRange = () => null
    assert.equal(await findEvidence(view, [], false, () => false), null)
    assert.ok(await findEvidence(view, [], true, () => false))
    view.isFixedLayout = true
    assert.equal(await findEvidence(view, [], true, () => false), null)
})

test('bounded samples, incomplete sections and a keyword spanning a long paragraph chunk', async () => {
    const { view } = fixture()
    const long = section([...Array.from({ length: 250 }, (_, i) => '段落' + i), '字'.repeat(511) + '跨𠀀界'])
    view.book.sections[0].createDocument = async () => long.doc
    view.book.sections[2].createDocument = async () => { throw Error('missing chapter') }
    const overview = await findEvidence(view, [], true, () => false)
    assert.equal(overview.partial, true)
    assert.equal(overview.sources.length, 12)
    assert.equal(overview.sources[0].text, '段落0')
    const hits = await findEvidence(view, ['跨𠀀界'], true, () => false)
    assert.equal(hits.sources.length, 1)
    assert.ok(hits.sources[0].text.endsWith('跨𠀀界'))
    assert.ok(Array.from(hits.sources[0].text).length <= 512)
})

test('frequent names leave room for late evidence and higher-ranked passages', async () => {
    const { view } = fixture()
    const book = section(Array.from({ length: 350 }, (_, i) => '渡口，阿南第' + i + '次出航。'))
    view.book.sections[0].createDocument = async () => book.doc
    const hits = await findEvidence(view, ['阿南', '王子'], true, () => false)
    assert.equal(hits.sources.length, 12)
    assert.equal(hits.sources[0].section, 3)
    assert.match(hits.sources.at(-1).text, /第3[0-9]{2}次/)
    assert.equal(new Set(hits.sources.map(s => s.range)).size, 12)
    const finite = section([...Array.from({ length: 11 }, (_, i) => '王子阿南' + i), '阿南上岸'])
    view.book.sections = [{createDocument: async () => finite.doc}, view.book.sections[1]]
    const mixed = await findEvidence(view, ['阿南', '王子'], true, () => false)
    assert.equal(mixed.sources.length, 12)
    assert.equal(mixed.sources.at(-1).text, '阿南上岸')
})
