import assert from 'node:assert/strict'
import test from 'node:test'
import { passage, visiblePage } from './assets/reader-passage.js'

function fixture() {
    const nodes = ['摘录银', '行行长', '不展示', '𠀀这里是第二段'].map((data, i) => ({
        data, length: data.length,
        parentElement: {
            closest: selector => selector.startsWith('script') ? i === 2 : (i < 3 ? 1 : 2),
        },
    }))
    const range = {
        startContainer: nodes[0], startOffset: 2, endContainer: nodes[1], endOffset: 2,
        intersectsNode: n => nodes.indexOf(n) < 2,
    }
    const selection = { rangeCount: 1, isCollapsed: false, getRangeAt: () => range }
    const doc = {
        body: { contains: () => true },
        defaultView: { getSelection: () => selection },
        createRange: () => ({
            setStart(node, offset) { this.start = [nodes.indexOf(node), offset] },
            collapse() {},
        }),
        createTreeWalker: () => {
            let i = 0
            return { nextNode: () => nodes[i++] }
        },
    }
    const view = {
        lastLocation: { index: 1, tocItem: { label: '第一章' } },
        renderer: { getContents: () => [{ index: 0, doc: null }, { index: 1, doc }] },
        getCFI: (i, r) => [i, ...r.start].join('/'),
    }
    view.renderer.getPageRange = () => view.lastLocation.range
    return { view, selection, doc, nodes }
}

test('only the selection in the active document is used', () => {
    const { view, selection, doc } = fixture()
    assert.deepEqual(passage(view, false), { text: '银行行', chapter: '第一章', locator: '1/0/2', part: 0, parts: 1 })
    selection.isCollapsed = true
    assert.equal(passage(view, false), null)
    selection.isCollapsed = false
    doc.body.contains = () => false
    assert.equal(passage(view, false), null)
    view.lastLocation.index = 2
    assert.equal(passage(view, true), null)
})

test('chapter chunks preserve Unicode and skip protected content', () => {
    const { view } = fixture()
    const one = passage(view,true,0,8)
    assert.equal(one.sectionOnly, true)
    assert.equal(one.chapter, '')
    const two = passage(view,true,1,8)
    assert.equal(one.text,'摘录银行行长\n𠀀')
    assert.equal(one.parts,2)
    assert.equal(two.text,'这里是第二段')
    assert.equal(two.locator,'1/3/2')
    assert.equal(passage(view,true,2,8),null)
})

test('chapter snapshot uses the same numbered CFI chunks, never a partial batch', () => {
    const { view, doc } = fixture()
    assert.deepEqual(passage(view, true, -1, 8), [passage(view, true, 0, 8), passage(view, true, 1, 8)])
    assert.equal(passage(view, false, -1), null)
    const first = doc.createTreeWalker().nextNode()
    first.data = '字'.repeat(33)
    first.length = 33
    assert.deepEqual(passage(view, true, -1, 1), { tooLong: true })
})

test('visible page uses the renderer range, not selected text, for both columns and scroll', () => {
    for (const mode of ['single', 'double', 'scroll']) {
        const { view, selection, nodes } = fixture()
        const range = { startContainer: nodes[1], startOffset: 1, endContainer: nodes[3], endOffset: 3,
            intersectsNode: n => n !== nodes[0] }
        view.renderer.doubleSpread = mode === 'double'
        view.renderer.scrolled = mode === 'scroll'
        view.lastLocation.tocItem.href = 'one'
        view.lastLocation.fraction = 0.45
        if (mode === 'scroll') view.renderer.flushWheelPosition = () => { view.lastLocation.range = range }
        else view.lastLocation.range = range
        const page = visiblePage(view)
        assert.equal(page.text, '行长\n𠀀这')
        assert.equal(page.locator, '1/1/1')
        assert.equal(page.href, 'one')
        assert.equal(page.fraction, 0.45)
        assert.equal(passage(view, false).text, '银行行')
        assert.deepEqual(visiblePage(view, 2), { tooLong: true })
        selection.isCollapsed = true
        view.lastLocation.tocItem.href = 'two'
        assert.equal(page.href, 'one')
    }
})

test('no usable viewport never authorizes a chapter', () => {
    const { view, doc, selection } = fixture()
    assert.equal(visiblePage(view), null)
    view.lastLocation.range = { collapsed: true }
    assert.equal(visiblePage(view), null)
    view.lastLocation.range = selection.getRangeAt(0)
    view.isFixedLayout = true
    assert.equal(visiblePage(view), null)
    view.isFixedLayout = false
    doc.body.contains = () => false
    assert.equal(visiblePage(view), null)
})

test('chapter in a shared file stops at the closest following TOC anchor', () => {
    const { view, doc, nodes } = fixture()
    const anchors = new Map()
    for (const [index, id] of ['first', 'second', 'third', 'fourth'].entries())
        anchors.set(id, { index, compareDocumentPosition: other => other.index > index ? 4 : 2 })
    view.book = {
        sections: [{}, { id: 'shared.xhtml' }],
        splitTOCHref: href => href.split('#'),
        getTOCFragment: (doc, id) => anchors.get(id),
    }
    const create = doc.createRange
    doc.createRange = () => ({
        ...create(),
        selectNodeContents() { this.a = 0; this.b = 4 },
        setStartBefore(node) { this.a = node.index },
        setEndBefore(node) { this.b = node.index },
        intersectsNode(node) { return nodes.indexOf(node) >= this.a && nodes.indexOf(node) < this.b },
    })
    const toc = ['first', 'second', 'fourth', 'third'].map(id => ({ href: 'shared.xhtml#' + id }))
    view.lastLocation.tocItem.href = toc[1].href
    assert.equal(passage(view, true, -1, 8000, toc)[0].text, '行行长')
    anchors.delete('third')
    assert.equal(passage(view, true, -1, 8000, toc), null)
})

test('partial UTF-16 offsets preserve a valid local citation', () => {
    const { view, nodes } = fixture()
    view.lastLocation.range = { startContainer: nodes[3], startOffset: 1, endContainer: nodes[3],
        endOffset: 4, intersectsNode: n => n === nodes[3] }
    const page = visiblePage(view)
    assert.equal(page.text, '这里')
    assert.equal(page.locator, '1/3/2')
})
