//go:build js

package uikit

import (
	"sync"
	"syscall/js"
)

var (
	macBrowserOnce sync.Once
	macBrowser     bool
)

// MacKeys reports whether the browser runs on an Apple platform where MyGo
// maps Command to the primary shortcut modifier (⌘ / Option).
func MacKeys() bool {
	macBrowserOnce.Do(func() {
		macBrowser = detectAppleBrowser()
	})
	return macBrowser
}

func detectAppleBrowser() bool {
	global := js.Global()
	if global.IsUndefined() || global.IsNull() {
		return false
	}
	nav := global.Get("navigator")
	if nav.IsUndefined() || nav.IsNull() {
		return false
	}
	var uaPlatform string
	if uad := nav.Get("userAgentData"); !uad.IsUndefined() && !uad.IsNull() {
		uaPlatform = jsStringProp(uad, "platform")
	}
	return IsAppleBrowserPlatform(
		uaPlatform,
		jsStringProp(nav, "platform"),
		jsStringProp(nav, "userAgent"),
	)
}

func jsStringProp(obj js.Value, key string) string {
	v := obj.Get(key)
	if v.IsUndefined() || v.IsNull() || v.Type() != js.TypeString {
		return ""
	}
	return v.String()
}
