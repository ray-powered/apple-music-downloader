//go:build !js

package artwork

// WithBrowserCache is a no-op on native platforms, which use WithDisk instead.
func (c *Cache) WithBrowserCache() *Cache {
	return c
}
