import test from 'node:test'
import assert from 'node:assert/strict'
import { SectionProgress, pageEndAnchor } from './assets/foliate/progress.js'

test('chapter edges distinguish explicit navigation from saved page ends', () => {
    const skip = { linear: 'no', size: 123 }
    const p = new SectionProgress([skip, { size: 100 }, skip, { size: 300 }, skip], 10, 20)
    assert.deepEqual(p.getSection(0), [1, 0])
    assert.deepEqual(p.getSection(0.25), [3, 0])
    assert.deepEqual(p.getSection(0.25, true), [1, 1])
    assert.deepEqual(p.getSection(1), [3, 1])
    assert.equal(p.getSection(1 - Number.EPSILON)[0], 3)
    assert.equal(p.getProgress(3, 0.99, 0.1).fraction, 1)
})

test('recover each saved page, including the first and last of distant chapters', () => {
    const p = new SectionProgress(Array.from({ length: 10000 }, (_, i) => ({ size: 13 + i })), 1500, 1600)
    for (const index of [0, 1, 7777, 9999]) {
        for (const count of [1, 2, 7, 37]) {
            for (let i = 0; i < count; i++) {
                const { fraction } = p.getProgress(index, i / count, 1 / count)
                const [target, local] = p.getSection(fraction, true)
                assert.equal(target, index)
                assert.equal(Math.round(pageEndAnchor(local, count) * (count - 1)), i)
            }
        }
    }
})

test('unknown sizes and empty spines have finite progress', () => {
    const empty = new SectionProgress([], 10, 20)
    assert.equal(empty.getProgress(0, 0).fraction, 0)
    assert.deepEqual(empty.getSection(1), [0, 0])
    const p = new SectionProgress([{}, { linear: 'no' }, { size: 0 }], 10, 20)
    assert.deepEqual(p.getSection(0.5), [2, 0])
    assert.equal(p.getProgress(2, 0.5).fraction, 0.75)
})
