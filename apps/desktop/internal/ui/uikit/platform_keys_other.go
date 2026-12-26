//go:build !js

package uikit

import "runtime"

// MacKeys reports whether shortcut hints should use Apple modifier names (⌘ / Option).
func MacKeys() bool {
	return runtime.GOOS == "darwin" || runtime.GOOS == "ios"
}
