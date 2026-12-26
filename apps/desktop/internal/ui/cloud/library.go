package cloud

import (
	"bytes"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SyngUp/amcore-hiro-go/ampapi"
	"github.com/SyngUp/amcore-hiro-go/cloudlibrary"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
	"amdl/internal/applemusic"
	"amdl/internal/client"
	"amdl/internal/cloudprobe"
	"amdl/internal/domain"
	"amdl/internal/format"
)

type CloudTransferSource struct {
	URL             string
	Title           string
	Artist          string
	ArtworkURL      string
	Storefront      string
	SourceAccountID string
	IsPlaylist      bool
	TrackCount      int
}

type cloudMetaFields struct {
	Title, artist, album, albumArtist *ui.Signal[string]
	Genre, Composer, Comment, year    *ui.Signal[string]
	trackNum, trackCnt                *ui.Signal[string]
	DiscNum, discCnt                  *ui.Signal[string]
	Compilation                       *ui.Signal[int] // 0=No, 1=Yes
	Rating                            *ui.Signal[int] // 0..5 stars (0..100 step 20)
}

func newCloudMetaFromUpload(m cloudlibrary.UploadMetadata) *cloudMetaFields {
	num := func(n int) string {
		if n <= 0 {
			return ""
		}
		return strconv.Itoa(n)
	}
	return &cloudMetaFields{
		Title: ui.NewSignal(m.Title), artist: ui.NewSignal(m.Artist),
		album: ui.NewSignal(m.Album), albumArtist: ui.NewSignal(m.AlbumArtist),
		Genre: ui.NewSignal(m.Genre), Composer: ui.NewSignal(m.Composer),
		Comment: ui.NewSignal(m.Comment), year: ui.NewSignal(num(m.Year)),
		trackNum: ui.NewSignal(num(m.TrackNumber)), trackCnt: ui.NewSignal(num(m.TrackCount)),
		DiscNum: ui.NewSignal(num(m.DiscNumber)), discCnt: ui.NewSignal(num(m.DiscCount)),
		Compilation: ui.NewSignal(uikit.Pick(m.Compilation, 1, 0)),
		Rating:      ui.NewSignal(0),
	}
}

func newCloudMetaFromTrack(t domain.CloudTrack) *cloudMetaFields {
	num := func(n uint16) string {
		if n == 0 {
			return ""
		}
		return strconv.Itoa(int(n))
	}
	stars := int(t.Rating) / 20
	if stars > 5 {
		stars = 5
	}
	return &cloudMetaFields{
		Title: ui.NewSignal(t.Title), artist: ui.NewSignal(t.Artist),
		album: ui.NewSignal(t.Album), albumArtist: ui.NewSignal(t.AlbumArtist),
		Genre: ui.NewSignal(t.Genre), Composer: ui.NewSignal(t.Composer),
		Comment: ui.NewSignal(t.Comment), year: ui.NewSignal(num(t.Year)),
		trackNum: ui.NewSignal(num(t.TrackNumber)), trackCnt: ui.NewSignal(num(t.TrackCount)),
		DiscNum: ui.NewSignal(num(t.DiscNumber)), discCnt: ui.NewSignal(num(t.DiscCount)),
		Compilation: ui.NewSignal(uikit.Pick(t.Compilation, 1, 0)),
		Rating:      ui.NewSignal(stars),
	}
}

