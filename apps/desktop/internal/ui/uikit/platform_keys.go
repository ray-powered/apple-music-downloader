package uikit

import "strings"

// FieldShortcutLabel returns the search field focus shortcut label for the
// active keyboard convention.
func FieldShortcutLabel(mac bool) string {
	if mac {
		return "⌘L"
	}
	return "Ctrl L"
}

// SubmitShortcutLabel returns the link submit shortcut label for the active
// keyboard convention.
func SubmitShortcutLabel(mac bool) string {
	if mac {
		return "⌘↵"
	}
	return "Ctrl ↵"
}

// IsAppleBrowserPlatform reports whether the browser navigator fields indicate
// an Apple host where Command (⌘) and Option are the primary shortcut keys.
func IsAppleBrowserPlatform(uaPlatform, navPlatform, userAgent string) bool {
	if p := strings.ToLower(strings.TrimSpace(uaPlatform)); p != "" {
		return isAppleToken(p)
	}
	if p := strings.ToLower(strings.TrimSpace(navPlatform)); p != "" {
		return strings.HasPrefix(p, "mac") || isAppleMobileToken(p)
	}
	ua := strings.ToLower(userAgent)
	if strings.Contains(ua, "windows") || strings.Contains(ua, "android") {
		return false
	}
	return strings.Contains(ua, "macintosh") || strings.Contains(ua, "mac os x") || isAppleMobileToken(ua)
}

func isAppleToken(s string) bool {
	return strings.Contains(s, "mac") || isAppleMobileToken(s)
}

func isAppleMobileToken(s string) bool {
	return strings.Contains(s, "iphone") || strings.Contains(s, "ipad") || strings.Contains(s, "ipod")
}
