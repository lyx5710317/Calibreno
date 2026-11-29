// WebKit cannot expose Blob chapter documents loaded from our custom scheme.
// srcdoc inherits the reader's origin while the frame still blocks scripts.
export async function frameSource(src) {
    if (location.protocol !== 'dalibre-reader:' || !src.startsWith('blob:')) return { attributes: { src } }
    const response = await fetch(src)
    if (!response.ok) throw new Error(`Could not load chapter (${response.status})`)
    const mediaType = response.headers.get('Content-Type')?.split(';', 1)[0]
    return { attributes: { srcdoc: await response.text() }, mediaType }
}