func parseOptInt(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, true
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

func parseOptUint16(s string) (uint16, bool) {
	n, ok := parseOptInt(s)
	if !ok || n > 65535 {
		return 0, false
	}
	return uint16(n), true
}

func (m *cloudMetaFields) uploadOverride(orig cloudlibrary.UploadMetadata) *domain.CloudMetadataOverride {
	var o domain.CloudMetadataOverride
	changed := false
	setStr := func(dst **string, sig *ui.Signal[string], base string) {
		v := strings.TrimSpace(sig.Peek())
		if v != strings.TrimSpace(base) {
			*dst = &v
			changed = true
		}
	}
	setInt := func(dst **int, sig *ui.Signal[string], base int) {
		if v, ok := parseOptUint16(sig.Peek()); ok && int(v) != base {
			n := int(v)
			*dst = &n
			changed = true
		}
	}
	setStr(&o.Title, m.Title, orig.Title)
	setStr(&o.Artist, m.artist, orig.Artist)
	setStr(&o.Album, m.album, orig.Album)
	setStr(&o.AlbumArtist, m.albumArtist, orig.AlbumArtist)
	setStr(&o.Genre, m.Genre, orig.Genre)
	setStr(&o.Composer, m.Composer, orig.Composer)
	setStr(&o.Comment, m.Comment, orig.Comment)
	setInt(&o.Year, m.year, orig.Year)
	setInt(&o.TrackNumber, m.trackNum, orig.TrackNumber)
	setInt(&o.TrackCount, m.trackCnt, orig.TrackCount)
	setInt(&o.DiscNumber, m.DiscNum, orig.DiscNumber)
	setInt(&o.DiscCount, m.discCnt, orig.DiscCount)
	comp := m.Compilation.Peek() == 1
	if comp != orig.Compilation {
		o.Compilation = &comp
		changed = true
	}
	if !changed {
		return nil
	}
	return &o
}

func (m *cloudMetaFields) trackEdit(orig domain.CloudTrack) (domain.CloudTrackEdit, bool) {
	e := domain.CloudTrackEdit{CloudID: orig.CloudID}
	changed := false
	setStr := func(dst **string, sig *ui.Signal[string], base string) {
		v := strings.TrimSpace(sig.Get())
		if v != strings.TrimSpace(base) {
			*dst = &v
			changed = true
		}
	}
	setU16 := func(dst **uint16, sig *ui.Signal[string], base uint16) {
		if v, ok := parseOptUint16(sig.Get()); ok && v != base {
			*dst = &v
			changed = true
		}
	}
	setStr(&e.Title, m.Title, orig.Title)
	setStr(&e.Artist, m.artist, orig.Artist)
	setStr(&e.Album, m.album, orig.Album)
	setStr(&e.AlbumArtist, m.albumArtist, orig.AlbumArtist)
	setStr(&e.Genre, m.Genre, orig.Genre)
	setStr(&e.Composer, m.Composer, orig.Composer)
	setStr(&e.Comment, m.Comment, orig.Comment)
	setU16(&e.Year, m.year, orig.Year)
	setU16(&e.TrackNumber, m.trackNum, orig.TrackNumber)
	setU16(&e.TrackCount, m.trackCnt, orig.TrackCount)
	setU16(&e.DiscNumber, m.DiscNum, orig.DiscNumber)
	setU16(&e.DiscCount, m.discCnt, orig.DiscCount)
	comp := m.Compilation.Get() == 1
	if comp != orig.Compilation {
		e.Compilation = &comp
		changed = true
	}
	rating := uint8(m.Rating.Get() * 20)
	if rating != orig.Rating {
		e.Rating = &rating
		changed = true
	}
	return e, changed
}

func (m *cloudMetaFields) strSignals() []*ui.Signal[string] {
	return []*ui.Signal[string]{
		m.Title, m.artist, m.album, m.albumArtist, m.Genre, m.Composer, m.Comment,
		m.year, m.trackNum, m.trackCnt, m.DiscNum, m.discCnt,
	}
}

func (m *cloudMetaFields) clone() *cloudMetaFields {
	if m == nil {
		return nil
	}
	return &cloudMetaFields{
		Title: ui.NewSignal(m.Title.Peek()), artist: ui.NewSignal(m.artist.Peek()),
		album: ui.NewSignal(m.album.Peek()), albumArtist: ui.NewSignal(m.albumArtist.Peek()),
		Genre: ui.NewSignal(m.Genre.Peek()), Composer: ui.NewSignal(m.Composer.Peek()),
		Comment: ui.NewSignal(m.Comment.Peek()), year: ui.NewSignal(m.year.Peek()),
		trackNum: ui.NewSignal(m.trackNum.Peek()), trackCnt: ui.NewSignal(m.trackCnt.Peek()),
		DiscNum: ui.NewSignal(m.DiscNum.Peek()), discCnt: ui.NewSignal(m.discCnt.Peek()),
		Compilation: ui.NewSignal(m.Compilation.Peek()), Rating: ui.NewSignal(m.Rating.Peek()),
	}
}

func (m *cloudMetaFields) copyFrom(src *cloudMetaFields) {
	if m == nil || src == nil {
		return
	}
	dsts, srcs := m.strSignals(), src.strSignals()
	for i := range dsts {
		dsts[i].Set(srcs[i].Peek())
	}
	m.Compilation.Set(src.Compilation.Peek())
	m.Rating.Set(src.Rating.Peek())
}

func (m *cloudMetaFields) numbersValid() bool {
	if m == nil {
		return true
	}
	ok := true
	for _, sig := range []*ui.Signal[string]{m.year, m.trackNum, m.trackCnt, m.DiscNum, m.discCnt} {
		if _, valid := parseOptUint16(sig.Get()); !valid {
			ok = false
		}
	}
	return ok
}

func (m *cloudAlbumMetaFields) valid() bool {
	if m == nil {
		return true
	}
	_, ok := parseOptUint16(m.Year.Get())
	return ok
}

func cloudFieldBorder(valid func() bool) style.Attr {
	return style.BorderColor(func() style.Color {
		if !valid() {
			return uitheme.AdaptiveInk.Bad
		}
		return uitheme.AdaptiveInk.Line2
	})
}

const cloudCoverMaxBytes int64 = 32 << 20

type CloudUploadDraft struct {
	// Local file/folder mode (items) or local library record mode (record != nil).
	Items           []*cloudUploadItem
	itemsRev        *ui.Signal[uint64]
	FolderName      *ui.Signal[string]
	AlbumMeta       *ui.Signal[*cloudAlbumMetaFields]
	ArtworkData     []byte
	artworkFallback bool // true when artworkData came from folder cover.jpg; false when explicitly replaced
	artworkPreview  *ui.Signal[*ui.Bitmap]
	record          *store.Record
	editingID       *ui.Signal[string]
	MetaExpanded    *ui.Signal[bool]
	Scanning        *ui.Signal[bool]
	dragOver        *ui.Signal[bool]
	ScanErr         *ui.Signal[string]
	ScanNote        *ui.Signal[string]
	coverErr        *ui.Signal[string]
	nextSeq         int
	scanInFlight    int
	coverSeq        uint64
}

func (d *CloudUploadDraft) setItems(next []*cloudUploadItem) {
	d.Items = next
	d.itemsRev.Set(d.itemsRev.Peek() + 1)
}

type cloudTransferDraft struct {
	source   CloudTransferSource
	Quality  *ui.Signal[int]
	local    *ui.Signal[int]
	Playlist *ui.Signal[string]
}

type cloudTracksDraft struct {
	Editing        *ui.Signal[*domain.CloudTrack]
	deleting       *ui.Signal[uint32]
	scroll         *ui.ScrollState
	ListEl         *ui.ListElement[uint32, uint32]
	Meta           *cloudMetaFields
	returnToUpload bool
}

type Form struct {
	mode     *ui.Signal[store.CloudDialogMode]
	Upload   *CloudUploadDraft
	Transfer *cloudTransferDraft
	Tracks   *cloudTracksDraft
}

func decodeCloudBitmap(raw []byte) *ui.Bitmap {
	if len(raw) == 0 {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	return ui.NewBitmap(img)
}

func CloudAccountLabel(acc client.Account) string {
	return uikit.AccountLabel(acc)
}

func (a View) CanOpenCloud() bool {
	return !a.Demo() && !a.HasBrowserDemo() && len(a.Store().CloudAccounts()) > 0
}

func (a View) CloudAvailable() bool {
	_ = a.RevServer().Get()
	return a.CanOpenCloud()
}

func (a View) cloudAccountRegion(id string) string {
	for _, acc := range a.Store().CloudAccounts() {
		if acc.ID == id {
			return strings.ToUpper(strings.TrimSpace(acc.Region))
		}
	}
	return ""
}

func (a View) cloudTransferTargets(src CloudTransferSource) []client.Account {
	targets := a.Store().CloudTargetAccounts(src.SourceAccountID)
	if src.SourceAccountID == "" && src.Storefront != "" {
		var other []client.Account
		for _, acc := range targets {
			if !strings.EqualFold(acc.Region, src.Storefront) {
				other = append(other, acc)
			}
		}
		targets = other
	}
	return targets
}

func (a View) CloudTransferSourceFor(p *store.AlbumPage, j *store.Job) (CloudTransferSource, bool) {
	// Cross-region catalog transfer requires a public catalog album/playlist/song;
	// private library-only items (l.*/p.*/i.*) cannot be queried via catalog APIs.
	if p != nil && (p.From.LibraryAlbum != "" ||
		ampapi.IsLibraryAlbumID(p.ID) || ampapi.IsLibraryPlaylistID(p.ID) || ampapi.IsLibrarySongID(p.ID)) {
		return CloudTransferSource{}, false
	}
	link := a.PageURL(p, j)
	if link == "" {
		return CloudTransferSource{}, false
	}
	parsed, err := applemusic.ParseURL(link, applemusic.AlbumTrackModeSong)
	if err != nil || (parsed.Type != applemusic.TypeAlbum && parsed.Type != applemusic.TypePlaylist && parsed.Type != applemusic.TypeSong) {
		return CloudTransferSource{}, false
	}
	if ampapi.IsLibraryAlbumID(parsed.ID) || ampapi.IsLibraryPlaylistID(parsed.ID) || ampapi.IsLibrarySongID(parsed.ID) ||
		ampapi.IsLibrarySongID(parsed.TrackID) {
		return CloudTransferSource{}, false
	}
	src := CloudTransferSource{
		URL:        link,
		Storefront: parsed.Storefront,
		IsPlaylist: parsed.Type == applemusic.TypePlaylist,
	}
	if p != nil {
		src.SourceAccountID = strings.TrimSpace(p.From.Account)
		src.Title = p.Hit.Name
		src.Artist = p.Hit.ArtistName
		src.ArtworkURL = p.Hit.ArtworkURL
		src.TrackCount = p.Hit.TrackCount
		if p.Status == store.SearchReady {
			if p.Album.Title != "" {
				src.Title = p.Album.Title
			}
			if p.Album.ArtistName != "" {
				src.Artist = p.Album.ArtistName
			}
			if p.Album.ArtworkURL != "" {
				src.ArtworkURL = p.Album.ArtworkURL
			}
			if p.Album.TrackCount > 0 {
				src.TrackCount = p.Album.TrackCount
			}
		}
	}
	if j != nil {
		if src.Title == "" {
			src.Title = j.Name()
		}
		if src.Artist == "" {
			src.Artist = j.ArtistName
		}
		if src.ArtworkURL == "" {
			src.ArtworkURL = j.ArtworkURL
		}
		if src.TrackCount == 0 {
			src.TrackCount = j.TotalItems
		}
	}
	return src, true
}

func (a View) CloudTransferAvailable(p *store.AlbumPage, j *store.Job) bool {
	_ = a.RevServer().Get()
	if !a.CanOpenCloud() {
		return false
	}
	src, ok := a.CloudTransferSourceFor(p, j)
	if !ok {
		return false
	}
	return len(a.cloudTransferTargets(src)) > 0
}

func (a View) defaultCloudAccount() string {
	s := a.Store()
	id := a.AppleLibraryAccount()
	if s.CloudAccountEligible(id) {
		return id
	}
	accounts := s.CloudAccounts()
	if len(accounts) == 0 {
		return ""
	}
	return accounts[0].ID
}

func NewEmptyUploadDraft(record *store.Record) *CloudUploadDraft {
	return &CloudUploadDraft{
		itemsRev:       ui.NewSignal(uint64(0)),
		FolderName:     ui.NewSignal(""),
		AlbumMeta:      ui.NewSignal[*cloudAlbumMetaFields](nil),
		artworkPreview: ui.NewSignal[*ui.Bitmap](nil),
		record:         record,
		editingID:      ui.NewSignal(""),
		MetaExpanded:   ui.NewSignal(false),
		Scanning:       ui.NewSignal(false),
		dragOver:       ui.NewSignal(false),
		ScanErr:        ui.NewSignal(""),
		ScanNote:       ui.NewSignal(""),
		coverErr:       ui.NewSignal(""),
	}
}

// OpenCloudUpload directly opens the upload dialog ready for dropping audio
// files/folders or picking them with zero intermediate menu.
func (a View) OpenCloudUpload() {
	if !a.CanOpenCloud() {
		return
	}
	id := a.defaultCloudAccount()
	if id == "" {
		return
	}
	a.Store().OpenCloudDialog(store.CloudModeUpload, id, "")
	a.SetCloudForm(&Form{mode: ui.NewSignal(store.CloudModeUpload), Upload: NewEmptyUploadDraft(nil)})
	a.SyncStore()
	a.CloudOpen().Set(true)
}

// OpenCloudUploadFile opens the upload modal pre-populated with a single
// in-memory audio file (used by tests and single-file shortcuts).
func (a View) OpenCloudUploadFile(name string, data []byte) {
	a.openCloudUploadSelection(AudioSelection{
		Files: []PickedAudioFile{{Name: name, Data: data, Size: int64(len(data))}},
	})
}

// openCloudUploadSelection opens the upload modal pre-populated with one or
// more audio files (or an album folder selection).
func (a View) openCloudUploadSelection(sel AudioSelection) {
	if !a.CanOpenCloud() {
		return
	}
	id := a.defaultCloudAccount()
	if id == "" {
		return
	}
	draft := NewEmptyUploadDraft(nil)
	a.Store().OpenCloudDialog(store.CloudModeUpload, id, "")
	a.SetCloudForm(&Form{mode: ui.NewSignal(store.CloudModeUpload), Upload: draft})
	a.ApplyUploadSelection(draft, sel, true)
	a.SyncStore()
	a.CloudOpen().Set(true)
}

// OpenCloudUploadDroppedPaths opens the upload modal and scans dropped OS
// files/folders off the UI thread.
func (a View) OpenCloudUploadDroppedPaths(paths []string) {
	if !a.CanOpenCloud() || len(paths) == 0 {
		return
	}
	a.OpenCloudUpload()
	if a.CloudForm() == nil || a.CloudForm().Upload == nil {
		return
	}
	a.ingestUploadPaths(a.CloudForm().Upload, paths, false)
}

func (a View) ingestUploadPaths(d *CloudUploadDraft, paths []string, replace bool) {
	if d == nil || a.ScanAudioPaths() == nil || len(paths) == 0 {
		return
	}
	d.scanInFlight++
	d.Scanning.Set(true)
	d.ScanErr.Set("")
	finished := false
	a.ScanAudioPaths()(paths, func(sel AudioSelection) {
		if finished {
			return
		}
		finished = true
		if d.scanInFlight > 0 {
			d.scanInFlight--
		}
		if a.CloudForm() == nil || a.CloudForm().Upload != d {
			return
		}
		d.Scanning.Set(d.scanInFlight > 0)
		a.ApplyUploadSelection(d, sel, replace)
		a.SyncStore()
	})
}

func (a View) triggerPickUploadFiles(d *CloudUploadDraft, replace bool) {
	if d == nil || a.PickAudioFiles() == nil {
		return
	}
	a.PickAudioFiles()(func(sel AudioSelection) {
		if a.CloudForm() == nil || a.CloudForm().Upload != d || a.CloudForm().mode.Peek() != store.CloudModeUpload {
			return
		}
		a.ApplyUploadSelection(d, sel, replace)
		a.SyncStore()
	})
}

func (a View) triggerPickUploadFolder(d *CloudUploadDraft, replace bool) {
	if d == nil || a.PickAudioFolder() == nil {
		return
	}
	a.PickAudioFolder()(func(sel AudioSelection) {
		if a.CloudForm() == nil || a.CloudForm().Upload != d || a.CloudForm().mode.Peek() != store.CloudModeUpload {
			return
		}
		a.ApplyUploadSelection(d, sel, replace)
		a.SyncStore()
	})
}

func (a View) cloudCoverPicker() func(done func(name, contentType string, data []byte, err string)) {
	if a.PickCoverImageFile() != nil {
		return a.PickCoverImageFile()
	}
	return a.PickImageFile()
}

func (a View) ApplyUploadSelection(d *CloudUploadDraft, sel AudioSelection, replace bool) {
	if d == nil {
		return
	}
	if sel.Err != "" && len(sel.Files) == 0 {
		d.ScanErr.Set(sel.Err)
		return
	}
	existing := d.Items
	if replace {
		existing = nil

	}
	seenKey := make(map[string]bool, len(existing))
	for _, it := range existing {
		if it.path != "" {
			seenKey["p:"+it.path] = true
		} else if it.sha256Hex != "" {
			seenKey["h:"+it.sha256Hex+":"+it.Name] = true
		}
	}
	next := append([]*cloudUploadItem(nil), existing...)
	var previewBytes []byte
	skipped := sel.Skipped
	truncated := sel.Truncated
	added := 0
	for _, rawFile := range sel.Files {
		f, ok := normalizePickedAudio(rawFile)
		if !ok {
			skipped++
			continue
		}
		key := "h:" + f.SHA256Hex + ":" + f.Name
		if f.Path != "" {
			key = "p:" + f.Path
		}
		if seenKey[key] {
			continue
		}
		if len(next) >= domain.MaxCloudUploadBatchFiles {
			truncated = true
			break
		}
		seenKey[key] = true
		d.nextSeq++
		it := newCloudUploadItem("u-"+strconv.Itoa(d.nextSeq), f)
		next = append(next, it)
		added++
		if len(previewBytes) == 0 && len(f.Artwork) > 0 {
			previewBytes = f.Artwork
		}
	}
	if len(next) == 0 {
		d.ScanErr.Set(locales.CloudNoAudioFound())
		return
	}
	d.ScanErr.Set("")
	if replace {
		// Do not invalidate a usable draft until at least one replacement
		// has passed file validation.
		d.FolderName.Set("")
		d.editingID.Set("")
		d.MetaExpanded.Set(false)
		d.ArtworkData = nil
		d.artworkFallback = false
		d.artworkPreview.Set(nil)
		d.coverErr.Set("")
		d.coverSeq++
	}
	var notes []string
	if skipped > 0 {
		notes = append(notes, locales.CloudSkippedFiles(strconv.Itoa(skipped)))
	}
	if truncated {
		notes = append(notes, locales.CloudBatchTruncated(strconv.Itoa(domain.MaxCloudUploadBatchFiles)))
	}
	d.ScanNote.Set(uikit.JoinParts(notes))
	if !replace && added == 0 {
		return
	}

	sortCloudUploadItems(next)
	d.setItems(next)
	if sel.FolderName != "" && (replace || d.FolderName.Peek() == "") {
		d.FolderName.Set(sel.FolderName)
	}
	syncCloudAlbumMeta(d, next, replace)
	// Set cover preview without clobbering an explicit user cover replacement.
	if len(d.ArtworkData) == 0 || d.artworkFallback {
		if len(sel.FolderCover) > 0 {
			d.ArtworkData = sel.FolderCover
			d.artworkFallback = true
		}
		if len(previewBytes) > 0 {
			d.artworkPreview.Set(decodeCloudBitmap(previewBytes))
		} else if len(sel.FolderCover) > 0 {
			d.artworkPreview.Set(decodeCloudBitmap(sel.FolderCover))
		}
	}
	a.recheckUploadDraft(d)
}

func (a View) recheckUploadDraft(d *CloudUploadDraft) {
	if d == nil || a.Store().Cloud == nil || a.Store().Cloud.Mode != store.CloudModeUpload {
		return
	}
	a.Store().ClearCloudActionErr()
	id := a.Store().Cloud.AccountID
	if d.record != nil {
		a.Store().CheckCloudUpload(domain.CloudUploadCheckRequest{
			AccountID: id,
			Library:   &domain.CloudLibraryUploadSource{Kind: d.record.Ref.Kind.Plural(), ID: d.record.Ref.ID},
		})
		return
	}
	items := d.Items
	if len(items) == 0 {
		d.coverErr.Set("")
		a.Store().ClearCloudUploadCheck()
		return
	}
	digests := make([]string, 0, len(items))
	for _, it := range items {
		if it.sha256Hex != "" {
			digests = append(digests, it.sha256Hex)
		}
	}
	if len(digests) > 0 {
		a.Store().CheckCloudUpload(domain.CloudUploadCheckRequest{AccountID: id, FileSHA256: digests})
	}
}

func (a View) OpenCloudUploadRecord(r store.Record) {
	if !a.CanOpenCloud() || !r.Ref.Valid() || r.Ref.Kind == domain.ResourceMusicVideo {
		return
	}
	id := a.defaultCloudAccount()
	if id == "" {
		return
	}
	copyRec := r
	draft := NewEmptyUploadDraft(&copyRec)
	a.Store().OpenCloudDialog(store.CloudModeUpload, id, "")
	a.SetCloudForm(&Form{mode: ui.NewSignal(store.CloudModeUpload), Upload: draft})
	a.recheckUploadDraft(draft)
	a.SyncStore()
	a.CloudOpen().Set(true)
}

func (a View) OpenCloudTransfer(src CloudTransferSource) {
	if !a.CanOpenCloud() {
		return
	}
	targets := a.cloudTransferTargets(src)
	if len(targets) == 0 {
		return
	}
	targetID := targets[0].ID
	a.Store().OpenCloudDialog(store.CloudModeTransfer, targetID, src.SourceAccountID)
	d := &cloudTransferDraft{
		source:   src,
		Quality:  ui.NewSignal(0),
		local:    ui.NewSignal(0),
		Playlist: ui.NewSignal(""),
	}
	a.SetCloudForm(&Form{mode: ui.NewSignal(store.CloudModeTransfer), Transfer: d})
	a.Store().PreviewCloudTransfer(d.request(targetID))
	a.SyncStore()
	a.CloudOpen().Set(true)
}

func (a View) OpenCloudTracks() {
	if !a.CanOpenCloud() {
		return
	}
	id := a.defaultCloudAccount()
	if id == "" {
		return
	}
	a.Store().OpenCloudDialog(store.CloudModeTracks, id, "")
	a.SetCloudForm(&Form{
		mode: ui.NewSignal(store.CloudModeTracks),
		Tracks: &cloudTracksDraft{
			Editing:  ui.NewSignal[*domain.CloudTrack](nil),
			deleting: ui.NewSignal[uint32](0),
			scroll:   ui.NewScrollState(),
		},
	})
	a.SyncStore()
	a.CloudOpen().Set(true)
}

func (a View) openCloudTracksFromUpload() {
	f := a.CloudForm()
	if f == nil || f.Upload == nil {
		a.OpenCloudTracks()
		return
	}
	id := a.defaultCloudAccount()
	if a.Store().Cloud != nil && a.Store().CloudAccountEligible(a.Store().Cloud.AccountID) {
		id = a.Store().Cloud.AccountID
	}
	if id == "" {
		return
	}
	f.Tracks = &cloudTracksDraft{
		Editing:        ui.NewSignal[*domain.CloudTrack](nil),
		deleting:       ui.NewSignal[uint32](0),
		scroll:         ui.NewScrollState(),
		returnToUpload: true,
	}
	a.Store().OpenCloudDialog(store.CloudModeTracks, id, "")
	f.mode.Set(store.CloudModeTracks)
	a.SyncStore()
}

func (a View) returnToCloudUploadFromTracks() {
	f := a.CloudForm()
	if f == nil || f.Upload == nil {
		return
	}
	id := a.defaultCloudAccount()
	if a.Store().Cloud != nil && a.Store().CloudAccountEligible(a.Store().Cloud.AccountID) {
		id = a.Store().Cloud.AccountID
	}
	if id == "" {
		return
	}
	f.Upload.coverErr.Set("")
	a.Store().OpenCloudDialog(store.CloudModeUpload, id, "")
	a.recheckUploadDraft(f.Upload)
	f.mode.Set(store.CloudModeUpload)
	a.SyncStore()
}

func (a View) exitCloudTrackEdit(d *cloudTracksDraft) {
	if d == nil {
		return
	}
	a.Store().ClearCloudActionErr()
	d.Editing.Set(nil)
	d.Meta = nil
	a.SyncStore()
}

func (a View) handleCloudEscape(open *ui.Signal[bool]) {
	f := a.CloudForm()
	if f == nil {
		open.Set(false)
		return
	}
	switch f.mode.Peek() {
	case store.CloudModeUpload:
		if f.Upload != nil && f.Upload.editingID.Peek() != "" {
			f.Upload.editingID.Set("")
			return
		}
	case store.CloudModeTracks:
		if f.Tracks != nil {
			if f.Tracks.Editing.Peek() != nil {
				a.exitCloudTrackEdit(f.Tracks)
				return
			}
			if f.Tracks.deleting.Peek() != 0 {
				if a.Store().Cloud == nil || !a.Store().Cloud.Pending["track"] {
					a.Store().ClearCloudActionErr()
					f.Tracks.deleting.Set(0)
					a.SyncStore()
				}
				return
			}
			if f.Tracks.returnToUpload && f.Upload != nil {
				a.returnToCloudUploadFromTracks()
				return
			}
		}
	}
	open.Set(false)
}

func (d *cloudTransferDraft) request(targetID string) domain.CloudTransferRequest {
	req := domain.CloudTransferRequest{
		AccountID: targetID,
		URL:       strings.TrimSpace(d.source.URL),
		Quality:   uikit.Pick(d.Quality.Peek() == 1, domain.CloudQualityLosslessALAC, domain.CloudQualityStrictAAC),
		LocalCopy: uikit.Pick(d.local.Peek() == 1, domain.CloudLocalCopyKeepLocal, domain.CloudLocalCopyTempOnly),
	}
	if d.source.IsPlaylist {
		req.CreatePlaylistName = strings.TrimSpace(d.Playlist.Peek())
	}
	return req
}

func (a View) CloudDialog() {
	s, open := a.Store(), a.CloudOpen()
	// Watch completion events from background cloud jobs to show a single crisp Toast.
	var lastCompleted uint64
	ui.Watch(func() uint64 {
		_ = a.RevCloud().Get()
		return s.CloudActivity.CompletedSeq
	}, func(seq, _ uint64) {
		if seq == 0 || seq == lastCompleted {
			return
		}
		lastCompleted = seq
		if j := s.CloudActivity.CompletedEvent; j != nil {
			title := strings.TrimSpace(j.Title)
			if title == "" {
				title = locales.CloudUploadTitle()
			}
			if j.Kind == domain.CloudJobKindTransfer {
				region := strings.ToUpper(strings.TrimSpace(j.TargetStorefront))
				s.CloudNotice(locales.CloudToastTransferred(title, region), false)
			} else {
				s.CloudNotice(locales.CloudToastUploaded(title), false)
			}
			a.SyncStore()
		}
	})
	ui.Watch(open.Get, func(next, prev bool) {
		if prev && !next {
			s.CloseCloudDialog()
			a.SetCloudForm(nil)
			a.SyncStore()
		}
	})
	ui.Watch(func() bool {
		if !open.Get() {
			return false
		}
		_ = a.RevServer().Get()
		_ = a.RevCloud().Get()
		return s.Cloud == nil || !s.CloudAccountEligible(s.Cloud.AccountID)
	}, func(invalid, _ bool) {
		if invalid {
			open.Set(false)
		}
	})

	a.DialogBase(open, func(_, panel ui.Element) {
		f := a.CloudForm()
		if f == nil || s.Cloud == nil {
			return
		}
		panel.Key("cloud-library").OverlayShortcut(0, ui.KeyEscape, func() {
			a.handleCloudEscape(open)
		}).Label(func() string {
			switch f.mode.Get() {
			case store.CloudModeTransfer:
				return locales.CloudTransferTitle()
			case store.CloudModeTracks:
				return locales.CloudUploadedTitle()
			default:
				return locales.CloudUploadTitle()
			}
		}).Style(
			style.Dynamic(func() style.Attr {
				if a.IsPhone() {
					return style.Width(style.Fill)
				}
				switch f.mode.Get() {
				case store.CloudModeTransfer:
					return style.Width(460)
				case store.CloudModeTracks:
					return style.Width(580)
				default:
					return style.Width(500)
				}
			}),
			style.BorderColor(func() style.Color {
				if f.mode.Get() == store.CloudModeUpload && f.Upload != nil && f.Upload.dragOver.Get() {
					return uitheme.AdaptiveInk.Accent
				}
				return uitheme.AdaptiveInk.Line2
			}),
		)
		if f.Upload != nil && f.Upload.record == nil {
			d := f.Upload
			panel.OnFileDragOver(func(over bool) {
				if f.mode.Peek() != store.CloudModeUpload {
					d.dragOver.Set(false)
					return
				}
				d.dragOver.Set(over)
			}).OnFileDrop(func(paths []string) {
				d.dragOver.Set(false)
				if f.mode.Peek() != store.CloudModeUpload {
					return
				}
				a.ingestUploadPaths(d, paths, false)
			})
		}
		ui.Show(func() bool { return f.mode.Get() == store.CloudModeTransfer }, func() {
			a.cloudTransferDialog(f.Transfer, open)
		})
		ui.Show(func() bool { return f.mode.Get() == store.CloudModeUpload }, func() {
			a.cloudUploadDialog(f.Upload, open)
		})
		ui.Show(func() bool { return f.mode.Get() == store.CloudModeTracks }, func() {
			a.cloudTracksDialog(f.Tracks, open)
		})
	})
}

func (a View) cloudTargetRow(rowLabel string, accounts []client.Account, onSwitch func(id string)) {
	s := a.Store()
	if len(accounts) == 0 || s.Cloud == nil {
		return
	}
	choices := make([]uikit.SettingsChoice, len(accounts))
	selected := 0
	for i, acc := range accounts {
		choices[i] = uikit.SettingsChoice{Value: acc.ID, Label: CloudAccountLabel(acc)}
		if acc.ID == s.Cloud.AccountID {
			selected = i
		}
	}
	ui.Row().Style(style.Dynamic(func() style.Attr {
		if a.IsPhone() {
			return style.Of(style.Direction(style.Vertical), style.Align(style.Stretch), style.Justify(style.Start), style.Gap(6))
		}
		return style.Of(style.Direction(style.Horizontal), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(10))
	})).Children(func() {
		uikit.Label(rowLabel).Style(style.SingleLine(true), style.NoShrink(true))
		if len(accounts) == 1 {
			cloudTitle(choices[0].Label)
			return
		}
		sel := ui.NewSignal(accounts[selected].ID)
		ui.Watch(func() string {
			_ = a.RevCloud().Get()
			if s.Cloud != nil {
				return s.Cloud.AccountID
			}
			return ""
		}, func(id, _ string) {
			if id != "" && sel.Peek() != id {
				sel.Set(id)
			}
		})
		ui.Watch(sel.Get, func(id, _ string) {
			if s.Cloud == nil || s.Cloud.AccountID == id {
				return
			}
			if s.Cloud.Pending["submit"] || !s.CloudAccountEligible(id) {
				if s.Cloud.AccountID != "" {
					sel.Set(s.Cloud.AccountID)
				}
				return
			}
			s.SwitchCloudAccount(id)
			if onSwitch != nil {
				onSwitch(id)
			}
			a.SyncStore()
		})
		uikit.SettingsSelect("cloud-account", rowLabel, 272, sel, choices)
	})
}

// ---------------------------------------------------------------------------
// 1. Cross-region transfer modal (progressive disclosure by check result)
// ---------------------------------------------------------------------------

func (a View) cloudTransferDialog(d *cloudTransferDraft, open *ui.Signal[bool]) {
	if d == nil {
		return
	}
	s := a.Store()
	repreview := func() {
		if s.Cloud == nil || s.Cloud.Pending["submit"] {
			return
		}
		s.PreviewCloudTransfer(d.request(s.Cloud.AccountID))
		a.SyncStore()
	}
	ui.Watch(d.Quality.Get, func(next, prev int) {
		if next == prev {
			return
		}
		if s.Cloud != nil && s.Cloud.Pending["submit"] {
			want := uikit.Pick(s.Cloud.PreviewQuality == domain.CloudQualityLosslessALAC, 1, 0)
			if next != want {
				d.Quality.Set(want)
			}
			return
		}
		repreview()
	})
	ui.Watch(d.local.Get, func(next, prev int) {
		if next == prev {
			return
		}
		if s.Cloud != nil && s.Cloud.Pending["submit"] {
			want := uikit.Pick(s.Cloud.PreviewLocalCopy == domain.CloudLocalCopyKeepLocal, 1, 0)
			if next != want {
				d.local.Set(want)
			}
			return
		}
		repreview()
	})
	ui.Row().Style(style.Align(style.Center)).Children(func() {
		ui.Text(locales.CloudTransferTitle()).Style(style.FontSize(16), style.FontWeight(650))
		ui.Spacer()
		uikit.Button(uikit.ButtonGhost, "", uitheme.IcCross).Label(locales.ActionClose()).Tooltip(locales.ActionClose()).OnClick(func() { open.Set(false) })
	})

	// Context strip: album/playlist cover + title + artist + source region.
	uikit.InsetRow("cloud-transfer-source", style.Padding(9, 11)).Children(func() {
		if d.source.ArtworkURL != "" {
			widgets.ShowCover(func() widgets.Cover {
				return widgets.Cover{
					ArtTemplate: d.source.ArtworkURL, ArtPx: 80, HoldArt: a.HoldArt, ArtKey: a.ArtKey,
					Placeholder: uitheme.AdaptiveInk.Track, Size: 40, Radius: uitheme.RadiusInner, Color: 1,
				}
			})
		} else {
			uikit.IconWell(40, uitheme.AdaptiveInk.Track).Children(func() {
				ui.Icon(uitheme.IcNote).Style(style.FontSize(16), style.TextColor(uitheme.AdaptiveInk.Muted))
			})
		}
		var subParts []string
		if d.source.Artist != "" {
			subParts = append(subParts, d.source.Artist)
		}
		if d.source.TrackCount > 0 {
			subParts = append(subParts, locales.CountSongs(d.source.TrackCount))
		}
		cloudDetail(d.source.Title, uikit.JoinParts(subParts), "")
		if sf := strings.ToUpper(d.source.Storefront); sf != "" {
			uikit.Pill(uikit.PillWait, nil, locales.CloudSourceRegion(sf))
		}
	})

	ui.DynamicOn(a.RevServer().Get, func(_ uint64) {
		targets := a.cloudTransferTargets(d.source)
		a.cloudTargetRow(locales.CloudTarget(), targets, func(nextID string) {
			s.PreviewCloudTransfer(d.request(nextID))
		})
	})

	type previewSnap struct {
		b          *store.CloudLibrary
		checking   bool
		preview    *domain.CloudTransferPreview
		previewErr string
		accountID  string
	}
	uikit.DialogScroll("cloud-transfer-body", style.Shrink(1), style.MinHeight(0)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(12)).Children(func() {
			ui.DynamicOn(func() previewSnap {
				_ = a.RevCloud().Get()
				b := s.Cloud
				if b == nil {
					return previewSnap{}
				}
				return previewSnap{
					b: b, checking: b.Checking, preview: b.Preview,
					previewErr: b.PreviewErr, accountID: b.AccountID,
				}
			}, func(st previewSnap) {
				if st.b == nil {
					return
				}
				if st.checking {
					region := a.cloudAccountRegion(st.accountID)
					ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Padding(10, 0),
						style.BorderWidth(1, 0, 0, 0), style.BorderColor(uitheme.AdaptiveInk.Line)).Children(func() {
						ui.Spinner().Style(style.FontSize(14), style.TextColor(uitheme.AdaptiveInk.Muted))
						cloudNote(locales.CloudCheckingRegion(region))
					})
					return
				}
				if st.previewErr != "" {
					ui.Column().Style(style.Gap(10), style.Padding(10, 0),
						style.BorderWidth(1, 0, 0, 0), style.BorderColor(uitheme.AdaptiveInk.Line)).Children(func() {
						cloudError(st.previewErr)
						ui.Row().Children(func() {
							uikit.Button(uikit.ButtonPlain, locales.ActionRetry(), nil).OnClick(func() {
								if s.Cloud == nil || s.Cloud.Pending["submit"] {
									return
								}
								s.PreviewCloudTransfer(d.request(s.Cloud.AccountID))
								a.SyncStore()
							})
						})
					})
					return
				}
				p := st.preview
				if p == nil {
					return
				}
				sum := p.Summary
				srcSF := strings.ToUpper(p.SourceStorefront)
				dstSF := strings.ToUpper(p.TargetStorefront)
				missingSource := (sum.CatalogAdd+sum.Upload) > 0 && p.SourceAccountID == ""

				// Hairline-delimited verdict + ONLY non-zero breakdown when mixed.
				ui.Column().Style(style.BorderWidth(1, 0, 1, 0), style.BorderColor(uitheme.AdaptiveInk.Line), style.Padding(11, 0), style.Gap(6)).Children(func() {
					var verdict string
					switch {
					case missingSource:
						verdict = locales.CloudNoSourceAccount(srcSF)
					case sum.CatalogAdd > 0 && sum.Upload == 0:
						verdict = locales.CloudVerdictAllCatalog(strconv.Itoa(sum.CatalogAdd), dstSF)
					case sum.Upload > 0 && sum.CatalogAdd == 0:
						verdict = locales.CloudVerdictAllUpload(dstSF, strconv.Itoa(sum.Upload), srcSF)
					case sum.CatalogAdd > 0 && sum.Upload > 0:
						verdict = locales.CloudVerdictMixed(strconv.Itoa(sum.CatalogAdd), dstSF, strconv.Itoa(sum.Upload))
					case sum.ReuseExisting > 0:
						verdict = locales.CloudVerdictAlreadyUploaded(dstSF)
					default:
						verdict = locales.CloudVerdictNoneAvailable(dstSF)
					}
					vTxt := ui.Text(verdict).Style(style.FontSize(13), style.FontWeight(550), style.LineHeight(1.4))
					if missingSource {
						vTxt.Style(style.TextColor(uitheme.AdaptiveInk.Warn))
					}

					// Only render breakdown rows when there are multiple distinct non-zero buckets.
					type statRow struct {
						name       string
						count      int
						color      style.Color
						actionable bool
					}
					var rows []statRow
					if sum.CatalogAdd > 0 {
						rows = append(rows, statRow{locales.CloudCatalog(), sum.CatalogAdd, uitheme.AdaptiveInk.OK, true})
					}
					if sum.Upload > 0 {
						rows = append(rows, statRow{locales.CloudMissing(), sum.Upload, uitheme.AdaptiveInk.Accent, true})
					}
					if sum.ReuseExisting > 0 {
						rows = append(rows, statRow{locales.CloudReuse(), sum.ReuseExisting, uitheme.AdaptiveInk.Muted, false})
					}
					if sum.Unavailable > 0 {
						rows = append(rows, statRow{locales.CloudUnavailable(), sum.Unavailable, uitheme.AdaptiveInk.Warn, false})
					}
					if len(rows) > 1 {
						for _, row := range rows {
							ui.Row().Style(style.Align(style.Center)).Children(func() {
								lbl := cloudNote(row.name)
								if row.actionable {
									lbl.Style(style.FontWeight(550), style.TextColor(uitheme.AdaptiveInk.Fg))
								}
								ui.Spacer()
								uikit.Mono(strconv.Itoa(row.count), 12.5).Style(style.FontWeight(600), style.TextColor(row.color))
							})
						}
					}
				})
			})

			// Quality + local copy controls stay stably mounted when upload/reuse tracks exist so users can switch back.
			ui.Show(func() bool {
				_ = a.RevCloud().Get()
				b := s.Cloud
				return b != nil && b.ShowUploadOptions(strings.TrimSpace(d.source.URL))
			}, func() {
				ui.Column().Style(style.Gap(10), a.RevealMotion()).Children(func() {
					ui.Row().Style(style.Align(style.Center), style.AlignContent(style.Center), style.Gap(8), style.Wrap(true)).Children(func() {
						uikit.Label(locales.CloudQuality())
						ui.Spacer()
						uikit.Segmented("cloud-quality", d.Quality, []string{"AAC 256", "ALAC"}, nil)
					})
					ui.Show(func() bool { return d.Quality.Get() == 1 }, func() {
						uikit.InlineBanner("cloud-alac", uikit.BannerWarn, a.RevealMotion()).Children(func() {
							cloudNote(locales.CloudAlacWarning()).Style(style.TextColor(uitheme.AdaptiveInk.Warn))
						})
					})
					ui.Row().Style(style.Align(style.Center), style.AlignContent(style.Center), style.Gap(8), style.Wrap(true)).Children(func() {
						uikit.Label(locales.CloudLocal())
						ui.Spacer()
						uikit.Segmented("cloud-local", d.local, []string{locales.CloudTemp(), locales.CloudKeep()}, nil)
					})
				})
			})

			// Optional playlist name appears ONLY when transferring a playlist with actionable tracks.
			if d.source.IsPlaylist {
				ui.Show(func() bool {
					_ = a.RevCloud().Get()
					_ = d.Quality.Get()
					_ = d.local.Get()
					b := s.Cloud
					if b == nil {
						return false
					}
					url := strings.TrimSpace(d.source.URL)
					if b.Checking && b.UploadEligible && b.PreviewURL == url {
						return true
					}
					return b.PreviewErr == "" && b.Preview != nil && b.CanTransfer(url)
				}, func() {
					ui.Row().Children(func() {
						uikit.FieldBox("cloud-playlist", d.Playlist, locales.CloudPlaylist(), false)
					})
				})
			}

			ui.DynamicOn(func() string {
				_ = a.RevCloud().Get()
				b := s.Cloud
				if b == nil || b.PreviewErr != "" {
					return ""
				}
				return b.ActionErr
			}, cloudError)
		})
	})

	// Footer
	type footState struct {
		busy, ready bool
		idle        string
		accountID   string
		b           *store.CloudLibrary
	}
	ui.Row().Style(style.Justify(style.End), style.Gap(8)).Children(func() {
		uikit.Button(uikit.ButtonPlain, locales.ActionCancel(), nil).OnClick(func() { open.Set(false) })
		ui.DynamicOn(func() footState {
			_ = a.RevCloud().Get()
			_ = d.Quality.Get()
			_ = d.local.Get()
			b := s.Cloud
			if b == nil {
				return footState{idle: locales.CloudStartTransfer()}
			}
			idle := locales.CloudStartTransfer()
			if p := b.Preview; p != nil {
				dstSF := strings.ToUpper(p.TargetStorefront)
				switch {
				case p.Summary.CatalogAdd > 0 && p.Summary.Upload == 0:
					idle = locales.CloudAddToLibrary(dstSF)
				case p.Summary.Upload > 0 && p.Summary.CatalogAdd == 0:
					idle = locales.CloudDownloadAndUpload()
				}
			}
			return footState{
				busy:      b.Pending["submit"],
				ready:     b.CanTransferRequest(d.request(b.AccountID)),
				idle:      idle,
				accountID: b.AccountID,
				b:         b,
			}
		}, func(st footState) {
			busyLbl := locales.CloudStarting()
			uikit.ButtonRooms(uikit.ButtonPrimary, uikit.Pick(st.busy, busyLbl, st.idle), nil, !st.ready || st.busy, st.idle, busyLbl).OnClick(func() {
				if s.Cloud != st.b {
					return
				}
				s.StartCloudTransfer(d.request(st.accountID), func() {
					open.Set(false)
				})
				a.SyncStore()
			})
		})
	})
}

