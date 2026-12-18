//go:build !windows

package app

// Other platforms use the editor's normal widget focus request.
func (r *bookReader) focusReaderControls() {}
