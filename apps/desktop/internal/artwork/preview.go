package artwork

import (
	"slices"
	"weak"

	"github.com/egoist/mygo/ui"
)

// The browser has a much smaller decoded cache and no artwork directory.
// Keep a small picture for the first frame back even after a cover has been
// evicted. Only use it as a final image when big enough for that view.
// 192 images at 128² RGBA including mipmaps cost at most 16 MiB.
const (
	previewSide  = 128
	previewCount = 192
)

type previews struct {
	images    map[string]preview
	order     []string
	thumbRefs map[*ui.Bitmap]int
}

// A weak pointer lets a returning tile reuse a bitmap still live in a
// transition or awaiting collection. Evicting the thumbnail removes both.
type preview struct {
	thumb  *ui.Bitmap
	full   weak.Pointer[ui.Bitmap]
	loaded int
	signed bool
}

// Both caches are small. Move an existing key to the most recent end
// without allocating a list node per image or reordering on every draw.
func touchCover(order []string, key string) {
	i := slices.Index(order, key)
	copy(order[i:], order[i+1:])
	order[len(order)-1] = key
}

func (p *previews) retainThumb(bm *ui.Bitmap) {
	if bm == nil {
		return
	}
	if p.thumbRefs == nil {
		p.thumbRefs = make(map[*ui.Bitmap]int)
	}
	p.thumbRefs[bm]++
}

func (p *previews) releaseThumb(bm *ui.Bitmap) {
	if bm == nil || p.thumbRefs == nil {
		return
	}
	if n := p.thumbRefs[bm]; n > 1 {
		p.thumbRefs[bm] = n - 1
	} else {
		delete(p.thumbRefs, bm)
	}
}

func (p *previews) aliases(bm *ui.Bitmap) bool {
	return bm != nil && p.thumbRefs[bm] > 0
}

func (p *previews) put(template string, thumb *ui.Bitmap) {
	p.putSigned(template, thumb, false)
}

func (p *previews) putSigned(template string, thumb *ui.Bitmap, signed bool) {
	if thumb == nil {
		return
	}
	if p.images == nil {
		p.images = make(map[string]preview)
	}
	if old := p.images[template]; old.thumb != nil {
		w, h := old.thumb.Size()
		x, y := thumb.Size()
		if max(w, h) >= max(x, y) {
			thumb = old.thumb
		} else if thumb != old.thumb {
			p.releaseThumb(old.thumb)
			p.retainThumb(thumb)
		}
		touchCover(p.order, template)
		p.images[template] = preview{thumb: thumb, signed: old.signed || signed}
		return
	}
	if len(p.order) >= previewCount {
		// Evict the oldest ordinary CDN preview first so browsing hundreds of
		// catalog albums does not displace slow private/signed playlist covers.
		victimIdx := 0
		for i, k := range p.order {
			if !p.images[k].signed {
				victimIdx = i
				break
			}
		}
		victimKey := p.order[victimIdx]
		evicted := p.images[victimKey].thumb
		p.releaseThumb(evicted)
		delete(p.images, victimKey)
		p.order = slices.Delete(p.order, victimIdx, victimIdx+1)
	}
	p.order = append(p.order, template)
	p.retainThumb(thumb)
	p.images[template] = preview{thumb: thumb, signed: signed}
}

func (p *previews) get(template string) ui.ImageSource {
	if b := p.images[template].thumb; b != nil {
		touchCover(p.order, template)
		return b
	}
	return nil
}

// A small song-row thumbnail may still need to grow on a larger request.
func (p *previews) reusable(template string) *ui.Bitmap {
	if b := p.images[template].thumb; b != nil {
		if w, h := b.Size(); max(w, h) >= previewSide {
			return b
		}
	}
	return nil
}

// remember is called on eviction. A released bitmap could block painting
// while it restores its pixels, so only try intact browser tiles.
func (p *previews) remember(key string, e *entry) {
	v := p.images[key]
	if v.thumb == nil || e.pixelsReleased || e.loaded <= previewSide {
		return
	}
	if b, ok := e.img.(*ui.Bitmap); ok && b != v.thumb {
		if w, h := b.Size(); max(w, h) <= previewSide {
			return
		}
		v.full, v.loaded = weak.Make(b), e.loaded
		p.images[key] = v
	}
}

// ready returns only a matching rendition or a thumbnail large enough
// for the requested view. A different bucket must still be fetched.
func (p *previews) ready(key string, px int) (*ui.Bitmap, int) {
	v := p.images[key]
	if v.thumb == nil {
		return nil, 0
	}
	want := bucket(px)
	if v.loaded == want {
		p.images[key] = preview{thumb: v.thumb, signed: v.signed}
		if b := v.full.Value(); b != nil {
			touchCover(p.order, key)
			return b, v.loaded
		}
	}
	if w, h := v.thumb.Size(); max(w, h) >= want {
		touchCover(p.order, key)
		return v.thumb, max(w, h)
	}
	return nil, 0
}