// ---------------------------------------------------------------------------
// 2. Local upload modal (files/folder drop + multi-track album batch + record)
// ---------------------------------------------------------------------------

func (a View) cloudUploadDialog(d *CloudUploadDraft, open *ui.Signal[bool]) {
	if d == nil {
		return
	}
	s := a.Store()

	// Sub-view: edit one individual track's 13 metadata fields inside a multi-track batch.
	editingTrack := func() *cloudUploadItem {
		id := d.editingID.Get()
		_ = d.itemsRev.Get()
		if id == "" {
			return nil
		}
		for _, it := range d.Items {
			if it.id == id {
				return it
			}
		}
		return nil
	}
	ui.Show(func() bool { return editingTrack() == nil }, func() {
		ui.Row().Style(style.Align(style.Center)).Children(func() {
			ui.Text(locales.CloudUploadTitle()).Style(style.FontSize(16), style.FontWeight(650))
			ui.Spacer()
			uikit.Button(uikit.ButtonGhost, "", uitheme.IcCross).Label(locales.ActionClose()).Tooltip(locales.ActionClose()).OnClick(func() { open.Set(false) })
		})

		ui.DynamicOn(a.RevServer().Get, func(_ uint64) {
			a.cloudTargetRow(locales.CloudTarget(), s.CloudAccounts(), func(_ string) {
				a.recheckUploadDraft(d)
			})
		})

		pickCover := func() {
			picker := a.cloudCoverPicker()
			if picker == nil {
				return
			}
			d.coverSeq++
			seq := d.coverSeq
			picker(func(name, _ string, raw []byte, err string) {
				if a.CloudForm() == nil || a.CloudForm().Upload != d || a.CloudForm().mode.Peek() != store.CloudModeUpload || d.record != nil || len(d.Items) == 0 || d.coverSeq != seq {
					return
				}
				if err != "" {
					d.coverErr.Set(err)
					return
				}
				if len(raw) == 0 {
					if name != "" {
						d.coverErr.Set(locales.CloudInvalidCover())
					}
					return
				}
				if int64(len(raw)) > cloudCoverMaxBytes {
					d.coverErr.Set(locales.CloudInvalidCover())
					return
				}
				norm, perr := cloudprobe.NormalizeArtwork(raw)
				if perr != nil {
					d.coverErr.Set(locales.CloudInvalidCover())
					return
				}
				d.coverErr.Set("")
				d.ArtworkData = norm
				d.artworkFallback = false
				d.artworkPreview.Set(decodeCloudBitmap(norm))
				a.SyncStore()
			})
		}

		removeTrack := func(id string) {
			cur := d.Items
			next := make([]*cloudUploadItem, 0, len(cur))
			for _, it := range cur {
				if it.id != id {
					next = append(next, it)
				}
			}
			if d.editingID.Peek() == id {
				d.editingID.Set("")
			}
			d.setItems(next)
			syncCloudAlbumMeta(d, next, false)
			if len(next) == 0 {
				d.coverSeq++
				d.FolderName.Set("")
				d.ScanNote.Set("")
				d.MetaExpanded.Set(false)
				if d.artworkFallback {
					d.ArtworkData = nil
					d.artworkFallback = false
					d.artworkPreview.Set(nil)
				}
			}
			a.recheckUploadDraft(d)
			a.SyncStore()
		}

		clearTracks := func() {
			d.coverSeq++
			d.setItems(nil)
			d.FolderName.Set("")
			d.AlbumMeta.Set(nil)
			d.ScanErr.Set("")
			d.ScanNote.Set("")
			d.coverErr.Set("")
			d.MetaExpanded.Set(false)
			d.ArtworkData = nil
			d.artworkFallback = false
			d.artworkPreview.Set(nil)
			a.recheckUploadDraft(d)
			a.SyncStore()
		}

		type sourceSnap struct {
			scanning bool
			itemsRev uint64
		}
		type dupSnap struct {
			checking bool
			msg      string
		}
		type errSnap struct {
			scanning  bool
			hasItems  bool
			scanNote  string
			scanErr   string
			checkErr  string
			actionErr string
		}
		type actionsSnap struct {
			show  bool
			multi bool
		}
		type metaFormSnap struct {
			single *cloudMetaFields
			album  *cloudAlbumMetaFields
		}
		type trackListSnap struct {
			scanning bool
			itemsRev uint64
			check    *domain.CloudUploadCheckResponse
		}

		uikit.DialogScroll("cloud-upload-body", style.Shrink(1), style.MinHeight(0)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
				ui.DynamicOn(func() sourceSnap {
					return sourceSnap{
						scanning: d.Scanning.Get(),
						itemsRev: d.itemsRev.Get(),
					}
				}, func(st sourceSnap) {
					items := d.Items
					if d.record != nil {
						uikit.InsetRow("cloud-source", style.Padding(8, 11)).Children(func() {
							uikit.IconWell(40, uitheme.AdaptiveInk.Track).Children(func() {
								ui.Icon(uitheme.IcShelf).Style(style.FontSize(16), style.TextColor(uitheme.AdaptiveInk.Muted))
							})
							cloudDetail(uikit.RecordName(*d.record), locales.CountSongs(d.record.TracksDone), "")
						})
					} else if st.scanning {
						ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Justify(style.Center), style.Padding(28, 12)).Children(func() {
							ui.Spinner().Style(style.FontSize(15), style.TextColor(uitheme.AdaptiveInk.Muted))
							cloudNote(locales.CloudScanningFiles())
						})
					} else if len(items) == 0 {
						// Empty interactive drop zone + direct multi-file / folder pickers.
						uikit.InsetWell("cloud-dropzone",
							style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center),
							style.Padding(24, 18), style.Gap(10),
							style.BorderWidth(1.5), style.BorderStyle(style.Dashed),
							style.BorderColor(func() style.Color {
								if d.dragOver.Get() {
									return uitheme.AdaptiveInk.Accent
								}
								return uitheme.AdaptiveInk.Line2
							}),
							style.Background(func() style.Color {
								if d.dragOver.Get() {
									return uitheme.AdaptiveInk.AccentSoft
								}
								return uitheme.AdaptiveInk.Wash
							}),
						).Children(func() {
							ui.Box().Style(style.Width(42), style.Height(42), style.Radius(uitheme.RadiusFull), style.Background(uitheme.AdaptiveInk.AccentSoft), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
								ui.Icon(uitheme.IcUpload).Style(style.FontSize(19), style.TextColor(uitheme.AdaptiveInk.Accent))
							})
							ui.Text(locales.CloudDropTitle()).Style(style.FontSize(14), style.FontWeight(600))
							cloudNote(locales.CloudDropHint())
							ui.Row().Style(style.Gap(8), style.Margin(4, 0, 0, 0), style.Wrap(true), style.Align(style.Center), style.AlignContent(style.Center), style.Justify(style.Center)).Children(func() {
								if a.PickAudioFiles() != nil {
									uikit.Button(uikit.ButtonPlain, locales.CloudChooseFiles(), uitheme.IcUpload).Key("cloud-pick-files").OnClick(func() {
										a.triggerPickUploadFiles(d, false)
									})
								}
								if a.PickAudioFolder() != nil {
									uikit.Button(uikit.ButtonPlain, locales.CloudChooseFolder(), uitheme.IcFolder).Key("cloud-pick-folder").OnClick(func() {
										a.triggerPickUploadFolder(d, false)
									})
								}
							})
						})
					} else if len(items) == 1 {
						it := items[0]
						uikit.InsetRow("cloud-source", style.Padding(8, 11)).Children(func() {
							a.cloudUploadCoverThumb(d)
							ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(3)).Children(func() {
								ui.DynamicOn(it.Meta.Title.Get, func(t string) {
									if strings.TrimSpace(t) == "" {
										t = it.Name
									}
									cloudTitle(t)
								})
								ui.DynamicOn(it.Meta.artist.Get, func(artist string) {
									var parts []string
									if artist = strings.TrimSpace(artist); artist != "" {
										parts = append(parts, artist)
									}
									if f := strings.ToUpper(string(it.probed.Format)); f != "" {
										parts = append(parts, f)
									}
									if it.probed.DurationMS > 0 {
										parts = append(parts, a.SongLength(it.probed.DurationMS))
									}
									parts = append(parts, format.Bytes(it.size))
									cloudNote(uikit.JoinParts(parts)).Style(style.SingleLine(true), style.Ellipsis("…"))
								})
							})
							if a.PickAudioFiles() != nil {
								uikit.Button(uikit.ButtonGhost, locales.CloudChangeFile(), nil).OnClick(func() {
									a.triggerPickUploadFiles(d, true)
								})
							}
						})
					} else {
						// Multi-track / album folder summary strip.
						var totalSize int64
						for _, it := range items {
							totalSize += it.size
						}
						uikit.InsetRow("cloud-source", style.Padding(8, 11)).Children(func() {
							a.cloudUploadCoverThumb(d)
							ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(3)).Children(func() {
								ui.DynamicOn(func() string {
									am := d.AlbumMeta.Get()
									if am != nil {
										_ = am.Album.Get()
									}
									return inferBatchTitle(items, d.FolderName.Get(), am)
								}, cloudTitle)
								summary := locales.CloudBatchSummary(strconv.Itoa(len(items)), format.Bytes(totalSize))
								cloudNote(summary).Style(style.SingleLine(true), style.Ellipsis("…"))
							})
							uikit.Button(uikit.ButtonGhost, locales.CloudClearFiles(), nil).OnClick(clearTracks)
						})
					}
				})

				// Automatic duplicate status right below source strip so it stays visible
				// even when metadata controls or track list are expanded.
				ui.DynamicOn(func() dupSnap {
					_ = a.RevCloud().Get()
					_ = d.itemsRev.Get()
					if d.record == nil && (d.Scanning.Get() || len(d.Items) == 0) {
						return dupSnap{}
					}
					b := s.Cloud
					if b == nil {
						return dupSnap{}
					}
					if b.CheckingDuplicate {
						return dupSnap{checking: true}
					}
					if b.Check != nil && len(b.Check.Duplicates) > 0 {
						msg := locales.CloudDuplicateSingle()
						if d.record != nil || len(d.Items) > 1 {
							if len(b.Check.Duplicates) >= b.Check.Total {
								msg = locales.CloudDuplicateAll()
							} else {
								msg = locales.CloudDuplicatePartial(strconv.Itoa(len(b.Check.Duplicates)))
							}
						}
						return dupSnap{msg: msg}
					}
					return dupSnap{}
				}, func(st dupSnap) {
					if st.checking {
						ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
							ui.Spinner().Style(style.FontSize(13), style.TextColor(uitheme.AdaptiveInk.Muted))
							cloudNote(locales.CloudCheckingDuplicate())
						})
					} else if st.msg != "" {
						uikit.InlineBanner("cloud-duplicate-banner", uikit.BannerWarn, a.RevealMotion()).Children(func() {
							cloudNote(st.msg).Style(style.TextColor(uitheme.AdaptiveInk.Warn))
						})
					}
				})

				ui.DynamicOn(func() errSnap {
					_ = a.RevCloud().Get()
					_ = d.itemsRev.Get()
					st := errSnap{
						scanning: d.Scanning.Get(),
						hasItems: len(d.Items) > 0,
						scanNote: d.ScanNote.Get(),
						scanErr:  d.ScanErr.Get(),
					}
					if b := s.Cloud; b != nil {
						st.checkErr = b.CheckErr
						st.actionErr = b.ActionErr
					}
					return st
				}, func(st errSnap) {
					if d.record == nil && st.scanning {
						return
					}
					if d.record == nil && !st.hasItems {
						cloudError(st.scanErr)
						cloudError(st.actionErr)
						return
					}
					if st.scanNote != "" {
						cloudNote(st.scanNote)
					}
					cloudError(st.scanErr)
					cloudError(st.checkErr)
					cloudError(st.actionErr)
				})

				// Secondary actions & editors for file / folder uploads.
				if d.record == nil {
					ui.DynamicOn(func() actionsSnap {
						_ = d.itemsRev.Get()
						if d.Scanning.Get() || len(d.Items) == 0 {
							return actionsSnap{}
						}
						return actionsSnap{show: true, multi: len(d.Items) > 1}
					}, func(st actionsSnap) {
						if !st.show {
							return
						}
						ui.Row().Style(style.Align(style.Center), style.AlignContent(style.Center), style.Gap(8), style.Wrap(true)).Children(func() {
							if a.cloudCoverPicker() != nil {
								uikit.Button(uikit.ButtonPlain, locales.CloudChangeCover(), uitheme.IcImage).OnClick(pickCover)
							}
							if a.PickAudioFiles() != nil {
								uikit.Button(uikit.ButtonPlain, locales.CloudAddMore(), uitheme.IcPlus).OnClick(func() {
									a.triggerPickUploadFiles(d, false)
								})
							}
							ui.DynamicOn(d.MetaExpanded.Get, func(expanded bool) {
								ic := uitheme.IcChevron
								if expanded {
									ic = uitheme.IcChevronUp
								}
								lbl := locales.CloudEditMetadata()
								if st.multi {
									lbl = locales.CloudEditAlbumMeta()
								}
								uikit.Button(uikit.ButtonPlain, lbl, ic).OnClick(func() {
									d.MetaExpanded.Set(!expanded)
								})
							})
						})
						ui.DynamicOn(d.coverErr.Get, cloudError)
					})

					ui.Show(func() bool {
						_ = d.itemsRev.Get()
						return !d.Scanning.Get() && len(d.Items) > 0 && d.MetaExpanded.Get()
					}, func() {
						ui.Column().Style(style.Gap(8), style.Padding(8, 0, 2, 0),
							style.BorderWidth(1, 0, 0, 0), style.BorderColor(uitheme.AdaptiveInk.Line), a.RevealMotion()).Children(func() {
							ui.DynamicOn(func() metaFormSnap {
								_ = d.itemsRev.Get()
								if len(d.Items) == 1 {
									return metaFormSnap{single: d.Items[0].Meta}
								}
								if len(d.Items) > 1 {
									return metaFormSnap{album: d.AlbumMeta.Get()}
								}
								return metaFormSnap{}
							}, func(st metaFormSnap) {
								if st.single != nil {
									a.cloudMetadataForm(st.single, false)
								} else if st.album != nil {
									a.cloudAlbumMetadataForm(st.album)
								}
							})
						})
					})

					ui.DynamicOn(func() trackListSnap {
						_ = a.RevCloud().Get()
						st := trackListSnap{
							scanning: d.Scanning.Get(),
							itemsRev: d.itemsRev.Get(),
						}
						if b := s.Cloud; b != nil {
							st.check = b.Check
						}
						return st
					}, func(st trackListSnap) {
						items := d.Items
						if st.scanning || len(items) <= 1 {
							return
						}
						dupSet := map[string]bool{}
						if st.check != nil {
							for _, dup := range st.check.Duplicates {
								dupSet[strings.ToLower(dup.Key)] = true
							}
						}
						// Compact ordered track list for multi-track / album folder upload.
						ui.Column().Style(style.BorderWidth(1, 0, 0, 0), style.BorderColor(uitheme.AdaptiveInk.Line)).Children(func() {
							for idx, item := range items {
								i, it := idx, item
								isDup := dupSet[strings.ToLower(it.sha256Hex)]
								cloudListRow(it.id, func() {
									uikit.Mono(trackIndexLabel(items, i), 11.5).Style(style.TextColor(uitheme.AdaptiveInk.Muted), style.NoShrink(true))
									var sub []string
									if artist := strings.TrimSpace(it.Meta.artist.Peek()); artist != "" {
										sub = append(sub, artist)
									}
									if f := strings.ToUpper(string(it.probed.Format)); f != "" {
										sub = append(sub, f)
									}
									if it.probed.DurationMS > 0 {
										sub = append(sub, a.SongLength(it.probed.DurationMS))
									}
									cloudDetail(it.displayTitle(), uikit.JoinParts(sub), "")
									if isDup {
										uikit.Pill(uikit.PillWarn, nil, locales.CloudTrackExists())
									}
									uikit.Button(uikit.ButtonGhost, locales.CloudEdit(), nil).OnClick(func() {
										d.editingID.Set(it.id)
									})
									uikit.Button(uikit.ButtonGhost, "", uitheme.IcCross).Label(locales.ActionRemove()).Tooltip(locales.ActionRemove()).OnClick(func() {
										removeTrack(it.id)
									})
								})
							}
						})
					})
				}
			})
		})

		// Adaptive footer actions based on selected count and duplicate check.
		type submitSnap struct {
			busy      bool
			checking  bool
			scanning  bool
			itemCount int
			total     int
			dups      int
			ready     bool
			b         *store.CloudLibrary
			accountID string
		}
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.AlignContent(style.Center), style.Justify(style.SpaceBetween), style.Gap(8), style.Wrap(true)).Children(func() {
			uikit.Button(uikit.ButtonPlain, locales.CloudUploadedButton(), uitheme.IcNote).Key("cloud-uploaded-open").OnClick(func() {
				a.openCloudTracksFromUpload()
			})
			ui.Row().Style(style.Align(style.Center), style.AlignContent(style.Center), style.Justify(style.End), style.Gap(8), style.Wrap(true)).Children(func() {
				uikit.Button(uikit.ButtonPlain, locales.ActionCancel(), nil).OnClick(func() { open.Set(false) })
				ui.DynamicOn(func() submitSnap {
					_ = a.RevCloud().Get()
					_ = d.itemsRev.Get()
					b := s.Cloud
					items := d.Items
					scanning := d.Scanning.Get()
					ready := d.record != nil
					if d.record == nil && len(items) > 0 {
						ready = true
						for _, it := range items {
							titleOK := strings.TrimSpace(it.Meta.Title.Get()) != ""
							numsOK := it.Meta.numbersValid()
							if !titleOK || !numsOK {
								ready = false
							}
						}
						if !d.AlbumMeta.Get().valid() {
							ready = false
						}
					}
					if b == nil {
						return submitSnap{scanning: scanning, itemCount: len(items), ready: ready}
					}
					total, dups := 0, 0
					if b.Check != nil {
						total, dups = b.Check.Total, len(b.Check.Duplicates)
					}
					return submitSnap{
						busy: b.Pending["submit"], checking: b.CheckingDuplicate, scanning: scanning,
						itemCount: len(items), total: total, dups: dups, ready: ready,
						b: b, accountID: b.AccountID,
					}
				}, func(st submitSnap) {
					submit := func(allowDup bool) {
						if s.Cloud != st.b {
							return
						}
						done := func() { open.Set(false) }
						if d.record != nil {
							s.UploadCloudRecord(d.record.Ref, allowDup, done)
							a.SyncStore()
							return
						}
						items := d.Items
						if len(items) == 0 {
							return
						}
						toSend := items
						if !allowDup && st.b != nil && st.b.Check != nil && len(st.b.Check.Duplicates) > 0 {
							dupSet := make(map[string]bool, len(st.b.Check.Duplicates))
							for _, dup := range st.b.Check.Duplicates {
								dupSet[strings.ToLower(dup.Key)] = true
							}
							filtered := make([]*cloudUploadItem, 0, len(items))
							for _, it := range items {
								if !dupSet[strings.ToLower(it.sha256Hex)] {
									filtered = append(filtered, it)
								}
							}
							if len(filtered) == 0 {
								return
							}
							toSend = filtered
						}
						if len(toSend) == 1 {
							it := toSend[0]
							opts := client.CloudLibraryFileOptions{
								AllowDuplicate: allowDup,
								Metadata:       mergeUploadOverrides(d.AlbumMeta.Peek().Override(), it.Meta.uploadOverride(it.probed)),
							}
							if len(d.ArtworkData) > 0 && (!d.artworkFallback || !it.hasArtwork) {
								opts.Artwork = bytes.NewReader(d.ArtworkData)
							}
							if it.path != "" {
								s.UploadCloudFileReader(it.Name, it.openReader, opts, done)
							} else {
								s.UploadCloudFile(it.Name, it.data, opts, done)
							}
							a.SyncStore()
							return
						}
						files := make([]client.CloudLibraryBatchFile, len(toSend))
						itemMeta := make([]*domain.CloudMetadataOverride, len(toSend))
						anyItemMeta := false
						for i, it := range toSend {
							item := it
							files[i] = client.CloudLibraryBatchFile{Filename: item.Name, Open: item.openReader}
							if ov := item.Meta.uploadOverride(item.probed); ov != nil {
								itemMeta[i] = ov
								anyItemMeta = true
							}
						}
						opts := client.CloudLibraryBatchOptions{
							AllowDuplicate:  allowDup,
							JobTitle:        inferBatchTitle(toSend, d.FolderName.Peek(), d.AlbumMeta.Peek()),
							Metadata:        d.AlbumMeta.Peek().Override(),
							ArtworkFallback: d.artworkFallback,
						}
						if anyItemMeta {
							opts.ItemMetadata = itemMeta
						}
						if len(d.ArtworkData) > 0 {
							opts.Artwork = bytes.NewReader(d.ArtworkData)
						}
						s.UploadCloudBatch(files, opts, done)
						a.SyncStore()
					}
					busyLbl := locales.CloudUploading()
					disabled := st.busy || st.checking || st.scanning || !st.ready

					// Partial duplicates on multi-track folder/batch or local record: offer Skip existing & Re-upload all.
					multi := d.record != nil || st.itemCount > 1
					if multi && st.dups > 0 && st.dups < st.total {
						remaining := st.total - st.dups
						uikit.ButtonOff(uikit.ButtonPlain, locales.CloudUploadAllAgain(), nil, disabled).OnClick(func() { submit(true) })
						idle := locales.CloudUploadSkipExisting(strconv.Itoa(remaining))
						uikit.ButtonRooms(uikit.ButtonPrimary, uikit.Pick(st.busy, busyLbl, idle), nil, disabled, idle, busyLbl).OnClick(func() { submit(false) })
						return
					}
					// Single file or all tracks already exist -> prompt Upload anyway.
					if st.dups > 0 {
						idle := locales.CloudUploadAnyway()
						uikit.ButtonRooms(uikit.ButtonPrimary, uikit.Pick(st.busy, busyLbl, idle), nil, disabled, idle, busyLbl).OnClick(func() { submit(true) })
						return
					}
					idle := locales.CloudStartUpload()
					if d.record == nil && st.itemCount > 1 {
						idle = locales.CloudStartUploadCount(strconv.Itoa(st.itemCount))
					}
					uikit.ButtonRooms(uikit.ButtonPrimary, uikit.Pick(st.busy, busyLbl, idle), nil, disabled, idle, busyLbl).OnClick(func() { submit(false) })
				})
			})
		})
	})
	ui.DynamicOn(editingTrack, func(it *cloudUploadItem) {
		if it != nil {
			a.cloudUploadTrackEditView(d, it, open)
		}
	})
}

