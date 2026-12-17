package clippings

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Export creates a new file only, even if the save dialog confirms overwrite.
// TXT retains original Kindle records. Markdown treats the local text
// as literal text, including any embedded HTML or image links.
func Export(name string, g Group, markdown bool) error {
	ext := ".txt"
	if markdown {
		ext = ".md"
	}
	if len(g.Clips) == 0 || !strings.EqualFold(filepath.Ext(name), ext) {
		return ErrInvalid
	}
	f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	w := bufio.NewWriter(f)
	if markdown {
		fmt.Fprintln(w, "# "+escapeHeading(g.Source)+"\n")
	}
	for _, c := range g.Clips {
		if !markdown {
			fmt.Fprintln(w, c.Raw)
			fmt.Fprintln(w, "==========")
			continue
		}
		if c.Kind != Unknown {
			fmt.Fprintln(w, "## "+escapeHeading(c.Position)+"\n")
			if c.Time != "" {
				fmt.Fprintln(w, escapeHeading(c.Time)+"\n")
			}
		}
		if text := c.CurrentText(); text != "" {
			for line := range strings.SplitSeq(text, "\n") {
				fmt.Fprintln(w, "    "+line)
			}
			fmt.Fprintln(w)
		}
	}
	err = errors.Join(w.Flush(), f.Sync(), f.Close())
	if err != nil {
		_ = os.Remove(name)
	}
	return err
}

func escapeHeading(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune("\\[]()<>!*_\x60#&~|", r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}
