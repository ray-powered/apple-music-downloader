package ui

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/SyngUp/amcore-hiro-go/cloudlibrary"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/internal/cloudprobe"
	"amdl/internal/domain"
)

type cloudUploadItem struct {
	id         string
	name       string
	path       string
	data       []byte
	size       int64
	sha256Hex  string
	probed     cloudlibrary.UploadMetadata
	hasArtwork bool
	meta       *cloudMetaFields
}

func (it *cloudUploadItem) openReader() (io.ReadCloser, error) {
	if it.path != "" {
		return os.Open(it.path)
	}
	return io.NopCloser(bytes.NewReader(it.data)), nil
}

func (it *cloudUploadItem) displayTitle() string {
	if it.meta != nil {
		if t := strings.TrimSpace(it.meta.title.Peek()); t != "" {
			return t
		}
	}
	if t := strings.TrimSpace(it.probed.Title); t != "" {
		return t
	}
	return fileNameStem(it.name)
}

func fileNameStem(name string) string {
	base := filepath.Base(strings.TrimSpace(name))
	if ext := filepath.Ext(base); ext != "" && len(ext) < len(base) {
		return base[:len(base)-len(ext)]
	}
	return base
}

// normalizePickedAudio ensures in-memory or test-provided files have probed
// metadata and SHA-256 digests populated before entering the upload draft.
func normalizePickedAudio(f PickedAudioFile) (PickedAudioFile, bool) {
	if f.SHA256Hex != "" && f.Size > 0 {
		return f, true
	}
	raw := f.Data
	if len(raw) == 0 && f.Path != "" {
		b, err := os.ReadFile(f.Path)
		if err != nil {
			return PickedAudioFile{}, false
		}
		raw = b
	}
	if len(raw) == 0 || int64(len(raw)) > domain.MaxCloudUploadFileBytes {
		return PickedAudioFile{}, false
	}
	req, err := cloudprobe.Audio(f.Name, raw, nil)
	if err != nil {
		return PickedAudioFile{}, false
	}
	sum := sha256.Sum256(raw)
	f.Size = int64(len(raw))
	f.SHA256Hex = hex.EncodeToString(sum[:])
	f.Probed = req.Metadata
	f.HasArtwork = len(req.Artwork) > 0
	if len(f.Artwork) == 0 && len(req.Artwork) > 0 {
		f.Artwork = req.Artwork
	}
	if f.Path != "" {
		f.Data = nil
	}
	return f, true
}

func newCloudUploadItem(id string, f PickedAudioFile) *cloudUploadItem {
	initial := f.Probed
	if strings.TrimSpace(initial.Title) == "" {
		initial.Title = fileNameStem(f.Name)
	}
	return &cloudUploadItem{
		id:         id,
		name:       f.Name,
		path:       f.Path,
		data:       f.Data,
		size:       f.Size,
		sha256Hex:  f.SHA256Hex,
		probed:     f.Probed,
		hasArtwork: f.HasArtwork,
		meta:       newCloudMetaFromUpload(initial),
	}
}

// sortCloudUploadItems orders tracks by disc number, track number, and natural
// filename so dropped album folders always appear in playback order.
func sortCloudUploadItems(items []*cloudUploadItem) {
	slices.SortStableFunc(items, func(a, b *cloudUploadItem) int {
		ad, bd := a.probed.DiscNumber, b.probed.DiscNumber
		if ad != bd {
			if ad == 0 {
				return 1
			}
			if bd == 0 {
				return -1
			}
			return cmp.Compare(ad, bd)
		}
		at, bt := a.probed.TrackNumber, b.probed.TrackNumber
		if at != bt {
			if at == 0 {
				return 1
			}
			if bt == 0 {
				return -1
			}
			return cmp.Compare(at, bt)
		}
		return naturalCompare(strings.ToLower(a.name), strings.ToLower(b.name))
	})
}

func naturalCompare(a, b string) int {
	for len(a) > 0 && len(b) > 0 {
		ad := a[0] >= '0' && a[0] <= '9'
		bd := b[0] >= '0' && b[0] <= '9'
		if ad && bd {
			na, ra := readDigits(a)
			nb, rb := readDigits(b)
			if na != nb {
				return cmp.Compare(na, nb)
			}
			if len(a)-len(ra) != len(b)-len(rb) {
				return cmp.Compare(len(a)-len(ra), len(b)-len(rb))
			}
			a, b = ra, rb
			continue
		}
		if a[0] != b[0] {
			return cmp.Compare(a[0], b[0])
		}
		a, b = a[1:], b[1:]
	}
	return cmp.Compare(len(a), len(b))
}