func (a View) cloudUploadCoverThumb(d *CloudUploadDraft) {
	ui.DynamicOn(d.artworkPreview.Get, func(bmp *ui.Bitmap) {
		if bmp != nil {
			ui.Image(bmp).Fit(ui.Cover).Style(
				style.Width(40), style.Height(40), style.Radius(uitheme.RadiusInner), style.NoShrink(true),
			)
		} else {
			uikit.IconWell(40, uitheme.AdaptiveInk.Track).Children(func() {
				ui.Icon(uitheme.IcNote).Style(style.FontSize(16), style.TextColor(uitheme.AdaptiveInk.Muted))
			})
		}
	})
}

func (a View) cloudUploadTrackEditView(d *CloudUploadDraft, it *cloudUploadItem, open *ui.Signal[bool]) {
	draft := it.Meta.clone()
	cancel := func() { d.editingID.Set("") }
	commit := func() {
		if strings.TrimSpace(draft.Title.Peek()) == "" {
			return
		}
		for _, sig := range []*ui.Signal[string]{draft.year, draft.trackNum, draft.trackCnt, draft.DiscNum, draft.discCnt} {
			if _, ok := parseOptUint16(sig.Peek()); !ok {
				return
			}
		}
		it.Meta.copyFrom(draft)
		d.editingID.Set("")
		d.itemsRev.Set(d.itemsRev.Peek() + 1)
	}
	ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
		uikit.Button(uikit.ButtonGhost, "", uitheme.IcBack).Label(locales.ActionBack()).Tooltip(locales.ActionBack()).OnClick(cancel)
		ui.Text(locales.CloudEditTitle()).Style(style.FontSize(16), style.FontWeight(650))
		ui.Spacer()
		uikit.Button(uikit.ButtonGhost, "", uitheme.IcCross).Label(locales.ActionClose()).Tooltip(locales.ActionClose()).OnClick(func() { open.Set(false) })
	})
	uikit.DialogScroll("cloud-upload-edit-body", style.Shrink(1), style.MinHeight(0)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
			a.cloudMetadataForm(draft, false)
		})
	})
	ui.Row().Style(style.Justify(style.End), style.Gap(8)).Children(func() {
		uikit.Button(uikit.ButtonPlain, locales.ActionCancel(), nil).OnClick(cancel)
		ui.DynamicOn(func() bool {
			titleOK := strings.TrimSpace(draft.Title.Get()) != ""
			numsOK := draft.numbersValid()
			return titleOK && numsOK
		}, func(valid bool) {
			uikit.ButtonOff(uikit.ButtonPrimary, locales.CloudDone(), nil, !valid).OnClick(commit)
		})
	})
}

