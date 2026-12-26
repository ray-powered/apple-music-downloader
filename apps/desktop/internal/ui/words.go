package ui

import (
	"strconv"
	"strings"
	"time"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
	"amdl/internal/format"
	"amdl/internal/progress"
)

// words keeps what one function made of each input, so a frame showing the
// same text reads it instead of making it again: a list made every row's
// subtitle, count and quality every frame. Its key holds everything the
// text says, and build reads nothing else. It starts afresh once it holds
// wordsMax inputs, so inputs that come and go, as a running job's count,
// do not pile up.
type words[K comparable] struct{ m map[K]string }

const wordsMax = 2048

func (w *words[K]) of(k K, build func(K) string) string {
	if s, ok := w.m[k]; ok {
		return s
	}
	if w.m == nil || len(w.m) >= wordsMax {
		w.m = make(map[K]string)
	}
	s := build(k)
	w.m[k] = s
	return s
}

// texts are the App's words, one per kind of text.
type texts struct {
	rowSub   words[rowSubKey]
	rowCount words[rowCountKey]
	quality  words[qualityKey]
	hitKey   words[hitID]
	hitFrom  words[hitID]
	facts    words[tileFactsKey]
	songs    words[hitFactsKey]
	hints    words[hintsKey]
	length   words[int]
	trackSub words[trackSubKey]
	// recordNote is a record row's failed tracks, region a storefront's
	// tag.
	recordNote  words[recordNoteKey]
	region      words[string]
	recordFrom  words[domain.ResourceRef]
	tileLabel   words[tileLabelKey]
	countsBars  map[countsBarKey]progress.Album
	rowKeys     map[string]any
	moreActions string
}

// rowKey returns a pre-boxed any key for s so c.Key(a.rowKey(...)) does not
// heap-allocate a string interface header for every visible row on every frame.
func (a *App) rowKey(s string) any {
	if k, ok := a.texts.rowKeys[s]; ok {
		return k
	}
	if a.texts.rowKeys == nil || len(a.texts.rowKeys) >= wordsMax {
		a.texts.rowKeys = make(map[string]any)
	}
	var k any = s
	a.texts.rowKeys[s] = k
	return k
}

type tileLabelKey struct {
	kind uint8
	name string
}

const (
	tileLabelDownload uint8 = iota
	tileLabelOpen
	tileLabelInQueue
	tileLabelPaused
	tileLabelInLibraryAgain
	tileLabelStarting
)

func (a *App) tileActionLabel(kind uint8, name string) string {
	return a.texts.tileLabel.of(tileLabelKey{kind: kind, name: name}, func(k tileLabelKey) string {
		switch k.kind {
		case tileLabelDownload:
			return locales.TileDownloadItem(k.name)
		case tileLabelOpen:
			return locales.TileOpenItem(k.name)
		case tileLabelInQueue:
			return locales.TileInQueueLabel(k.name)
		case tileLabelPaused:
			return locales.TilePausedResumeLabel(k.name)
		case tileLabelInLibraryAgain:
			return locales.TileInLibraryAgainLabel(k.name)
		case tileLabelStarting:
			return locales.TileStartingDownload(k.name)
		default:
			return k.name
		}
	})
}

type countsBarKey struct {
	completed, skipped, failed, cancelled, total int
	failedJob                                    bool
}

// countsAlbum caches outcomeCountsBar so queue and record rows draw AlbumBar
// without allocating a Runs slice on every frame.
func (a *App) countsAlbum(completed, skipped, failed, cancelled, total int, failedJob bool) progress.Album {
	if total <= 0 && !failedJob {
		return progress.Album{}
	}
	k := countsBarKey{completed: completed, skipped: skipped, failed: failed, cancelled: cancelled, total: total, failedJob: failedJob}
	if al, ok := a.texts.countsBars[k]; ok {
		return al
	}
	if a.texts.countsBars == nil || len(a.texts.countsBars) >= wordsMax {
		a.texts.countsBars = make(map[countsBarKey]progress.Album)
	}
	al := outcomeCountsBar(completed, skipped, failed, cancelled, total, failedJob, progress.Album{})
	a.texts.countsBars[k] = al
	return al
}

