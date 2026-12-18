import assert from 'node:assert/strict'
import test from 'node:test'
import { passage } from './assets/reader-passage.js'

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
    return { view, selection, doc }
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