func (a View) cloudAlbumMetadataForm(m *cloudAlbumMetaFields) {
	if m == nil {
		return
	}
	fieldCol := func(key, title string, sig *ui.Signal[string]) ui.Element {
		var box ui.Element
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(4)).Children(func() {
			ui.Text(title).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true))
			box, _ = uikit.FieldBoxLabeled(key, title, sig, "", false)
			box.Style(style.Width(style.Fill), style.MinWidth(0))
		})
		return box
	}
	ui.Row().Style(style.Gap(10)).Children(func() {
		fieldCol("cloud-album-album", locales.CloudFieldAlbum(), m.Album)
		fieldCol("cloud-album-genre", locales.CloudFieldGenre(), m.Genre)
	})
	ui.Row().Style(style.Gap(10)).Children(func() {
		fieldCol("cloud-album-artist", locales.CloudFieldArtist(), m.Artist)
		fieldCol("cloud-album-album-artist", locales.CloudFieldAlbumArtist(), m.albumArtist)
	})
	ui.Row().Style(style.Gap(10)).Children(func() {
		fieldCol("cloud-album-year", locales.CloudFieldYear(), m.Year).Style(cloudFieldBorder(func() bool { _, ok := parseOptUint16(m.Year.Get()); return ok }))
		fieldCol("cloud-album-composer", locales.CloudFieldComposer(), m.composer)
	})
	ui.Row().Style(style.Gap(10), style.Align(style.Start)).Children(func() {
		fieldCol("cloud-album-comment", locales.CloudFieldComment(), m.comment)
		ui.Column().Style(style.Align(style.Start), style.Gap(4), style.NoShrink(true)).Children(func() {
			ui.Text(locales.CloudFieldCompilation()).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true))
			uikit.Segmented("cloud-album-compilation", m.compilation, []string{"—", locales.CloudNo(), locales.CloudYes()}, nil)
		})
	})
}

