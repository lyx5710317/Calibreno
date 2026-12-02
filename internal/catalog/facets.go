package catalog

import (
	"slices"
	"strings"

	"dalibre/internal/calibre"
)

type facetMatcher struct {
	groups   map[FilterKind][]Filter
	tags     []string
	anyTag   bool
	bookTags []string // Reused within one Apply call.
}

func newFacetMatcher(filters []Filter, anyTag bool) facetMatcher {
	f := facetMatcher{anyTag: anyTag}
	for _, filter := range filters {
		switch filter.Kind {
		case NoFilter:
		case ByTag:
			if tag := strings.ToLower(tagPath(filter.Value)); tag != "" {
				f.tags = append(f.tags, tag)
			}
		default:
			if f.groups == nil {
				f.groups = make(map[FilterKind][]Filter)
			}
			f.groups[filter.Kind] = append(f.groups[filter.Kind], filter)
		}
	}
	return f
}

func (f *facetMatcher) matches(b *calibre.Book) bool {
	for _, group := range f.groups {
		if !slices.ContainsFunc(group, func(filter Filter) bool { return matchFilter(b, filter) }) {
			return false
		}
	}
	if len(f.tags) == 0 {
		return true
	}
	f.bookTags = f.bookTags[:0]
	for _, tag := range b.Tags {
		f.bookTags = append(f.bookTags, strings.ToLower(tagPath(tag)))
	}
	hasBranch := func(parent string) bool {
		return slices.ContainsFunc(f.bookTags, func(path string) bool { return tagContainsFolded(parent, path) })
	}
	if f.anyTag {
		return slices.ContainsFunc(f.tags, hasBranch)
	}
	return !slices.ContainsFunc(f.tags, func(parent string) bool { return !hasBranch(parent) })
}

// TagContains reports whether a tag is the given parent or one of its
// descendants. Only full slash-separated segments match.
func TagContains(parent, path string) bool {
	return tagContainsFolded(strings.ToLower(tagPath(parent)), strings.ToLower(tagPath(path)))
}

func tagContainsFolded(parent, path string) bool {
	suffix, ok := strings.CutPrefix(path, parent)
	return parent != "" && ok && (suffix == "" || suffix[0] == '/' && TagParent(path) != "")
}

// TagParent returns the parent of a normalized tag path. Tags with empty
// segments remain literal tag values.
func TagParent(path string) string {
	last := strings.LastIndexByte(path, '/')
	if last <= 0 || last == len(path)-1 || path[0] == '/' || strings.Contains(path, "//") {
		return ""
	}
	return path[:last]
}

// tagPath keeps the display spelling and removes whitespace around segments.
func tagPath(tag string) string {
	tag = strings.TrimSpace(tag)
	for segment := range strings.SplitSeq(tag, "/") {
		if segment != strings.TrimSpace(segment) {
			parts := strings.Split(tag, "/")
			for i, part := range parts {
				parts[i] = strings.TrimSpace(part)
			}
			return strings.Join(parts, "/")
		}
	}
	return tag
}

func countTagBranches(counts map[string]Count, seen map[string]struct{}, tag string) {
	path := tagPath(tag)
	for path != "" {
		key := strings.ToLower(path)
		count := counts[key]
		if count.N == 0 || path < count.Value {
			count.Value = path
		}
		if _, ok := seen[key]; !ok {
			count.N++
			seen[key] = struct{}{}
		}
		counts[key] = count
		path = TagParent(path)
	}
}
