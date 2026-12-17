package usbms

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// FAT devices do not support hard links. MoveFileEx without REPLACE_EXISTING
// publishes our verified file only if the destination is still absent.
func publishReadingFile(root *os.Root, tmp, final string) error {
	src, err := windows.UTF16PtrFromString(filepath.Join(root.Name(), tmp))
	if err != nil {
		return err
	}
	dst, err := windows.UTF16PtrFromString(filepath.Join(root.Name(), final))
	if err != nil {
		return err
	}
	return windows.MoveFileEx(src, dst, windows.MOVEFILE_WRITE_THROUGH)
}