func mergeUploadOverrides(shared, item *domain.CloudMetadataOverride) *domain.CloudMetadataOverride {
	if shared == nil {
		return item
	}
	if item == nil {
		return shared
	}
	merged := *shared
	if item.Title != nil {
		merged.Title = item.Title
	}
	if item.Artist != nil {
		merged.Artist = item.Artist
	}
	if item.Album != nil {
		merged.Album = item.Album
	}
	if item.AlbumArtist != nil {
		merged.AlbumArtist = item.AlbumArtist
	}
	if item.Genre != nil {
		merged.Genre = item.Genre
	}
	if item.Composer != nil {
		merged.Composer = item.Composer
	}
	if item.Comment != nil {
		merged.Comment = item.Comment
	}
	if item.Year != nil {
		merged.Year = item.Year
	}
	if item.TrackNumber != nil {
		merged.TrackNumber = item.TrackNumber
	}
	if item.TrackCount != nil {
		merged.TrackCount = item.TrackCount
	}
	if item.DiscNumber != nil {
		merged.DiscNumber = item.DiscNumber
	}
	if item.DiscCount != nil {
		merged.DiscCount = item.DiscCount
	}
	if item.Compilation != nil {
		merged.Compilation = item.Compilation
	}
	return &merged
}

// ---------------------------------------------------------------------------
// 3. Uploaded tracks manager + full 14-field metadata editor
// ---------------------------------------------------------------------------

