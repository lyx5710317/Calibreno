// WebView2 buffers complete scheme responses. Let zip.js's BlobReader fetch
// only the ZIP directory and members it opens, keeping at most 2 MiB of blocks.
const blockSize = 256 * 1024
const maxBlocks = 8
const maxRequests = 3

export async function bookSource(url, size, get = fetch) {
    if (!url.endsWith('.epub') || !Number.isSafeInteger(size) || size < 4 * 1024 * 1024)
        return url

    const cache = new Map()
    const request = start => get(url, {
        headers: { Range: `bytes=${start}-${Math.min(start + blockSize, size) - 1}` },
    })
    const decode = async (response, start) => {
        const end = Math.min(start + blockSize, size)
        if (response.status !== 206 ||
            response.headers.get('Content-Range') !== `bytes ${start}-${end - 1}/${size}`)
            throw new Error('Invalid EPUB range response')
        const data = new Uint8Array(await response.arrayBuffer())
        if (data.length !== end - start) throw new Error('Incomplete EPUB range')
        return data
    }

    let first
    try {
        first = await request(0)
    } catch {
        // Some WebViews cannot send a Range header for a custom scheme.
        return url
    }
    if (first.status === 200) {
        // Range was ignored. Reuse the full response instead of fetching twice.
        const blob = await first.blob()
        if (blob.size !== size) throw new Error('Incomplete EPUB file')
        return new File([blob], url)
    }
    const head = await decode(first, 0)
    // A mislabeled MOBI still needs the original format detection path.
    if (head[0] !== 0x50 || head[1] !== 0x4b || head[2] !== 3 || head[3] !== 4)
        return url
    cache.set(0, head)
    // Keep outstanding reads separate from the LRU. An image spanning many
    // blocks must not evict a request that another ZIP member is waiting on.
    const pending = new Map()
    const waiting = []
    let active = 0
    async function load(start) {
        if (active >= maxRequests) await new Promise(resolve => waiting.push(resolve))
        else active++
        try {
            const data = await decode(await request(start), start)
            cache.set(start, data)
            if (cache.size > maxBlocks) cache.delete(cache.keys().next().value)
            return data
        } finally {
            const next = waiting.shift()
            if (next) next()
            else active--
        }
    }
    function block(start) {
        const data = cache.get(start)
        if (data) {
            cache.delete(start)
            cache.set(start, data)
            return data
        }
        if (!pending.has(start)) {
            const work = load(start).finally(() => pending.delete(start))
            pending.set(start, work)
        }
        return pending.get(start)
    }

    // Warm one ZIP block only when the foreground reader is idle. Do not
    // decode resources or create object URLs before the chapter is opened.
    async function prefetch(at) {
        if (active || !Number.isSafeInteger(at) || at < 0 || at >= size) return
        const base = at - at % blockSize
        if (cache.has(base)) return
        try { await block(base) } catch { /* The real read will retry. */ }
    }

    const offset = n => n < 0 ? Math.max(0, size + n) : Math.min(n, size)
    async function read(start, end) {
        // Do not hand the decoder a shared block that it can mutate or detach.
        const result = new Uint8Array(Math.max(0, end - start))
        const first = start - start % blockSize
        let cursor = first
        async function copy() {
            while (cursor < end) {
                const base = cursor
                cursor += blockSize
                const data = await block(base)
                const from = Math.max(start, base)
                const to = Math.min(base + data.length, end)
                result.set(data.subarray(from - base, to - base), from - start)
            }
        }
        if (end > start) {
            const count = Math.min(maxRequests, Math.ceil((end - first) / blockSize))
            try { await Promise.all(Array.from({ length: count }, copy)) }
            catch (err) { cursor = end; throw err }
        }
        return result.buffer
    }
    return {
        size, prefetch,
        arrayBuffer: () => read(0, size),
        slice: (start = 0, end = size) => ({
            arrayBuffer: () => read(offset(start), offset(end)),
        }),
    }
}
