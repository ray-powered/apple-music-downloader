package uikit

import (
	"fmt"
	"strconv"
)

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
