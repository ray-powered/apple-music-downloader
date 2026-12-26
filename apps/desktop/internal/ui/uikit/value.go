package uikit

import (
	"fmt"
	"strconv"
)

// PendingChange is a change that waits for its dialog's confirmation.
type PendingChange struct {
	Title, Body, Verb string
	// detail is the new value, shown under the body.
	Detail       string
	Danger       bool
	Apply        func()
	AfterConfirm func(keyed bool)
	// open is the dialog's: Escape and a click beside it clear it too.
	Open bool
	// configKey and connGen let confirmDialog dismiss stale confirmations when
	// the target key becomes locked or the backend connection resets.
	ConfigKey string
	ConnGen   uint64
}

// ValueText writes a configuration value as a field shows it.
func ValueText(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

// Strs is a list value as strings: as the server sends it, or as a change
// waiting for its answer holds it.
func Strs(v any) []string {
	if l, ok := v.([]string); ok {
		return l
	}
	l, _ := v.([]any)
	out := make([]string, 0, len(l))
	for _, x := range l {
		out = append(out, ValueText(x))
	}
	return out
}