// jobAlbum returns the job's AlbumBar model (falling back to cached counters
// plus overall live progress until all tracks arrive) and whether the job is
// still resolving tracks.
func (a *App) jobAlbum(j *store.Job) (al progress.Album, resolving bool) {
	al = j.Album()
	if al.Total == 0 || len(j.Items) < j.TotalItems {
		if j.TotalItems > 0 || j.Status == domain.JobFailed {
			al = a.countsAlbum(j.CompletedItems, j.SkippedItems, j.FailedItems, j.CancelledItems, j.TotalItems, j.Status == domain.JobFailed)
			if j.Status == domain.JobRunning && al.Total > 0 {
				live := min(1, max(al.Done, j.Overall()))
				if al.Total == 1 && al.Lit == 0 {
					al.Runs = []progress.Run{{Status: domain.ItemDownloading, Share: live}}
					al.Done = live
					al.Live = live
				} else {
					al.Live = live
				}
				al.Percent = j.Percent()
			}
		} else {
			resolving = j.Status == domain.JobQueued || j.Status == domain.JobRunning
		}
	}
	return al, resolving
}

type rowSubKey struct {
	by, typ, title string
	finished       time.Time
}

// jobSubtitle is rowSubtitle, made once for what it says.
func (a *App) jobSubtitle(j *store.Job) string {
	if j.IsMusicVideo() {
		r := a.Store.Queue.Find(domain.ResourceRef{Kind: domain.ResourceMusicVideo, ID: j.ResourceID})
		return videoFacts(j.ArtistName, "MV", a.videoDuration(r, j))
	}
	by := j.ArtistName
	if by == "" {
		by = j.CuratorName
	}
	k := rowSubKey{by: by, typ: j.Type, title: j.Title}
	if j.Status == domain.JobCompleted && j.FinishedAt != nil {
		k.finished = *j.FinishedAt
	}
	return a.texts.rowSub.of(k, func(k rowSubKey) string {
		j := store.Job{Job: domain.Job{ArtistName: k.by, Type: k.typ, Title: k.title, Status: domain.JobQueued}}
		if !k.finished.IsZero() {
			j.Status, j.FinishedAt = domain.JobCompleted, &k.finished
		}
		return rowSubtitle(&j)
	})
}

type rowCountKey struct {
	total, done, percent int
	running              bool
}

// jobCount is rowCount, made once for what it says.
func (a *App) jobCount(j *store.Job) string {
	if j.IsMusicVideo() {
		if j.Status == domain.JobRunning {
			return strconv.Itoa(j.Percent()) + "%"
		}
		return ""
	}
	k := rowCountKey{total: j.TotalItems, done: j.Done(), running: j.Status == domain.JobRunning}
	if k.running {
		k.percent = j.Percent()
	}
	return a.texts.rowCount.of(k, func(k rowCountKey) string {
		j := store.Job{Job: domain.Job{TotalItems: k.total, CompletedItems: k.done, Status: domain.JobQueued}, Progress: float64(k.percent) / 100}
		if k.running {
			j.Status = domain.JobRunning
		}
		return rowCount(&j)
	})
}

// jobQualityText is jobQuality, made once for what it says.
func (a *App) jobQualityText(j *store.Job) string {
	for i := range j.Items {
		if it := &j.Items[i]; it.Codec != "" {
			return a.qualityText(it.Codec, it.BitDepth, it.SampleRate, it.Bitrate)
		}
	}
	return ""
}

func (a *App) qualityText(codec string, depth, rate, bitrate int) string {
	return a.texts.quality.of(qualityKey{Codec: codec, Depth: depth, Rate: rate, Bitrate: bitrate}, func(k qualityKey) string {
		return format.Quality(k.Codec, k.Depth, k.Rate, k.Bitrate)
	})
}

type hitID struct{ typ, id string }

// hitKey is store.HitKey, made once for each hit.
func (a *App) hitKey(h client.SearchHit) string {
	return a.texts.hitKey.of(hitID{h.Type, h.ID}, func(k hitID) string {
		return store.HitKey(client.SearchHit{Type: k.typ, ID: k.id})
	})
}

