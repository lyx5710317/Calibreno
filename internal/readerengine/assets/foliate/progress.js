// assign a unique ID for each TOC item
const assignIDs = toc => {
    let id = 0
    const assignID = item => {
        item.id = id++
        if (item.subitems) for (const subitem of item.subitems) assignID(subitem)
    }
    for (const item of toc) assignID(item)
    return toc
}

const flatten = items => items
    .map(item => item.subitems?.length
        ? [item, flatten(item.subitems)].flat()
        : item)
    .flat()

export class TOCProgress {
    async init({ toc, ids, splitHref, getFragment }) {
        assignIDs(toc)
        const items = flatten(toc)
        const grouped = new Map()
        for (const [i, item] of items.entries()) {
            const [id, fragment] = await splitHref(item?.href) ?? []
            const value = { fragment, item }
            if (grouped.has(id)) grouped.get(id).items.push(value)
            else grouped.set(id, { prev: items[i - 1], items: [value] })
        }
        const map = new Map()
        for (const [i, id] of ids.entries()) {
            if (grouped.has(id)) map.set(id, grouped.get(id))
            else map.set(id, map.get(ids[i - 1]))
        }
        this.ids = ids
        this.map = map
        this.getFragment = getFragment
    }
    getProgress(index, range) {
        if (!this.ids) return
        const id = this.ids[index]
        const obj = this.map.get(id)
        if (!obj) return null
        const { prev, items } = obj
        if (!items) return prev
        if (!range || items.length === 1 && !items[0].fragment) return items[0].item

        const doc = range.startContainer.getRootNode()
        for (const [i, { fragment }] of items.entries()) {
            const el = this.getFragment(doc, fragment)
            if (!el) continue
            if (range.comparePoint(el, 0) > 0)
                return (items[i - 1]?.item ?? prev)
        }
        return items[items.length - 1].item
    }
}

export class SectionProgress {
    constructor(sections, sizePerLoc, sizePerTimeUnit) {
        this.sizes = sections.map(s =>
            s.linear !== 'no' && Number.isFinite(s.size) && s.size > 0 ? s.size : 0)
        if (!this.sizes.some(Boolean)) {
            this.sizes = sections.map(s => s.linear === 'no' ? 0 : 1)
            if (!this.sizes.some(Boolean)) this.sizes.fill(1)
        }
        this.sizePerLoc = sizePerLoc
        this.sizePerTimeUnit = sizePerTimeUnit
        this.offsets = [0]
        let total = 0
        for (const size of this.sizes) this.offsets.push(total += size)
        this.sizeTotal = total
        this.sectionFractions = this.offsets.map(offset => total ? offset / total : 0)
    }
    // get progress given index of and fractions within a section
    getProgress(index, fractionInSection, pageFraction = 0) {
        const { sizes, sizePerLoc, sizePerTimeUnit, sizeTotal } = this
        const sizeInSection = sizes[index] ?? 0
        const sizeBefore = this.offsets[index] ?? 0
        const size = sizeBefore + fractionInSection * sizeInSection
        const nextSize = sizeBefore + Math.max(0, Math.min(1, fractionInSection + pageFraction)) * sizeInSection
        const remainingTotal = sizeTotal - size
        const remainingSection = (1 - fractionInSection) * sizeInSection
        return {
            fraction: sizeTotal ? nextSize / sizeTotal : 0,
            section: {
                current: index,
                total: sizes.length,
            },
            location: {
                current: Math.floor(size / sizePerLoc),
                next: Math.floor(nextSize / sizePerLoc),
                total: Math.ceil(sizeTotal / sizePerLoc),
            },
            time: {
                section: remainingSection / sizePerTimeUnit,
                total: remainingTotal / sizePerTimeUnit,
            },
        }
    }
    // the inverse of `getProgress`
    // get index of and fraction in section based on total fraction
    getSection(fraction, pageEnd = false) {
        const edges = this.sectionFractions
        if (!this.sizeTotal) return [0, 0]
        const value = Number.isFinite(fraction) ? Math.min(1, Math.max(0, fraction)) : 0
        // A saved paginated position reports the end of a page. At a chapter
        // boundary it belongs to the preceding non-empty reading section.
        const trailing = value === 1 || (pageEnd && value > 0)
        let low = 0, high = this.sizes.length - 1
        while (low < high) {
            const mid = Math.floor((low + high) / 2)
            if (trailing ? edges[mid + 1] >= value : edges[mid + 1] > value) high = mid
            else low = mid + 1
        }
        const start = edges[low], end = edges[low + 1]
        return [low, (value - start) / (end - start)]
    }
}

// Paginator anchors span the first to last page, while progress reports
// page numbers divided by the number of pages. Invert after layout.
export function pageEndAnchor(fraction, count) {
    if (!(count > 1)) return 0
    const page = Math.ceil(fraction * count - 1e-8)
    return Math.max(0, Math.min(1, (page - 1) / (count - 1)))
}
