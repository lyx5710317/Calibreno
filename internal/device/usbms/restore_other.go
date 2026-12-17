//go:build !windows

package usbms

import "os"

func publishReadingFile(root *os.Root, tmp, final string) error {
	return root.Link(tmp, final)
}
