package main

import (
	"errors"

	"github.com/egoist/mygo"
	"golang.org/x/sys/windows/registry"

	"dalibre/internal/app"
)

// A portable full build can supply missing links, but must not take them
// away from another installation. HKCR includes per-machine registrations.
func registerUnclaimedLinks() {
	for _, scheme := range []string{app.LinkScheme, app.LegacyLinkScheme} {
		k, err := registry.OpenKey(registry.CLASSES_ROOT, scheme+`\shell\open\command`, registry.QUERY_VALUE)
		if err == nil {
			k.Close()
			continue
		}
		if errors.Is(err, registry.ErrNotExist) {
			_ = mygo.App.RegisterURLScheme(scheme)
		}
	}
}