const cloudTrackRowHeight = 60

func (a View) cloudTracksDialog(d *cloudTracksDraft, open *ui.Signal[bool]) {
	if d == nil {
		return
	}
	if d.scroll == nil {
		d.scroll = ui.NewScrollState()
	}
	s := a.Store()
	ui.DynamicOn(d.Editing.Get, func(ed *domain.CloudTrack) {
		if ed != nil {
			a.cloudTrackEditView(d, *ed, open)
			return
		}
		ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
			if d.returnToUpload && a.CloudForm() != nil && a.CloudForm().Upload != nil {
				uikit.Button(uikit.ButtonGhost, "", uitheme.IcBack).Key("cloud-tracks-back").Label(locales.ActionBack()).Tooltip(locales.ActionBack()).OnClick(func() {
					a.returnToCloudUploadFromTracks()
				})
			}
			ui.Text(locales.CloudUploadedTitle()).Style(style.FontSize(16), style.FontWeight(650))
			ui.Spacer()
			uikit.Button(uikit.ButtonGhost, "", uitheme.IcCross).Label(locales.ActionClose()).Tooltip(locales.ActionClose()).OnClick(func() { open.Set(false) })
		})
		ui.DynamicOn(a.RevServer().Get, func(_ uint64) {
			accounts := s.CloudAccounts()
			if len(accounts) > 1 {
				a.cloudTargetRow(locales.SettingsNavAccount(), accounts, func(_ string) {
					d.deleting.Set(0)
					d.scroll.ScrollTo(0, 0)
				})
			}
		})
		ui.DynamicOn(func() string {
			_ = a.RevCloud().Get()
			if s.Cloud == nil {
				return ""
			}
			return s.Cloud.ActionErr
		}, cloudError)

		type tracksViewSnap struct {
			b         *store.CloudLibrary
			hasTracks bool
			loading   bool
			err       string
		}
		viewSnap := ui.NewMemo(func() tracksViewSnap {
			_ = a.RevCloud().Get()
			b := s.Cloud
			if b == nil {
				return tracksViewSnap{}
			}
			has := b.Tracks != nil && len(b.Tracks.Tracks) > 0
			return tracksViewSnap{
				b:         b,
				hasTracks: has,
				loading:   !has && b.LoadingTracks,
				err:       b.TracksErr,
			}
		})

		ui.DynamicOn(func() bool { return viewSnap.Get().hasTracks }, func(hasTracks bool) {
			if !hasTracks {
				uikit.DialogScroll("cloud-tracks-body", style.Shrink(1), style.MinHeight(0)).Children(func() {
					ui.DynamicOn(viewSnap.Get, func(st tracksViewSnap) {
						if st.b == nil {
							return
						}
						retryTracks := func() {
							if s.Cloud == st.b {
								s.LoadCloudTracks()
								a.SyncStore()
							}
						}
						cloudListState(st.loading, st.err, locales.CloudNoTracks(), retryTracks)
					})
				})
				return
			}

			ui.DynamicOn(func() string { return viewSnap.Get().err }, func(errMsg string) {
				if errMsg == "" {
					return
				}
				b := ui.Untrack(func() *store.CloudLibrary { return s.Cloud })
				ui.Column().Style(style.Gap(10), style.Padding(6, 0, 10, 0)).Children(func() {
					cloudError(errMsg)
					ui.Row().Children(func() {
						uikit.Button(uikit.ButtonPlain, locales.ActionRetry(), nil).OnClick(func() {
							if s.Cloud == b {
								s.LoadCloudTracks()
								a.SyncStore()
							}
						})
					})
				})
			})

			deletingSel := ui.NewSelector(d.deleting)
			busyMemo := ui.NewMemo(func() bool {
				_ = a.RevCloud().Get()
				return s.Cloud != nil && s.Cloud.Pending["track"]
			})
			type indexedCloudTracks struct {
				tracks []domain.CloudTrack
				byID   map[uint32]domain.CloudTrack
				order  []uint32
			}
			tracksIdx := ui.NewMemoFunc(func() indexedCloudTracks {
				_ = a.RevCloud().Get()
				b := s.Cloud
				if b == nil || b.Tracks == nil {
					return indexedCloudTracks{}
				}
				src := b.Tracks.Tracks
				copied := make([]domain.CloudTrack, len(src))
				copy(copied, src)
				byID := make(map[uint32]domain.CloudTrack, len(copied))
				order := make([]uint32, len(copied))
				for i, tr := range copied {
					byID[tr.CloudID] = tr
					order[i] = tr.CloudID
				}
				return indexedCloudTracks{tracks: copied, byID: byID, order: order}
			}, func(a, b indexedCloudTracks) bool {
				return slices.Equal(a.tracks, b.tracks)
			})
			trackIDs := ui.NewMemoFunc(func() []uint32 {
				return tracksIdx.Get().order
			}, slices.Equal)

			list := ui.List(trackIDs, func(id uint32) uint32 { return id }, func(cloudID uint32, _ ui.ListRow) {
				lastTrack := ui.Untrack(func() domain.CloudTrack {
					return tracksIdx.Get().byID[cloudID]
				})
				trackMemo := ui.NewMemo(func() domain.CloudTrack {
					if cur, ok := tracksIdx.Get().byID[cloudID]; ok {
						lastTrack = cur
					}
					return lastTrack
				})
				titleFn := func() string { return trackMemo.Get().Title }
				detailFn := func() string {
					t := trackMemo.Get()
					var detail []string
					for _, part := range []string{t.Artist, t.Album, strings.ToUpper(t.Format), a.SongLength(int(t.DurationMS))} {
						if part != "" {
							detail = append(detail, part)
						}
					}
					return uikit.JoinParts(detail)
				}
				cloudListRow(cloudID, func() {
					ui.DynamicOn(func() bool { return deletingSel.Is(cloudID) }, func(isDeleting bool) {
						if isDeleting {
							cloudDetailFn(titleFn, func() string { return locales.CloudDeleteWarning() })
							uikit.Button(uikit.ButtonPlain, locales.CloudConfirmDelete(), nil).Disabled(busyMemo.Get).OnClick(func() {
								if s.Cloud != nil {
									s.DeleteCloudTracks([]uint32{cloudID}, func() { d.deleting.Set(0) })
									a.SyncStore()
								}
							})
							uikit.Button(uikit.ButtonGhost, locales.ActionCancel(), nil).Disabled(busyMemo.Get).OnClick(func() {
								s.ClearCloudActionErr()
								d.deleting.Set(0)
								a.SyncStore()
							})
							return
						}
						cloudDetailFn(titleFn, detailFn)
						uikit.Button(uikit.ButtonGhost, locales.CloudEdit(), nil).Disabled(busyMemo.Get).OnClick(func() {
							t := trackMemo.Peek()
							s.ClearCloudActionErr()
							d.deleting.Set(0)
							d.Meta = newCloudMetaFromTrack(t)
							copyTrack := t
							d.Editing.Set(&copyTrack)
							a.SyncStore()
						})
						uikit.Button(uikit.ButtonGhost, locales.ActionDelete(), nil).Disabled(busyMemo.Get).OnClick(func() {
							s.ClearCloudActionErr()
							d.deleting.Set(cloudID)
							a.SyncStore()
						})
					})
				})
			}).EstimatedRowHeight(cloudTrackRowHeight).RowStyle(style.Attr{})

			list.Key("cloud-tracks-body").TrackScroll(d.scroll).Style(
				style.Margin(-uikit.DialogFocusRingBleed),
				style.Padding(uikit.DialogFocusRingBleed),
				style.Shrink(1),
				style.MinHeight(0),
			)
			d.ListEl = list
			ui.OnCleanup(func() {
				if d.ListEl == list {
					d.ListEl = nil
				}
			})
		})
	})
}

func (a View) cloudTrackEditView(d *cloudTracksDraft, orig domain.CloudTrack, open *ui.Signal[bool]) {
	s := a.Store()
	back := func() { a.exitCloudTrackEdit(d) }
	ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
		uikit.Button(uikit.ButtonGhost, "", uitheme.IcBack).Label(locales.ActionBack()).Tooltip(locales.ActionBack()).OnClick(back)
		ui.Text(locales.CloudEditTitle()).Style(style.FontSize(16), style.FontWeight(650))
		ui.Spacer()
		uikit.Button(uikit.ButtonGhost, "", uitheme.IcCross).Label(locales.ActionClose()).Tooltip(locales.ActionClose()).OnClick(func() { open.Set(false) })
	})
	uikit.DialogScroll("cloud-edit-body", style.Shrink(1), style.MinHeight(0)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
			a.cloudMetadataForm(d.Meta, true)
			ui.DynamicOn(func() string {
				_ = a.RevCloud().Get()
				if s.Cloud != nil {
					return s.Cloud.ActionErr
				}
				return ""
			}, cloudError)
		})
	})
	type saveSnap struct {
		edit    domain.CloudTrackEdit
		changed bool
		valid   bool
		busy    bool
		b       *store.CloudLibrary
	}
	ui.Row().Style(style.Justify(style.End), style.Gap(8)).Children(func() {
		uikit.Button(uikit.ButtonPlain, locales.ActionCancel(), nil).OnClick(back)
		ui.DynamicOn(func() saveSnap {
			_ = a.RevCloud().Get()
			edit, changed := d.Meta.trackEdit(orig)
			titleOK := strings.TrimSpace(d.Meta.Title.Get()) != ""
			numsOK := d.Meta.numbersValid()
			valid := titleOK && numsOK
			b := s.Cloud
			busy := b != nil && b.Pending["track"]
			return saveSnap{edit: edit, changed: changed, valid: valid, busy: busy, b: b}
		}, func(st saveSnap) {
			uikit.ButtonOff(uikit.ButtonPrimary, locales.ActionSave(), nil, !st.valid || !st.changed || st.busy).OnClick(func() {
				if s.Cloud != st.b {
					return
				}
				s.EditCloudTrack(st.edit, back)
				a.SyncStore()
			})
		})
	})
}