func readDigits(s string) (uint64, string) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	v, _ := strconv.ParseUint(s[:i], 10, 64)
	return v, s[i:]
}

// cloudAlbumMetaFields edits shared album-level fields across a multi-track
// upload batch without clobbering untouched per-track values.
type cloudAlbumMetaFields struct {
	album, artist, albumArtist *ui.Signal[string]
	genre, composer, comment   *ui.Signal[string]
	year                       *ui.Signal[string]
	compilation                *ui.Signal[int] // 0=unchanged/mixed, 1=No, 2=Yes

	baseAlbum, baseArtist, baseAlbumArtist string
	baseGenre, baseComposer, baseComment   string
	baseYear                               string
	baseComp                               int
}

func newCloudAlbumMeta(items []*cloudUploadItem) *cloudAlbumMetaFields {
	commonStr := func(get func(*cloudUploadItem) string) string {
		if len(items) == 0 {
			return ""
		}
		first := strings.TrimSpace(get(items[0]))
		for _, it := range items[1:] {
			if strings.TrimSpace(get(it)) != first {
				return ""
			}
		}
		return first
	}
	commonYear := func() string {
		if len(items) == 0 || items[0].probed.Year <= 0 {
			return ""
		}
		y := items[0].probed.Year
		for _, it := range items[1:] {
			if it.probed.Year != y {
				return ""
			}
		}
		return strconv.Itoa(y)
	}
	commonComp := 0
	if len(items) > 0 {
		first := items[0].probed.Compilation
		allSame := true
		for _, it := range items[1:] {
			if it.probed.Compilation != first {
				allSame = false
				break
			}
		}
		if allSame {
			if first {
				commonComp = 2
			} else {
				commonComp = 1
			}
		}
	}
	m := &cloudAlbumMetaFields{
		baseAlbum:       commonStr(func(it *cloudUploadItem) string { return it.probed.Album }),
		baseArtist:      commonStr(func(it *cloudUploadItem) string { return it.probed.Artist }),
		baseAlbumArtist: commonStr(func(it *cloudUploadItem) string { return it.probed.AlbumArtist }),
		baseGenre:       commonStr(func(it *cloudUploadItem) string { return it.probed.Genre }),
		baseComposer:    commonStr(func(it *cloudUploadItem) string { return it.probed.Composer }),
		baseComment:     commonStr(func(it *cloudUploadItem) string { return it.probed.Comment }),
		baseYear:        commonYear(),
		baseComp:        commonComp,
	}
	m.album = ui.NewSignal(m.baseAlbum)
	m.artist = ui.NewSignal(m.baseArtist)
	m.albumArtist = ui.NewSignal(m.baseAlbumArtist)
	m.genre = ui.NewSignal(m.baseGenre)
	m.composer = ui.NewSignal(m.baseComposer)
	m.comment = ui.NewSignal(m.baseComment)
	m.year = ui.NewSignal(m.baseYear)
	m.compilation = ui.NewSignal(m.baseComp)
	return m
}

// Recompute defaults only for untouched fields. Keep an edit relative
// to its original value even if the next selection's common value briefly
// coincides with it (notably an explicit clear followed by mixed tags).
func syncCloudAlbumMeta(d *cloudUploadDraft, next []*cloudUploadItem, replace bool) {
	prev := d.albumMeta.Peek()
	if len(next) < 2 {
		if len(next) == 1 && !replace && prev != nil {
			prev.applyToRemaining(next[0])
		}
		d.albumMeta.Set(nil)
		return
	}
	fresh := newCloudAlbumMeta(next)
	if prev == nil || replace {
		d.albumMeta.Set(fresh)
		return
	}
	refresh := func(field *ui.Signal[string], base *string, nextValue string) {
		if strings.TrimSpace(field.Peek()) == *base {
			*base = nextValue
			field.Set(nextValue)
		}
	}
	refresh(prev.album, &prev.baseAlbum, fresh.baseAlbum)
	refresh(prev.artist, &prev.baseArtist, fresh.baseArtist)
	refresh(prev.albumArtist, &prev.baseAlbumArtist, fresh.baseAlbumArtist)
	refresh(prev.genre, &prev.baseGenre, fresh.baseGenre)
	refresh(prev.composer, &prev.baseComposer, fresh.baseComposer)
	refresh(prev.comment, &prev.baseComment, fresh.baseComment)
	refresh(prev.year, &prev.baseYear, fresh.baseYear)
	if prev.compilation.Peek() == prev.baseComp {
		prev.baseComp = fresh.baseComp
		prev.compilation.Set(fresh.baseComp)
	}
}

