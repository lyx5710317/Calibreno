import assert from 'node:assert/strict'
import { setImmediate } from 'node:timers/promises'
import test from 'node:test'

import { createWheelPager } from './assets/reader-wheel.js'

function fixture(turn) {
    const turns = []
    let time = 0
    let enabled = true
    const onWheel = createWheelPager({
        isEnabled: () => enabled,
        now: () => time,
        turn: direction => {
            turns.push(direction)
            return turn?.()
        },
    })
    return {
        turns,
        setEnabled: value => { enabled = value },
        wheel(deltaY, options = {}, elapsed = 0) {
            time += elapsed
            const event = {
                deltaMode: 0,
                deltaX: 0,
                deltaY,
                cancelable: true,
                defaultPrevented: false,
                preventDefault() { this.defaultPrevented = true },
                composedPath: () => [],
                ...options,
            }
            onWheel(event)
            return event.defaultPrevented
        },
    }
}

test('mouse notches turn once in either direction regardless of wheel units', async () => {
    const input = fixture()
    assert.equal(input.wheel(100, { wheelDeltaY: -120 }), true)
    await setImmediate()
    assert.equal(input.wheel(40, { wheelDeltaY: -120 }, 110), true)
    await setImmediate()
    assert.equal(input.wheel(26, { wheelDeltaY: -80, view: { devicePixelRatio: 1.5 } }, 110), true)
    await setImmediate()
    assert.equal(input.wheel(-3, { deltaMode: 1 }, 110), true)
    await setImmediate()
    assert.equal(input.wheel(-1, { deltaMode: 2 }, 110), true)
    await setImmediate()
    assert.deepEqual(input.turns, [1, 1, 1, -1, -1])
})

test('small precision deltas accumulate and momentum cannot turn extra pages', async () => {
    const input = fixture()
    input.wheel(11)
    input.wheel(13, {}, 17)
    await setImmediate()
    assert.deepEqual(input.turns, [])

    input.wheel(17, {}, 16)
    await setImmediate()
    input.wheel(40, { wheelDeltaY: -120 }, 33)
    input.wheel(-8, {}, 30)
    input.wheel(42, { momentum: true }, 200)
    await setImmediate()
    assert.deepEqual(input.turns, [1])

    input.wheel(-48, {}, 160)
    await setImmediate()
    assert.deepEqual(input.turns, [1, -1])
})

test('a pending turn discards further wheel input instead of queueing more turns', async () => {
    let complete
    const pending = new Promise(resolve => { complete = resolve })
    const input = fixture(() => pending)
    input.wheel(100, { wheelDeltaY: -120 })
    input.wheel(100, { wheelDeltaY: -120 }, 21)
    await setImmediate()
    input.wheel(100, { wheelDeltaY: -120 }, 120)
    assert.deepEqual(input.turns, [1])
    complete()
    await setImmediate()
    input.wheel(-100, { wheelDeltaY: 120 }, 120)
    await setImmediate()
    assert.deepEqual(input.turns, [1, -1])
})

test('scrolling, pinch zoom, horizontal gestures, and nested scrolling keep default behavior', async () => {
    const input = fixture()
    input.setEnabled(false)
    assert.equal(input.wheel(100, { wheelDeltaY: -120 }), false)
    input.setEnabled(true)
    assert.equal(input.wheel(100, { ctrlKey: true }), false)
    assert.equal(input.wheel(100, { metaKey: true }), false)
    assert.equal(input.wheel(27, { deltaX: 100 }), false)

    const target = {
        nodeType: 1,
        ownerDocument: {
            defaultView: { getComputedStyle: () => ({ overflowY: 'auto' }) },
        },
        scrollTop: 30,
        scrollHeight: 100,
        clientHeight: 60,
    }
    assert.equal(input.wheel(100, { wheelDeltaY: -120, composedPath: () => [target] }), false)
    await setImmediate()
    assert.deepEqual(input.turns, [])
    target.scrollTop = 40
    assert.equal(input.wheel(100, { wheelDeltaY: -120, composedPath: () => [target] }), true)
    await setImmediate()
    assert.deepEqual(input.turns, [1])
})
