// WebView2 buffers complete scheme responses. Let zip.js's BlobReader fetch
// only the ZIP directory and members it opens, keeping at most 2 MiB of blocks.
const blockSize = 256 * 1024
const maxBlocks = 8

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
    cache.set(0, Promise.resolve(head))

    function block(start) {
        let data = cache.get(start)
        if (data) cache.delete(start)
        else {
            data = request(start).then(res => decode(res, start))
            data.catch(() => {
                if (cache.get(start) === data) cache.delete(start)
            })
        }
        cache.set(start, data)
        if (cache.size > maxBlocks) cache.delete(cache.keys().next().value)
        return data
    }

    const offset = n => n < 0 ? Math.max(0, size + n) : Math.min(n, size)
    async function read(start, end) {
        // Do not hand the decoder a shared block that it can mutate or detach.
        const result = new Uint8Array(Math.max(0, end - start))
        for (let pos = start; pos < end;) {
            const base = pos - pos % blockSize
            const data = await block(base)
            const next = Math.min(base + data.length, end)
            result.set(data.subarray(pos - base, next - base), pos - start)
            pos = next
        }
        return result.buffer
    }
    return {
        size,
        arrayBuffer: () => read(0, size),
        slice: (start = 0, end = size) => ({
            arrayBuffer: () => read(offset(start), offset(end)),
        }),
    }
}
