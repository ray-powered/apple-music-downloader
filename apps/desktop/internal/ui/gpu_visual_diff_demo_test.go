//go:build !js

package ui

import (
	"net/http"
	"testing"
	"time"

	"amdl/apps/desktop/internal/testkit"
	"amdl/internal/demo"
)

// gpuDiffDemoOver fixes the demo clock on both sides of a GPU comparison.
// Settings can show the server start minute even behind an open dialog.
func gpuDiffDemoOver(t *testing.T, routes map[string]http.HandlerFunc) (*App, func(until func() bool)) {
	t.Helper()
	backend := demo.New(func() time.Time { return gpuDiffFixedNow })
	rt := testkit.Override(backend.Transport(), routes)
	return threadApp(t, remoteSettings(), testkit.Client(t, demo.Address, rt), rt)
}
