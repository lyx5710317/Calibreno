package app

import (
	"slices"
	"strings"
	"unicode/utf8"

	"dalibre/internal/readingrecord"
)

func chapterPath(toc []readerChapter, href string) string {
	if strings.TrimSpace(href) == "" {
		return ""
	}
	return chapterPaths(toc)[href]
}

// Use the same visible titles in the local notebook and in chapter drafts.
// Index the flat TOC once, so a large notebook does not require one complete
// directory walk per note. A non-clickable heading can still be a parent.
func chapterPaths(toc []readerChapter) map[string]string {
	titles := make([]string, len(toc))
	parents := make([]int, len(toc))
	var stack []int
	labels, targets := map[string]int{}, map[string]int{}
	for i, ch := range toc {
		titles[i] = strings.Join(strings.Fields(ch.Label), " ")
		labels[strings.ToLower(titles[i])]++
		targets[ch.Href]++
		for len(stack) > 0 && toc[stack[len(stack)-1]].Depth >= ch.Depth {
			stack = stack[:len(stack)-1]
		}
		parents[i] = -1
		if len(stack) > 0 {
			parents[i] = stack[len(stack)-1]
		}
		if titles[i] != "" {
			stack = append(stack, i)
		}
	}
	paths := make(map[string]string)
	seen := make(map[string]int)
	for i, ch := range toc {
		name := titles[i]
		size := utf8.RuneCountInString(name)
		if name == "" || size > readingrecord.MaxQuestion {
			continue
		}
		if labels[strings.ToLower(name)] > 1 {
			names := []string{name}
			for j := parents[i]; j != -1; j = parents[j] {
				// Bound work for unusually deep or repetitive tables of contents.
				size += 3 + utf8.RuneCountInString(titles[j])
				if size > readingrecord.MaxQuestion {
					break
				}
				names = append(names, titles[j])
			}
			if len(names) == 1 || size > readingrecord.MaxQuestion {
				continue
			}
			slices.Reverse(names)
			name = strings.Join(names, " › ")
		}
		seen[strings.ToLower(name)]++
		if strings.TrimSpace(ch.Href) != "" && targets[ch.Href] == 1 {
			paths[ch.Href] = name
		}
	}
	for href, name := range paths {
		if seen[strings.ToLower(name)] != 1 {
			delete(paths, href)
		}
	}
	return paths
}
