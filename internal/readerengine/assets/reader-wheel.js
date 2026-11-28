const gestureIdle = 150
const pixelThreshold = 40

function isWholeTick(value) {
    const nearest = Math.round(value / 120) * 120
    return nearest >= 120 && Math.abs(value - nearest) <= 1
}

export function canScrollInside(event, direction) {
    for (const node of event.composedPath?.() ?? []) {
        if (node.nodeType !== 1) continue
        const doc = node.ownerDocument
        if (node === doc.documentElement || node === doc.body) continue
        const remaining = node.scrollHeight - node.clientHeight
        if (remaining <= 1) continue
        const { overflowY } = doc.defaultView.getComputedStyle(node)
        if (overflowY !== 'auto' && overflowY !== 'scroll') continue
        if (direction > 0 ? node.scrollTop < remaining - 1 : node.scrollTop > 1) return true
    }
    return false
}

// Share one handler across the reader document and chapter frames so a
// trackpad gesture stays locked even if turning the page replaces a frame.
export function createWheelPager({ isEnabled, turn, now = () => performance.now() }) {
    let lastAt = -Infinity
    let lastDirection = 0
    let distance = 0
    let preciseGesture = false
    let turned = false
    let turning = false

    function reset() {
        lastAt = -Infinity
        lastDirection = 0
        distance = 0
        preciseGesture = false
        turned = false
    }

    function onWheel(event) {
        if (!isEnabled()) {
            reset()
            return
        }
        if (event.defaultPrevented || event.ctrlKey || event.metaKey || event.shiftKey) return

        // Some WebViews choose the delta units when deltaMode is first read.
        const mode = event.deltaMode
        const { deltaX, deltaY } = event
        if (!deltaY || !Number.isFinite(deltaY) || Math.abs(deltaX) > Math.abs(deltaY)) return
        const direction = Math.sign(deltaY)
        if (canScrollInside(event, direction)) {
            reset()
            return
        }
        if (event.cancelable) event.preventDefault()

        const time = now()
        if (time - lastAt >= gestureIdle) reset()
        if (direction !== lastDirection) distance = 0
        lastAt = time
        lastDirection = direction
        if (event.momentum === true) {
            turned = true
            return
        }

        // WebView2 and WKWebView can both report physical wheel notches as
        // pixels. A whole legacy wheel tick helps identify those events.
        // Chromium may express the legacy tick in device-pixel-scaled units.
        const legacyTick = Math.abs(event.wheelDeltaY)
        const deviceScale = event.view?.devicePixelRatio ?? 1
        const discrete = mode !== 0 || isWholeTick(legacyTick) || isWholeTick(legacyTick * deviceScale)
        preciseGesture ||= !discrete
        if (preciseGesture) {
            if (turned) return
            distance += Math.abs(deltaY)
            if (distance < pixelThreshold) return
        }

        turned = true
        if (turning) return
        turning = true
        void Promise.resolve().then(() => turn(direction))
            .catch(err => console.warn('Could not turn the page', err))
            .finally(() => { turning = false })
    }

    onWheel.reset = reset
    return onWheel
}
