import assert from 'node:assert/strict'
import test from 'node:test'
import { findInBook, searchRange, findBookQuotes, findEvidence, quoteRange, rangesRead, withinReadBoundary } from './assets/reader-search.js'
import * as CFI from './assets/foliate/epubcfi.js'

// Minimal text DOM with real Foliate CFI serialization and resolution.
function section(paragraphs) {
    const nodes = []
    const doc = {
        querySelector: () => null, querySelectorAll: () => [],
        createTreeWalker: () => {
            let i = 0
            return { nextNode: () => nodes[i++], set currentNode(n) { i = nodes.indexOf(n) + 1 } }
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

test('book quotations count distinct positions across the entire book, not sampled snippets', async () => {
    const { view, opened } = fixture()
    const unique = '信号消失前，他又听见两次鸣笛。'
    const duplicate = '信号消失前'
    const book = section([unique, ...Array.from({ length: 350 }, (_, i) => '正文第' + i + '行。'),
        '最后一段藏着一句话。', '信号消失前，他正在开门。', '甲甲甲甲甲甲甲'])
    view.book.sections[0].createDocument = async () => book.doc
    const matches = await findBookQuotes(view, [duplicate + '，', '甲甲甲甲甲甲', '最后一段藏着一句话。', unique])
    assert.deepEqual(opened, [1, 2])
    assert.deepEqual(matches.map(x => [x.index, x.text]), [[2, '最后一段藏着一句话。'], [3, unique]])
    view.book.sections[2].createDocument = async () => section([unique]).doc
    assert.deepEqual(await findBookQuotes(view, [unique]), [])
    view.book.sections[2].linear = 'no'
    assert.equal((await findBookQuotes(view, [unique])).length, 1)
})

test('exact ranges bridge inline nodes and chunk overlap, retaining UTF-16 locations and punctuation', async () => {
    const { view } = fixture()
    const query = 'A𠀀B，绿色 的信号灯。'
    const endOfChunk = '船夫又回到岸边'
    const lead = '𠀀'.repeat(495) + endOfChunk + '天空'
    const book = section([[lead + 'A𠀀B，绿', '色\n　的信号灯。' + '水'.repeat(550)], '跨段的开头', '跨段的结尾'])
    const { nodes, doc } = book
    view.book.sections = [{ createDocument: async () => doc }]
    const hits = await findBookQuotes(view, [query, endOfChunk, query.toLowerCase(),
        query.replace('，', ','), '跨段的开头跨段的结尾'])
    assert.deepEqual(hits.map(h => h.text), [query, endOfChunk])
    const { locator, range } = hits[0]
    const span = quoteRange(view, doc, 0, locator, range, query)
    assert.equal(span.startContainer, nodes[0])
    assert.equal(span.startOffset, lead.length)
    assert.equal(span.endContainer, nodes[1])
    assert.equal(span.endOffset, '色\n　的信号灯。'.length)
    assert.equal(quoteRange(view, doc, 0, hits[1].locator, range, query), null)
    assert.equal(quoteRange(view, doc, 0, locator, range, query.replace('绿', '蓝')), null)
    const longest = '甲' + '𠀀'.repeat(118) + '乙'
    view.book.sections[0].createDocument = async () => section(['文'.repeat(511) + longest]).doc
    assert.equal((await findBookQuotes(view, [longest])).length, 1)
})

test('quotation lookup omits hidden text, ruby readings and navigation labels', async () => {
    const { view } = fixture()
    const query = '远处传来三声钟响'
    const book = section([query, ['远处传来', '不读注音部分', '三声钟响'], query])
    const { doc, nodes } = book
    nodes[0].parentElement.style = { display: 'none' }
    nodes[2].parentElement.closest = selector => selector.includes('rt,') ? nodes[2].parentElement : null
    nodes[4].parentElement.closest = selector => selector.includes('nav,') ? nodes[4].parentElement : null
    view.book.sections = [{ createDocument: async () => doc }]
    const hits = await findBookQuotes(view, [query, '不读注音部分'])
    assert.equal(hits.length, 1)
    assert.equal(view.resolveCFI(hits[0].locator).anchor(doc).startContainer, nodes[1])
})

test('no quote links survive a partial, cancelled, oversized or invalid scan', async () => {
    const { view, opened } = fixture()
    const query = ['小南也叫阿南。']
    for (const invalid of [[], Array(9).fill(query[0]), [undefined], ['短句'], ['长'.repeat(121)]])
        assert.equal(await findBookQuotes(view, invalid), null)
    assert.deepEqual(opened, [])
    assert.equal(await findBookQuotes(view, query, () => opened.length === 2), null)
    assert.deepEqual(opened, [0, 1])
    view.book.sections[2].createDocument = async () => { throw Error('unreadable section') }
    assert.equal(await findBookQuotes(view, query), null)
    const huge = section(['a'])
    huge.nodes[0].length = 17 * 1024 * 1024
    view.book.sections[2].createDocument = async () => huge.doc
    assert.equal(await findBookQuotes(view, query), null)
})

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

test('follow-up checks the entire range through the exact visible page end', async () => {
    const { view, page, nodes, opened, sections } = fixture()
    const current = view.getCFI(1, page)
    const old = sections[0].doc.createRange()
    old.setStart(sections[0].nodes[0], 0)
    old.setEnd(sections[0].nodes[0], 4)
    const earlier = view.getCFI(0, old)
    assert.equal(await rangesRead(view, [earlier, current, earlier]), true)
    assert.deepEqual(opened, [0])
    assert.equal(await rangesRead(view, Array(64).fill(current)), true)
    page.setEnd(nodes[1], 1)
    assert.equal(withinReadBoundary(view, CFI.collapse(current)), true)
    assert.equal(await rangesRead(view, [earlier, current]), false)
    assert.equal(await rangesRead(view, [current]), false)
    assert.equal(await rangesRead(view, [earlier]), true)
})

test('missing, invalid, non-range and cross-document anchors never authorize history', async () => {
    const { view, page, opened } = fixture()
    const current = view.getCFI(1, page)
    for (const input of [null, [], [null], [current, ''], [CFI.collapse(current)],
        Array(65).fill(current), [current, view.getCFI(2, page)],
        [current.replace('!', '!/2000')], [current.replace(/:[0-9]+\)$/, ':9999)')],
        [current.replace(',', ',/6/6!')], [current.replace(')', ',/1:1)')],
        ['epubcfi(/6/4!/2,/1:0,/1:0)'], [current, 'notCFI']]) {
        assert.equal(await rangesRead(view, input), false, String(input))
    }
    assert.deepEqual(opened, [])
    assert.equal(await rangesRead(view, [current], () => true), false)
    view.renderer.getPageRange = () => null
    assert.equal(await rangesRead(view, [current]), false)
})

test('range checks fail if older sections cannot open or the reader turns back while waiting', async () => {
    const { view, page, nodes, sections } = fixture()
    const current = view.getCFI(1, page)
    const r = sections[0].doc.createRange()
    r.setStart(sections[0].nodes[0], 0)
    r.setEnd(sections[0].nodes[0], 1)
    const earlier = view.getCFI(0, r)
    view.book.sections[0].createDocument = async () => { throw new Error('offline') }
    assert.equal(await rangesRead(view, [earlier]), false)
    view.book.sections[0].createDocument = async () => {
        page.setEnd(nodes[1], 1)
        return sections[0].doc
    }
    assert.equal(await rangesRead(view, [current, earlier]), false)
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

test('overview retains a short middle or final section and both ends after paragraph thinning', async () => {
    for (const sizes of [[95, 1], [60, 2, 59], [96], [100, 1, 1], Array(12).fill(96)]) {
        const { view } = fixture()
        let n = 0
        const parts = sizes.map(length => section(Array.from({ length }, () => '段落' + n++)))
        view.book.sections = parts.map(({ doc }) => ({ createDocument: async () => doc }))
        const result = await findEvidence(view, [], true, () => false)
        assert.equal(result.partial, false)
        assert.equal(result.sources.length, 12)
        assert.deepEqual([...new Set(result.sources.map(s => s.section))], sizes.map((_, i) => i + 1))
        const positions = result.sources.map(s => Number(s.text.slice(2)))
        assert.equal(positions[0], 0)
        assert.equal(positions.at(-1), n - 1)
        assert.ok(positions.every((v, i) => !i || positions[i - 1] < v))
        for (const source of result.sources) {
            const { index, anchor } = view.resolveCFI(source.range)
            assert.equal(index, source.section - 1)
            const r = anchor(parts[index].doc)
            assert.equal(r.startContainer.data.slice(r.startOffset, r.endOffset), source.text)
        }
    }
})

test('overview samples unique passages across many sections, keeping the first and last', async () => {
    const { view } = fixture()
    view.book.sections = Array.from({ length: 150 }, (_, i) => ({
        createDocument: async () => section(['重复标题', '这是第' + i + '节特有的正文。']).doc,
    }))
    const { sources } = await findEvidence(view, [], true, () => false)
    assert.equal(sources.length, 12)
    assert.equal(new Set(sources.map(s => s.text)).size, 12)
    assert.equal(new Set(sources.map(s => s.section)).size, 12)
    assert.equal(sources[0].section, 1)
    assert.equal(sources.at(-1).section, 150)
    assert.ok(sources.some(s => s.section > 60 && s.section < 90))
})

test('the latest overview sample ends at the frozen page even when its section is tiny', async () => {
    const { view, opened } = fixture()
    const long = section(Array.from({ length: 95 }, (_, i) => '旧段落' + i))
    view.book.sections[0].createDocument = async () => long.doc
    const { sources, boundary } = await findEvidence(view, [], false, () => false)
    assert.equal(sources.length, 12)
    assert.equal(sources.at(-1).text, '小南也叫阿南。')
    assert.ok(!sources.some(s => /王子|密探|令牌/.test(s.text)))
    assert.ok(withinReadBoundary(view, boundary))
    assert.deepEqual(opened, [])
})

test('offline find groups chapters and keeps short original ranges independent from quote validation', async () => {
    const { view } = fixture()
    const { doc } = section([['第一段繁體', '書和簡體書'], '第二段体书'])
    view.book.sections[0] = { id: 'ch1', createDocument: async () => doc }
    view.book.splitTOCHref = href => [href]
    const toc = [{ href: 'ch1', label: '第一章' }]
    const result = await findInBook(view, toc, '体书', true, 0)
    assert.equal(result.total, 3)
    assert.deepEqual(result.hits.map(x => x.text), ['體書', '體書', '体书'])
    const h = result.hits[0]
    assert.equal(h.chapter, '第一章')
    assert.ok(searchRange(view, doc, 0, h.locator, h.range, h.text))
    assert.equal(searchRange(view, doc, 0, h.locator, h.range, '体书'), null)
    assert.equal(quoteRange(view, doc, 0, h.locator, h.range, h.text), null)
    assert.equal((await findInBook(view, toc, '体书', false, 0)).total, 1)
})

test('offline find counts beyond a page and does not duplicate chunk boundaries', async () => {
    const { view } = fixture()
    const { doc } = section(['𠀀'.repeat(511) + 'AbC𠀀', 'abc'.repeat(85)])
    view.book.sections[0].createDocument = async () => doc
    for (const [offset, size] of [[0, 40], [40, 40], [80, 6]]) {
        const result = await findInBook(view, [], 'aBc', false, offset)
        assert.equal(result.total, 86)
        assert.equal(result.hits.length, size)
        for (const h of result.hits) assert.ok(searchRange(view, doc, 0, h.locator, h.range, h.text))
    }
    assert.equal((await findInBook(view, [], '𠀀', true, 0)).total, 512)
    assert.equal(await findInBook(view, [], 'abc', true, 0, () => true), null)
    assert.equal(await findInBook(view, [], '', true, 0), null)
    assert.equal(await findInBook(view, [], 'a'.repeat(121), false, 0), null)
    view.book.sections[2].createDocument = async () => { throw Error('unavailable') }
    assert.equal(await findInBook(view, [], 'abc', true, 0), null)
})
