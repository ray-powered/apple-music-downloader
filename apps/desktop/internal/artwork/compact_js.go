//go:build js

package artwork

import (
	"context"

	"amdl/apps/desktop/internal/browserimage"
)

// compactForCache offloads oversized cover compaction (> persistCompactThreshold)
// to the browser artwork worker pool so multi-megabyte uploaded covers persist
// compactly in IndexedDB and stay eligible for RAM reuse without blocking the
// Go/WASM event loop.
func compactForCache(ctx context.Context, data []byte) []byte {
	if len(data) <= persistCompactThreshold {
		return data
	}
	out, err := browserimage.Compact(ctx, data, maxSide)
	if err == nil && len(out) > 0 && len(out) < len(data) {
		return out
	}
	return data
}