func (a View) cloudMetadataForm(m *cloudMetaFields, includeRating bool) {
	if m == nil {
		return
	}
	fieldCol := func(key, title string, sig *ui.Signal[string]) ui.Element {
		var box ui.Element
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Text(title).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true))
			box, _ = uikit.FieldBoxLabeled(key, title, sig, "", false)
			box.Style(style.Width(style.Fill), style.MinWidth(0))
		})
		return box
	}
	numBorder := func(sig *ui.Signal[string]) style.Attr {
		return cloudFieldBorder(func() bool { _, ok := parseOptUint16(sig.Get()); return ok })
	}
	pairCol := func(key, title, countLabel string, numSig, cntSig *ui.Signal[string]) {
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Text(title).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true))
			ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
				b1, _ := uikit.FieldBoxLabeled(key+"-num", title, numSig, "#", false)
				b1.Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), numBorder(numSig))
				ui.Text("/").Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Faint))
				b2, _ := uikit.FieldBoxLabeled(key+"-cnt", countLabel, cntSig, "", false)
				b2.Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), numBorder(cntSig))
			})
		})
	}
	fieldCol("cloud-meta-title", locales.CloudFieldTitle(), m.Title).Style(cloudFieldBorder(func() bool { return strings.TrimSpace(m.Title.Get()) != "" }))
	ui.Row().Style(style.Gap(10)).Children(func() {
		fieldCol("cloud-meta-artist", locales.CloudFieldArtist(), m.artist)
		fieldCol("cloud-meta-album-artist", locales.CloudFieldAlbumArtist(), m.albumArtist)
	})
	ui.Row().Style(style.Gap(10)).Children(func() {
		fieldCol("cloud-meta-album", locales.CloudFieldAlbum(), m.album)
		fieldCol("cloud-meta-genre", locales.CloudFieldGenre(), m.Genre)
	})
	ui.Row().Style(style.Gap(10)).Children(func() {
		fieldCol("cloud-meta-year", locales.CloudFieldYear(), m.year).Style(numBorder(m.year))
		pairCol("cloud-meta-track", locales.CloudFieldTrack(), locales.RuleTrackCount(), m.trackNum, m.trackCnt)
	})
	ui.Row().Style(style.Gap(10)).Children(func() {
		pairCol("cloud-meta-disc", locales.CloudFieldDisc(), locales.RuleDiscCount(), m.DiscNum, m.discCnt)
		fieldCol("cloud-meta-composer", locales.CloudFieldComposer(), m.Composer)
	})
	if includeRating {
		ui.Row().Style(style.GapX(16), style.GapY(10), style.Align(style.Start), style.Justify(style.SpaceBetween), style.Wrap(true)).Children(func() {
			ui.Column().Style(style.Align(style.Start), style.Gap(4), style.NoShrink(true)).Children(func() {
				ui.Text(locales.CloudFieldRating()).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true))
				uikit.Segmented("cloud-meta-rating", m.Rating, []string{"—", "1★", "2★", "3★", "4★", "5★"}, nil)
			})
			ui.Column().Style(style.Align(style.Start), style.Gap(4), style.NoShrink(true)).Children(func() {
				ui.Text(locales.CloudFieldCompilation()).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true))
				uikit.Segmented("cloud-meta-compilation", m.Compilation, []string{locales.CloudNo(), locales.CloudYes()}, nil)
			})
		})
		fieldCol("cloud-meta-comment", locales.CloudFieldComment(), m.Comment)
	} else {
		ui.Row().Style(style.Gap(10), style.Align(style.Start)).Children(func() {
			fieldCol("cloud-meta-comment", locales.CloudFieldComment(), m.Comment)
			ui.Column().Style(style.Align(style.Start), style.Gap(4), style.NoShrink(true)).Children(func() {
				ui.Text(locales.CloudFieldCompilation()).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true))
				uikit.Segmented("cloud-meta-compilation", m.Compilation, []string{locales.CloudNo(), locales.CloudYes()}, nil)
			})
		})
	}
}

// ---------------------------------------------------------------------------
// 4. Left-bottom sidebar activity slot (active uploads/transfers only; no Queue tab)
// ---------------------------------------------------------------------------

func (a View) CloudNowSlot() {
	s := a.Store()
	type cardSnap struct {
		active, failed, pending           bool
		id, title, targetSF, art, errText string
		kind                              domain.CloudJobKind
		status                            domain.CloudJobStatus
		completed, total                  int
	}
	readSnap := ui.NewMemo(func() cardSnap {
		_ = a.RevCloud().Get()
		act := &s.CloudActivity
		var j domain.CloudJobSummary
		var failed bool
		switch {
		case len(act.Active) > 0:
			j = act.Active[0]
		case act.Failed != nil:
			j, failed = *act.Failed, true
		default:
			return cardSnap{}
		}
		return cardSnap{
			active: true, failed: failed, pending: act.Pending["job:"+j.ID],
			id: j.ID, title: j.Title, targetSF: j.TargetStorefront, art: j.ArtworkURL, errText: j.Error,
			kind: j.Kind, status: j.Status, completed: j.CompletedItems, total: j.TotalItems,
		}
	})
	live := func() bool { return readSnap.Get().active }
	reading := ui.NewSignal(ui.Untrack(readSnap.Get))
	shown := ui.AnimateTo(func() float32 {
		if live() {
			return 1
		}
		return 0
	}, ui.Animation{Duration: uitheme.SidebarSlide, Ease: ui.EaseOut})

	ui.Watch(readSnap.Get, func(next, _ cardSnap) {
		if next.active {
			reading.Set(next)
		}
	})
	ui.Watch(func() bool {
		return !live() && shown.Get() < 0.01
	}, func(clear, _ bool) {
		if clear {
			reading.Set(cardSnap{})
		}
	})

	type cardKey struct {
		active, failed, hasArt bool
		id                     string
	}
	ui.Column().Key("cloud-now-slot").Style(
		style.Overflow(style.Clip),
		style.Height(func() style.Length {
			if !reading.Get().active {
				return style.Px(0)
			}
			return style.Px((uikit.NowHeight + uikit.NowGap) * shown.Get())
		}),
		ui.LiveOpacity(shown),
	).Children(func() {
		ui.DynamicOn(func() cardKey {
			st := reading.Get()
			return cardKey{active: st.active, failed: st.failed, hasArt: st.art != "", id: st.id}
		}, func(k cardKey) {
			if !k.active {
				return
			}
			card := ui.Row().Key("cloud-now").Style(
				style.Height(uikit.NowHeight), style.Padding(8), style.Gap(10),
				style.Radius(uitheme.RadiusControl), style.Align(style.Center),
			)
			uikit.PaintSideFill(card, uitheme.AdaptiveInk.Wash, uitheme.AdaptiveInk.Track)
			card.Children(func() {
				if k.hasArt {
					widgets.ShowCover(func() widgets.Cover {
						return widgets.Cover{
							ArtTemplate: reading.Get().art, ArtPx: 80, HoldArt: a.HoldArt, ArtKey: a.ArtKey,
							Placeholder: uitheme.AdaptiveInk.Track, Size: 40, Radius: uitheme.RadiusInner, Color: 1,
						}
					})
				} else {
					bg, fg, ic := uitheme.AdaptiveInk.AccentSoft, uitheme.AdaptiveInk.Accent, uitheme.IcUpload
					if k.failed {
						bg, fg, ic = uitheme.AdaptiveInk.BadSoft, uitheme.AdaptiveInk.Bad, uitheme.IcWarn
					}
					uikit.IconWell(40, bg).Children(func() {
						ui.Icon(ic).Style(style.FontSize(16), style.TextColor(fg))
					})
				}
				ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					ui.Text(func() string {
						if title := strings.TrimSpace(reading.Get().title); title != "" {
							return title
						}
						return locales.CloudUploadTitle()
					}).Style(style.FontSize(12), style.FontWeight(600), style.Ellipsis("…"), style.SingleLine(true))
					subColor := uitheme.AdaptiveInk.Muted
					if k.failed {
						subColor = uitheme.AdaptiveInk.Bad
					}
					ui.Text(func() string {
						st := reading.Get()
						switch {
						case st.failed:
							return locales.CloudSidebarFailed()
						case st.status == domain.CloudJobQueued:
							return locales.CloudSidebarQueued()
						case st.kind == domain.CloudJobKindTransfer:
							return locales.CloudSidebarTransferring(strings.ToUpper(st.targetSF), strconv.Itoa(st.completed), strconv.Itoa(max(1, st.total)))
						default:
							return locales.CloudSidebarUploading(strconv.Itoa(st.completed), strconv.Itoa(max(1, st.total)))
						}
					}).Tooltip(func() string { return reading.Get().errText }).Style(
						style.FontSize(10.5), style.FontWeight(500), style.FontFeatures("tnum"),
						style.SingleLine(true), style.Ellipsis("…"), style.TextColor(subColor),
					)
					if !k.failed {
						fill := ui.AnimateTo(func() float32 {
							st := reading.Get()
							frac := float32(0)
							if st.total > 0 {
								frac = min(float32(1), float32(st.completed)/float32(st.total))
							}
							if st.status == domain.CloudJobRunning && frac < 0.08 {
								frac = 0.08
							}
							return frac
						}, ui.Animation{Duration: 220 * time.Millisecond, Ease: ui.EaseOut})
						ui.Box().Style(style.Height(3), style.Margin(2, 0, 0, 0), style.Radius(uitheme.RadiusFull), style.Background(uitheme.AdaptiveInk.Track)).Children(func() {
							ui.Box().Style(
								style.Width(func() style.Length { return style.Percent(fill.Get() * 100) }),
								style.Height(3), style.Radius(uitheme.RadiusFull), style.Background(uitheme.AdaptiveInk.Accent),
							)
						})
					}
				})
				isPending := func() bool { return reading.Get().pending }
				if k.failed {
					uikit.Button(uikit.ButtonGhost, "", uitheme.IcSync).Disabled(isPending).Label(locales.ActionRetry()).Tooltip(locales.ActionRetry()).OnClick(func() {
						s.RetryCloudJob(k.id)
						a.SyncStore()
					})
					uikit.Button(uikit.ButtonGhost, "", uitheme.IcCross).Disabled(isPending).Label(locales.ActionClose()).Tooltip(locales.ActionClose()).OnClick(func() {
						s.DismissFailedCloudJob(k.id)
						a.SyncStore()
					})
				} else {
					uikit.Button(uikit.ButtonGhost, "", uitheme.IcCross).Disabled(isPending).Label(locales.ActionCancel()).Tooltip(locales.ActionCancel()).OnClick(func() {
						s.CancelCloudJob(k.id)
						a.SyncStore()
					})
				}
			})
		})
	})
}

// ---------------------------------------------------------------------------
// Shared compact visual helpers
// ---------------------------------------------------------------------------

func cloudTitle(text string) {
	ui.Text(text).Tooltip(text).Style(style.FontSize(13), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
}

func cloudNote(text string) ui.Element {
	return ui.Text(text).Style(style.FontSize(12.5), style.TextColor(uitheme.AdaptiveInk.Muted), style.LineHeight(1.4), style.MinWidth(0), style.Shrink(1))
}

func cloudError(msg string) {
	if msg != "" {
		cloudNote(msg).Style(style.TextColor(uitheme.AdaptiveInk.Bad))
	}
}

func cloudListState(loading bool, err, empty string, onRetry func()) {
	switch {
	case err != "":
		ui.Column().Style(style.Gap(10), style.Padding(10, 0)).Children(func() {
			cloudError(err)
			if onRetry != nil {
				ui.Row().Children(func() { uikit.Button(uikit.ButtonPlain, locales.ActionRetry(), nil).OnClick(onRetry) })
			}
		})
	case loading:
		for range 3 {
			ui.Column().Style(style.Gap(6), style.Padding(6, 0)).Children(func() { uikit.Skeleton(160, 13); uikit.Skeleton(220, 11) })
		}
	default:
		cloudNote(empty)
	}
}

func cloudListRow(key any, fn func()) {
	ui.Row().Key(key).Style(style.Align(style.Center), style.Padding(10, 0), style.Gap(8),
		style.BorderWidth(0, 0, 1, 0), style.BorderColor(uitheme.AdaptiveInk.Line)).Children(fn)
}

func cloudDetail(title, detail, err string) {
	ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(3)).Children(func() {
		cloudTitle(title)
		if detail != "" {
			cloudNote(detail).Tooltip(detail).Style(style.SingleLine(true), style.Ellipsis("…"))
		}
		if err != "" {
			cloudNote(err).Tooltip(err).Style(style.SingleLine(true), style.Ellipsis("…"), style.TextColor(uitheme.AdaptiveInk.Bad))
		}
	})
}

func cloudDetailFn(title, detail func() string) {
	ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(3)).Children(func() {
		ui.Text(title).Tooltip(title).Style(style.FontSize(13), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
		ui.Show(func() bool { return detail() != "" }, func() {
			ui.Text(detail).Tooltip(detail).Style(style.FontSize(12.5), style.TextColor(uitheme.AdaptiveInk.Muted), style.LineHeight(1.4), style.MinWidth(0), style.Shrink(1), style.SingleLine(true), style.Ellipsis("…"))
		})
	})
}