// Collapsing a batch removes the shared editor. Preserve its pending
// edits on the remaining track, keeping per-track overrides authoritative.
func (m *cloudAlbumMetaFields) applyToRemaining(it *cloudUploadItem) {
	dst, tags := it.meta, it.probed
	apply := func(field *ui.Signal[string], original string, shared *ui.Signal[string], base string) {
		if v := shared.Peek(); strings.TrimSpace(v) != base && strings.TrimSpace(field.Peek()) == strings.TrimSpace(original) {
			field.Set(v)
		}
	}
	year := ""
	if tags.Year > 0 {
		year = strconv.Itoa(tags.Year)
	}
	apply(dst.album, tags.Album, m.album, m.baseAlbum)
	apply(dst.artist, tags.Artist, m.artist, m.baseArtist)
	apply(dst.albumArtist, tags.AlbumArtist, m.albumArtist, m.baseAlbumArtist)
	apply(dst.genre, tags.Genre, m.genre, m.baseGenre)
	apply(dst.composer, tags.Composer, m.composer, m.baseComposer)
	apply(dst.comment, tags.Comment, m.comment, m.baseComment)
	apply(dst.year, year, m.year, m.baseYear)
	if comp := m.compilation.Peek(); comp != m.baseComp && comp != 0 && (dst.compilation.Peek() == 1) == tags.Compilation {
		dst.compilation.Set(uikit.Pick(comp == 2, 1, 0))
	}
}

func (m *cloudAlbumMetaFields) override() *domain.CloudMetadataOverride {
	if m == nil {
		return nil
	}
	var o domain.CloudMetadataOverride
	changed := false
	setStr := func(dst **string, sig *ui.Signal[string], base string) {
		v := strings.TrimSpace(sig.Peek())
		if v != base {
			*dst = &v
			changed = true
		}
	}
	setStr(&o.Album, m.album, m.baseAlbum)
	setStr(&o.Artist, m.artist, m.baseArtist)
	setStr(&o.AlbumArtist, m.albumArtist, m.baseAlbumArtist)
	setStr(&o.Genre, m.genre, m.baseGenre)
	setStr(&o.Composer, m.composer, m.baseComposer)
	setStr(&o.Comment, m.comment, m.baseComment)
	if yr := strings.TrimSpace(m.year.Peek()); yr != m.baseYear {
		if v, ok := parseOptInt(yr); ok {
			o.Year = &v
			changed = true
		}
	}
	if comp := m.compilation.Peek(); comp != m.baseComp && comp != 0 {
		v := comp == 2
		o.Compilation = &v
		changed = true
	}
	if !changed {
		return nil
	}
	return &o
}

func inferBatchTitle(items []*cloudUploadItem, folderName string, albumMeta *cloudAlbumMetaFields) string {
	if albumMeta != nil {
		if a := strings.TrimSpace(albumMeta.album.Peek()); a != "" {
			return a
		}
	}
	if len(items) == 0 {
		return strings.TrimSpace(folderName)
	}
	if len(items) == 1 {
		return items[0].displayTitle()
	}
	if common := strings.TrimSpace(items[0].probed.Album); common != "" {
		same := true
		for _, it := range items[1:] {
			if strings.TrimSpace(it.probed.Album) != common {
				same = false
				break
			}
		}
		if same {
			return common
		}
	}
	if fn := strings.TrimSpace(folderName); fn != "" {
		return fn
	}
	if firstAlbum := strings.TrimSpace(items[0].probed.Album); firstAlbum != "" {
		return firstAlbum
	}
	return items[0].displayTitle()
}

func trackIndexLabel(items []*cloudUploadItem, idx int) string {
	it := items[idx]
	multiDisc := false
	for _, other := range items {
		if other.probed.DiscNumber > 1 {
			multiDisc = true
			break
		}
	}
	tn := it.probed.TrackNumber
	if tn <= 0 {
		tn = idx + 1
	}
	if multiDisc && it.probed.DiscNumber > 0 {
		return strconv.Itoa(it.probed.DiscNumber) + "-" + padTwo(tn)
	}
	return padTwo(tn)
}

func padTwo(n int) string {
	if n >= 0 && n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}
