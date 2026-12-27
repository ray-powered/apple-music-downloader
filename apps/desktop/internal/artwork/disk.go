package artwork

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const (
	// diskLimit is how much the disk cache keeps; the oldest-used covers go
	// first. Apple's CDN lets covers be cached for half a year, so a cover is
	// fetched once and read from here on later launches.
	diskLimit = 256 << 20
	// touchEvery throttles mtime updates on disk cache hits so scrolling does
	// not churn filesystem metadata on every read.
	touchEvery = time.Hour
)

// diskCache keeps fetched cover bytes, one file per URL. A nil *diskCache
// keeps nothing.
type diskCache struct {
	dir   string
	mu    sync.RWMutex
	known map[string]struct{}
}

// WithBudget bounds the decoded covers at n bytes instead of keepBytes,
// for a test of what a full cache shows.
func (c *Cache) WithBudget(n int) *Cache {
	c.keep = n
	return c
}

// WithClock reads the time from now instead of time.Now, for a test that
// lets a window rest.
func (c *Cache) WithClock(now func() time.Time) *Cache {
	c.now = now
	return c
}

// WithDisk keeps fetched covers in dir across launches and trims dir to
// diskLimit in the background. Call it before the first Get.
func (c *Cache) WithDisk(dir string) *Cache {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		slog.Warn("artwork disk cache unavailable", "dir", dir, "err", err)
		return c
	}
	c.disk = &diskCache{dir: dir}
	go c.disk.trim(diskLimit)
	return c
}

func (d *diskCache) name(url string) string {
	sum := sha256.Sum256([]byte(url))
	return hex.EncodeToString(sum[:16])
}

func (d *diskCache) path(url string) string {
	return filepath.Join(d.dir, d.name(url))
}

func (d *diskCache) has(url string) bool {
	if d == nil {
		return false
	}
	d.mu.RLock()
	_, ok := d.known[d.name(url)]
	d.mu.RUnlock()
	return ok
}

func (d *diskCache) markKnown(name string, present bool) {
	if d == nil {
		return
	}
	d.mu.Lock()
	if present {
		if d.known == nil {
			d.known = make(map[string]struct{})
		}
		d.known[name] = struct{}{}
	} else {
		delete(d.known, name)
	}
	d.mu.Unlock()
}

func (d *diskCache) getBlob(url string) (cachedBlob, bool) {
	if d == nil {
		return cachedBlob{}, false
	}
	name := d.name(url)
	p := filepath.Join(d.dir, name)
	f, err := os.Open(p)
	if err != nil {
		d.markKnown(name, false)
		return cachedBlob{}, false
	}
	info, statErr := f.Stat()
	data, err := io.ReadAll(f)
	_ = f.Close()
	if err != nil {
		return cachedBlob{}, false
	}
	d.markKnown(name, true)
	var storedAt time.Time
	if statErr == nil {
		storedAt = info.ModTime()
		now := time.Now()
		if now.Sub(info.ModTime()) >= touchEvery {
			_ = os.Chtimes(p, now, now) // marks it used for trim
		}
	}
	return cachedBlob{data: data, storedAt: storedAt}, true
}

func (d *diskCache) get(url string) ([]byte, bool) {
	b, ok := d.getBlob(url)
	return b.data, ok
}

func (d *diskCache) touch(url string) {
	if d == nil {
		return
	}
	now := time.Now()
	_ = os.Chtimes(d.path(url), now, now)
}

func (d *diskCache) put(url string, data []byte) {
	if d == nil {
		return
	}
	tmp, err := os.CreateTemp(d.dir, ".part-*")
	if err != nil {
		return
	}
	name := d.name(url)
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil || os.Rename(tmp.Name(), filepath.Join(d.dir, name)) != nil {
		_ = os.Remove(tmp.Name())
		return
	}
	d.markKnown(name, true)
}

// trim removes the least recently used covers until the cache holds at most
// limit bytes, and leftovers of interrupted writes.
func (d *diskCache) trim(limit int64) {
	type file struct {
		path string
		name string
		size int64
		used time.Time
	}
	var files []file
	var total int64
	_ = filepath.WalkDir(d.dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return nil
		}
		info, err := e.Info()
		if err != nil {
			return nil
		}
		base := filepath.Base(p)
		if base[0] == '.' && time.Since(info.ModTime()) > time.Hour {
			_ = os.Remove(p)
			return nil
		}
		if base[0] == '.' {
			return nil
		}
		files = append(files, file{p, base, info.Size(), info.ModTime()})
		total += info.Size()
		return nil
	})
	sort.Slice(files, func(i, j int) bool { return files[i].used.Before(files[j].used) })
	kept := make(map[string]struct{}, len(files))
	for _, f := range files {
		if total > limit && os.Remove(f.path) == nil {
			total -= f.size
			continue
		}
		kept[f.name] = struct{}{}
	}
	d.mu.Lock()
	if d.known == nil {
		d.known = kept
	} else {
		for k := range kept {
			d.known[k] = struct{}{}
		}
	}
	d.mu.Unlock()
}
