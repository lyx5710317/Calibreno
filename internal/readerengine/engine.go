// Package readerengine embeds the offline book renderer for the system WebView.
package readerengine

import (
	"embed"
	"io/fs"
)

//go:embed assets
var files embed.FS

// Assets contains the renderer's entry point and all its dependencies.
var Assets, _ = fs.Sub(files, "assets")