// hitFrom is the name a flight from a hit's tile goes by ("hit:" and its
// key), made once for each hit.
func (a *App) hitFrom(h client.SearchHit) string {
	return a.texts.hitFrom.of(hitID{h.Type, h.ID}, func(k hitID) string {
		return "hit:" + store.HitKey(client.SearchHit{Type: k.typ, ID: k.id})
	})
}

type tileFactsKey struct{ typ, genre, artist, name, date, kind string }

// tileLine is a tile's facts joined, made once for what they say.
func (a *App) tileLine(h client.SearchHit) string {
	return a.texts.facts.of(tileFactsKey{h.Type, h.Genre, h.ArtistName, h.Name, h.ReleaseDate, h.ReleaseKind}, func(k tileFactsKey) string {
		return strings.Join(tileFacts(client.SearchHit{Type: k.typ, Genre: k.genre, ArtistName: k.artist, Name: k.name, ReleaseDate: k.date, ReleaseKind: k.kind}), " · ")
	})
}

type hitFactsKey struct {
	artist, album string
	ms            int
}

// songLine is a song card's facts joined, made once for what they say.
func (a *App) songLine(h client.SearchHit) string {
	return a.texts.songs.of(hitFactsKey{h.ArtistName, h.AlbumName, h.DurationMS}, func(k hitFactsKey) string {
		return strings.Join(hitFacts(client.SearchHit{ArtistName: k.artist, AlbumName: k.album, DurationMS: k.ms}), " · ")
	})
}

// hintsKey is a hit's traits, as many as a hint reads, and whether its
// tile is small.
type hintsKey struct {
	t     [4]string
	n     int
	small bool
}

// tileHints is shortHints, made once for each set of traits.
func (a *App) tileHints(h client.SearchHit, size float32) string {
	if len(h.AudioTraits) == 0 {
		return ""
	}
	k := hintsKey{n: min(len(h.AudioTraits), len(hintsKey{}.t)), small: size < 180}
	copy(k.t[:], h.AudioTraits)
	return a.texts.hints.of(k, func(k hintsKey) string {
		size := float32(180)
		if k.small {
			size = 0
		}
		return shortHints(k.t[:k.n], size)
	})
}

// songLength is a song's length, "" where it is not known (ms 0), made
// once for each length.
func (a *App) songLength(ms int) string {
	if ms <= 0 {
		return ""
	}
	return a.texts.length.of(ms, func(ms int) string { return format.Duration(time.Duration(ms) * time.Millisecond) })
}

type trackSubKey struct {
	codec                string
	depth, rate, bitrate int
	status               domain.ItemStatus
	attempt, attempts    int
	size                 int64
	message              string
	err                  string
}

// trackSubText is trackSub, made once for what it says. An active WaitNotice
// ticks live elapsed seconds, so it formats directly without churning the
// static subtitle cache.
func (a *App) trackSubText(it *domain.JobItem) string {
	if n := itemWaitActive(it); n != nil {
		return locales.WaitReasonText(n.Code, itemWaitSeconds(n, a.uiCtx().Now()))
	}
	k := trackSubKey{codec: it.Codec, depth: it.BitDepth, rate: it.SampleRate, bitrate: it.Bitrate, status: it.Status,
		attempt: it.Attempt, attempts: it.MaxAttempts, size: it.FileSize, message: it.StatusMessage, err: it.Error}
	return a.texts.trackSub.of(k, func(k trackSubKey) string {
		return trackSub(&domain.JobItem{Codec: k.codec, BitDepth: k.depth, SampleRate: k.rate, Bitrate: k.bitrate, Status: k.status,
			Attempt: k.attempt, MaxAttempts: k.attempts, FileSize: k.size, StatusMessage: k.message, Error: k.err})
	})
}

// moreActionsLabel caches the "More actions" row button label per locale so
// rendering a list of rows does not format it on every row every frame.
func (a *App) moreActionsLabel() string {
	if a.texts.moreActions == "" {
		a.texts.moreActions = locales.ActionMoreActions()
	}
	return a.texts.moreActions
}
