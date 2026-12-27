package artwork

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// persistCompactThreshold is the encoded byte threshold above which a
	// freshly downloaded cover is compacted to maxSide before being stored
	// in persistent cache (disk / IndexedDB) and RAM raw cache.
	persistCompactThreshold = 512 << 10
)

// cachedBlob is one persisted cover entry along with optional revalidation
// metadata. Cached covers are always kept until evicted by capacity; when
// stale is true, Cache still renders data immediately and revalidates in the
// background, replacing the on-screen bitmap only once a new image decodes.
type cachedBlob struct {
	data         []byte
	etag         string
	lastModified string
	storedAt     time.Time
	expiresAt    time.Time
	stale        bool
}

type persistentStore interface {
	has(key string) bool
	get(ctx context.Context, key string) (cachedBlob, bool)
	put(key string, blob cachedBlob, signed bool)
	refreshMeta(key string, blob cachedBlob)
}

func strongETagMatch(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	return a != "" && a == b && !strings.HasPrefix(a, "W/")
}

// blobstoreObjectUUID extracts the stable lowercase UUID object name from an
// Apple blobstore cover URL (https://*.blobstore.apple.com/.../<uuid>/image),
// mirroring amcore-hiro-go/amhelper.BlobstoreCoverName without pulling server
// and media dependencies into the UI WASM binary.
func blobstoreObjectUUID(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !isBlobstoreParsedURL(u) {
		return "", false
	}
	path := u.Path
	for {
		idx := strings.Index(strings.ToLower(path), "/image")
		if idx < 0 {
			return "", false
		}
		after := idx + len("/image")
		boundary := after == len(path) || path[after] == '/'
		if boundary && idx >= 37 && path[idx-37] == '/' {
			cand := path[idx-36 : idx]
			if isCanonicalUUID(cand) {
				return strings.ToLower(cand), true
			}
		}
		path = path[after:]
	}
}

func isCanonicalUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
				return false
			}
		}
	}
	return true
}

func isBlobstoreParsedURL(u *url.URL) bool {
	if u == nil || !strings.EqualFold(u.Scheme, "https") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	const suffix = ".blobstore.apple.com"
	return len(host) > len(suffix) && strings.HasSuffix(host, suffix)
}

func isBlobstoreHost(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && isBlobstoreParsedURL(u)
}

func hasSignedQuery(query string) bool {
	low := strings.ToLower(query)
	if strings.Contains(low, "x-amz-signature=") ||
		strings.Contains(low, "x-amz-algorithm=") ||
		strings.Contains(low, "x-amz-credential=") ||
		strings.Contains(low, "x-amz-security-token=") {
		return true
	}
	if strings.Contains(low, "x-amz-date=") && strings.Contains(low, "x-amz-expires=") {
		return true
	}
	if strings.Contains(low, "signature=") && strings.Contains(low, "expires=") {
		return true
	}
	return false
}

// keyOf is what names the picture at raw in the caches:
//   - Apple blobstore UUID covers normalize to "blobstore:<uuid>" so rotating
//     signatures AND shard hostnames (store-032 vs store-037) hit the same
//     cached picture.
//   - Other presigned links (AWS SigV4/V2 query params or *.blobstore.apple.com
//     with query params) normalize to the queryless URL path.
//   - Ordinary CDN links (including ?l=zh-Hans locale variants) stay verbatim.
func keyOf(raw string) string {
	if uuid, ok := blobstoreObjectUUID(raw); ok {
		return "blobstore:" + uuid
	}
	if i := strings.IndexByte(raw, '?'); i >= 0 && (hasSignedQuery(raw[i+1:]) || isBlobstoreHost(raw[:i])) {
		return raw[:i]
	}
	return raw
}

// isSignedURL reports whether raw is a presigned or private blobstore artwork
// link whose signature can rotate or expire independently of the image bytes.
func isSignedURL(raw string) bool {
	if raw == "" {
		return false
	}
	return keyOf(raw) != raw || isBlobstoreHost(raw)
}

// isImmutableCoverURL reports whether raw points to content-addressed Apple
// artwork (mzstatic CDN or blobstore UUID object) that never mutates in place.
func isImmutableCoverURL(raw string) bool {
	if _, ok := blobstoreObjectUUID(raw); ok {
		return true
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "mzstatic.com" || strings.HasSuffix(host, ".mzstatic.com")
}

// parseResponseExpiry extracts an explicit freshness deadline from HTTP cache
// headers for non-immutable, non-presigned URLs. Immutable Apple covers and
// presigned URLs return the zero time so their cached bytes stay valid locally
// even after signature expiry.
func parseResponseExpiry(rawURL string, h http.Header, now time.Time) time.Time {
	if isImmutableCoverURL(rawURL) || isSignedURL(rawURL) || h == nil {
		return time.Time{}
	}
	if cc := strings.ToLower(h.Get("Cache-Control")); cc != "" {
		for _, part := range strings.Split(cc, ",") {
			p := strings.TrimSpace(part)
			if p == "no-cache" || p == "must-revalidate" {
				return now
			}
			if val, ok := strings.CutPrefix(p, "max-age="); ok {
				val = strings.Trim(strings.TrimSpace(val), `"`)
				if secs, err := strconv.Atoi(val); err == nil {
					if secs <= 0 {
						return now
					}
					return now.Add(time.Duration(secs) * time.Second)
				}
			}
		}
	}
	if exp := strings.TrimSpace(h.Get("Expires")); exp != "" {
		if t, err := http.ParseTime(exp); err == nil {
			return t
		}
	}
	return time.Time{}
}
