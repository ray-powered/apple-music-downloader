package ui

import (
	"context"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SyngUp/amcore-hiro-go/ampapi"
	"github.com/SyngUp/amcore-hiro-go/player"
	"github.com/SyngUp/amcore-hiro-go/queue"
	"github.com/SyngUp/amcore-hiro-go/subtitles"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/playerstate"
	"amdl/apps/desktop/internal/store"
	spatialui "amdl/apps/desktop/internal/ui/spatial"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
	"amdl/internal/playerrpc"
)

// Playback lives on the UI thread. Player ticks update only the transport;
// track lists subscribe to the selected song and play/pause, not position.
type Playback struct {
	Available  *ui.Signal[bool]
	Inspecting *ui.Signal[bool]
	Details    *ui.Signal[*playerstate.Details]
	Inspect    func(string)
	Configure  func(playerstate.AudioPreferences)
	State      *ui.Signal[listening.Status]
	// status carries the discrete transport state used by player chrome. State
	// remains public and includes the decoder's high-frequency position ticks.
	status       *ui.Signal[listening.Status]
	spatialCache spatialStageCache
	spatialui.GlassState
	Lines                             *ui.Signal[[]listening.Line]
	current                           *ui.Signal[listening.Track]
	playing, expanded, present        *ui.Signal[bool]
	pane                              *ui.Signal[playerPane]
	paneChosen                        *ui.Signal[bool]
	lastDeckPane                      playerPane
	origin                            ui.Element
	origins                           []ui.Element
	videoOrigin                       ui.Element
	beforeMute                        float64
	preferredStream                   playerstate.StreamSwitch
	order                             *ui.Signal[[]listening.Track]
	original                          []listening.Track
	slots                             []int
	cancelPlayRead                    context.CancelFunc
	resumePage                        func()
	PreparePage                       func() (float64, error)
	Play                              func([]listening.Track, listening.Start)
	SongCredits                       func(context.Context, listening.Track) listening.Track
	SongMotion                        func(ctx context.Context, storefront, songID string) string
	TrackStreams                      func(ctx context.Context, t listening.Track) ([]playerstate.TrackStream, error)
	SwitchStream                      func(playerstate.StreamSwitch)
	SwitchingStream                   *ui.Signal[playerstate.StreamSwitch]
	badgeQuality                      *ui.Signal[qualityKey]
	qualityMenu                       *ui.Signal[string]
	lyricSizeRev                      *ui.Signal[uint64]
	subtitleOffsetRev                 *ui.Signal[uint64]
	streamsCache                      map[string][]playerstate.TrackStream
	streamsSig                        *ui.Signal[[]playerstate.TrackStream]
	streamsLoading                    *ui.Signal[bool]
	streamsResolved                   *ui.Signal[string]
	streamsFailed                     *ui.Signal[string]
	streamsSong                       string
	streamsCancel                     context.CancelFunc
	qualityOrder                      qualityOrderDrag
	revealedDownloaded                map[string][]string
	Send                              func(string, float64)
	OnPaneChange                      func(string)
	OnExpand                          func()
	HideOutputDevice                  bool
	HideCache                         bool
	NotchAvailable                    bool
	RemoteSource                      *ui.Signal[bool]
	slowConnection                    *ui.Signal[bool]
	Video                             *ui.Signal[*ui.VideoPlayer]
	NextVideo                         *ui.Signal[*ui.VideoPlayer]
	VideoSwitching, VideoSwitchFailed *ui.Signal[bool]
	VideoErrorDetail                  *ui.Signal[string]
	VideoSwitchError                  *ui.Signal[string]
	VideoFloating                     *ui.Signal[bool]
	qualityOpen                       *ui.Signal[bool]
	onMiniSeekPress                   func()
	ToggleVideoWindow                 func()
	VideoQuality                      *ui.Signal[string]
	VideoFallbackReason               *ui.Signal[string]
	VideoQualities                    *ui.Signal[[]string]
	VideoStreamID                     *ui.Signal[string]
	VideoStreams                      *ui.Signal[[]playerrpc.VideoStreamOption]
	VideoAudioGroup                   *ui.Signal[string]
	VideoAudioTracks                  *ui.Signal[[]playerrpc.VideoAudioOption]
	VideoSubtitles                    *ui.Signal[[]playerrpc.VideoSubtitleOption]
	VideoSubtitleID                   *ui.Signal[string]
	VideoSubtitleCues                 *ui.Signal[[]subtitles.Cue]
	VideoChoicesLoading               *ui.Signal[bool]
	LoadVideoChoices                  func()
	SwitchVideoQuality                func(string)
	SwitchVideoAudio                  func(string)
	SelectVideoSubtitle               func(string)
	Fullscreen                        *ui.Signal[bool]
	ToggleFullscreen                  func()
}

const (
	slowOpenDelay     = 4 * time.Second
	slowRebufferDelay = 2500 * time.Millisecond
)

func NewPlayback() *Playback {
	return &Playback{
		Available:  ui.NewSignal(false),
		Inspecting: ui.NewSignal(false), Details: ui.NewSignal[*playerstate.Details](nil),
		State:  ui.NewSignalFunc(listening.Status{}, equalPlaybackState),
		status: ui.NewSignalFunc(listening.Status{}, equalPlaybackStatus), current: ui.NewSignalFunc(listening.Track{}, listening.Track.Equal),
		playing: ui.NewSignal(false), expanded: ui.NewSignal(false), present: ui.NewSignal(false), pane: ui.NewSignal(lyricsPane), paneChosen: ui.NewSignal(false), lastDeckPane: lyricsPane,
		Lines: ui.NewSignalFunc([]listening.Line(nil), nil), order: ui.NewSignalFunc([]listening.Track(nil), func(a, b []listening.Track) bool {
			return slices.EqualFunc(a, b, listening.Track.Equal)
		}),
		RemoteSource: ui.NewSignal(false), slowConnection: ui.NewSignal(false), SwitchingStream: ui.NewSignal(playerstate.StreamSwitch{}),
		badgeQuality: ui.NewSignal(qualityKey{}), qualityMenu: ui.NewSignal(""), lyricSizeRev: ui.NewSignal(uint64(0)), subtitleOffsetRev: ui.NewSignal(uint64(0)),
		streamsCache:        map[string][]playerstate.TrackStream{},
		streamsSig:          ui.NewSignalFunc([]playerstate.TrackStream(nil), nil),
		streamsLoading:      ui.NewSignal(false),
		streamsResolved:     ui.NewSignal(""),
		streamsFailed:       ui.NewSignal(""),
		Video:               ui.NewSignalFunc[*ui.VideoPlayer](nil, nil),
		NextVideo:           ui.NewSignal[*ui.VideoPlayer](nil),
		VideoSwitching:      ui.NewSignal(false),
		VideoSwitchFailed:   ui.NewSignal(false),
		VideoErrorDetail:    ui.NewSignal(""),
		VideoSwitchError:    ui.NewSignal(""),
		VideoFloating:       ui.NewSignal(false),
		qualityOpen:         ui.NewSignal(false),
		VideoQuality:        ui.NewSignal(""),
		VideoFallbackReason: ui.NewSignal(""),
		VideoQualities:      ui.NewSignalFunc([]string(nil), slices.Equal),
		VideoStreamID:       ui.NewSignal(""),
		VideoStreams:        ui.NewSignalFunc([]playerrpc.VideoStreamOption(nil), slices.Equal),
		VideoAudioGroup:     ui.NewSignal(""),
		VideoAudioTracks:    ui.NewSignalFunc([]playerrpc.VideoAudioOption(nil), slices.Equal),
		VideoSubtitles:      ui.NewSignalFunc([]playerrpc.VideoSubtitleOption(nil), slices.Equal),
		VideoSubtitleID:     ui.NewSignal(""),
		VideoSubtitleCues:   ui.NewSignalFunc([]subtitles.Cue(nil), nil),
		VideoChoicesLoading: ui.NewSignal(false),
		Fullscreen:          ui.NewSignal(false),
	}
}

func equalPlaybackStatus(a, b listening.Status) bool {
	return a.SelectionID == b.SelectionID && a.ID == b.ID && a.Index == b.Index &&
		a.Playing == b.Playing && a.Loading == b.Loading && a.Ended == b.Ended &&
		a.Duration == b.Duration && a.Volume == b.Volume && a.Shuffle == b.Shuffle && a.Repeat == b.Repeat &&
		a.Failure == b.Failure && a.SwitchID == b.SwitchID && a.Switching == b.Switching &&
		a.SwitchFailure == b.SwitchFailure && a.Local == b.Local && a.Codec == b.Codec &&
		a.Signal == b.Signal && a.DeviceUnavailable == b.DeviceUnavailable && a.PrefetchID == b.PrefetchID &&
		a.Spatial == b.Spatial && a.Spectrum == b.Spectrum && a.SeekTarget == b.SeekTarget && a.Activity == b.Activity &&
		a.Details == b.Details && slices.Equal(a.Order, b.Order)
}

func equalPlaybackState(a, b listening.Status) bool {
	return equalPlaybackStatus(a, b) &&
		a.Position == b.Position &&
		a.Buffered == b.Buffered &&
		a.Starved == b.Starved &&
		a.FailureDetail == b.FailureDetail
}

func (p *Playback) setState(st listening.Status) {
	p.State.Set(st)
	p.status.Set(st)
}

func (p *Playback) Enabled() bool { return p.Available.Get() }

func (p *Playback) CanPlayVideo() bool { return p.Available.Get() }

func (p *Playback) mainVideo() *ui.VideoPlayer {
	if p.VideoFloating.Get() {
		return nil
	}
	return p.Video.Get()
}

// Playing includes the pending transport intent during a track change.
func (p *Playback) Playing() bool { return p.playing.Get() }

func (p *Playback) Current() listening.Track { return p.current.Get() }

// BeforeMute returns the last non-zero volume remembered before muting.
func (p *Playback) BeforeMute() float64 { return p.beforeMute }

func (p *Playback) ClearSwitchingStream() {
	p.SwitchingStream.Set(playerstate.StreamSwitch{})
}

// Expand opens the fullscreen Now Playing overlay.
func (p *Playback) Expand() {
	if p != nil && p.expanded != nil {
		p.expanded.Set(true)
	}
}

func (p *Playback) Begin(q []listening.Track, start listening.Start) {
	p.cancelPage()
	p.original = q
	p.slots = nil
	p.preferredStream = start.PreferredStream
	display := q
	index := start.Index
	if listening.ValidOrder(start.Order, len(q)) {
		p.slots = slices.Clone(start.Order)
		if start.Shuffle {
			display = shuffledTracks(q, p.slots)
		}
		if idx := slices.Index(p.slots, start.Index); idx >= 0 {
			index = idx
		}
	}
	p.order.Set(display)
	if display[index].ID != p.State.Peek().ID {
		p.Lines.Set(nil)
	}
	p.playing.Set(true)
	p.clearSlowConnection()
	var dur, pos time.Duration
	if start.Position > 0 {
		pos = start.Position
		dur = display[index].Duration
		if dur > 0 && pos > dur {
			pos = dur
		}
	}
	p.applyStatus(listening.Status{
		ID: display[index].ID, Index: index, Loading: true,
		Position: pos, Duration: dur,
		Volume: start.Volume, Shuffle: start.Shuffle, Repeat: start.Repeat,
	})
}

func paneName(pane playerPane) string {
	switch pane {
	case queuePane:
		return "queue"
	case closedPane:
		return "closed"
	default:
		return "lyrics"
	}
}

func parsePaneName(name string) (playerPane, bool) {
	switch name {
	case "lyrics":
		return lyricsPane, true
	case "queue":
		return queuePane, true
	case "closed":
		return closedPane, true
	default:
		return lyricsPane, false
	}
}

// Restore loads a persisted player snapshot in a paused, dormant state without
// opening an audio session or performing network I/O. It reports whether a
// playable queue was restored.
func (p *Playback) Restore(snap listening.Snapshot) bool {
	p.cancelPage()
	if snap.BeforeMute > 0 {
		p.beforeMute = snap.BeforeMute
	}
	if pane, ok := parsePaneName(snap.Pane); ok {
		p.pane.Set(pane)
		if pane != spatialPane {
			p.lastDeckPane = pane
		}
	}
	tracks, order, _, st, ok := snap.Normalized()
	if !ok {
		return false
	}
	p.original = tracks
	p.slots = order
	p.preferredStream = snap.PreferredStream
	display := tracks
	if st.Shuffle {
		display = shuffledTracks(tracks, order)
	}
	p.order.Set(display)
	p.Lines.Set(nil)
	p.ClearSwitchingStream()
	p.playing.Set(false)
	p.clearSlowConnection()
	p.applyStatus(st)
	return true
}

// Snapshot captures the current live or dormant playback state for persistence.
func (p *Playback) Snapshot(volume float64) listening.Snapshot {
	st := p.State.Peek()
	st.Volume = volume
	snap := listening.BuildSnapshot(p.original, p.slots, st.Index, st, p.beforeMute, paneName(p.pane.Peek()))
	if playerstate.IsKnownStreamSlot(p.preferredStream.Slot) {
		snap.PreferredStream = p.preferredStream
	}
	return snap
}

// RememberStream makes an in-player rendition choice explicit for the active
// queue occurrence. It is intentionally separate from AudioPreferences:
// settings define the default for untouched tracks, while a manual choice
// wins for this track on repeat and after queue restoration.
func (p *Playback) RememberStream(target playerstate.StreamSwitch) bool {
	if !playerstate.IsKnownStreamSlot(target.Slot) {
		return false
	}
	st := p.State.Peek()
	if st.ID == "" || st.Index < 0 || st.Index >= len(p.order.Peek()) {
		return false
	}
	occ := st.Index
	if st.Shuffle && listening.ValidOrder(p.slots, len(p.original)) {
		occ = p.slots[st.Index]
	}
	if occ < 0 || occ >= len(p.original) || p.original[occ].ID != st.ID {
		return false
	}
	p.original[occ].StreamOverride = target
	p.preferredStream = target
	display := slices.Clone(p.order.Peek())
	display[st.Index].StreamOverride = target
	p.order.Set(display)
	return true
}

func streamOverridesForTracks(tracks []listening.Track) map[int]playerstate.StreamSwitch {
	var overrides map[int]playerstate.StreamSwitch
	for i, track := range tracks {
		if !playerstate.IsKnownStreamSlot(track.StreamOverride.Slot) {
			continue
		}
		if overrides == nil {
			overrides = make(map[int]playerstate.StreamSwitch)
		}
		overrides[i] = track.StreamOverride
	}
	return overrides
}

func (p *Playback) StreamOverrides() map[int]playerstate.StreamSwitch {
	return streamOverridesForTracks(p.original)
}

func (p *Playback) PreferredStream() playerstate.StreamSwitch {
	return p.preferredStream
}

// DormantStart builds the queue and Start parameters needed to materialize a
// live playback session from a restored dormant or failed queue at displayIndex
// and pos.
func (p *Playback) DormantStart(displayIndex int, pos time.Duration) ([]listening.Track, listening.Start, bool) {
	q := p.original
	if displayIndex < 0 || displayIndex >= len(q) {
		return nil, listening.Start{}, false
	}
	st := p.State.Peek()
	hasShuffleOrder := st.Shuffle && listening.ValidOrder(p.slots, len(q))
	occ := displayIndex
	if hasShuffleOrder {
		occ = p.slots[displayIndex]
	}
	t := q[occ]
	start := listening.Start{
		Index:           occ,
		Shuffle:         st.Shuffle,
		Repeat:          st.Repeat,
		StreamOverrides: p.StreamOverrides(),
		PreferredStream: p.preferredStream,
		Position:        max(0, pos),
		Origin:          t.Origin,
		Account:         t.Account,
		Storefront:      t.Storefront,
	}
	if hasShuffleOrder {
		start.Order = slices.Clone(p.slots)
	}
	return slices.Clone(q), start, true
}

// DormantStep plans a manual Next (+1) or Previous (-1) on a dormant queue.
func (p *Playback) DormantStep(delta int) int {
	st := p.State.Peek()
	q := p.order.Peek()
	if len(q) == 0 {
		return -1
	}
	plan := queue.Order{Order: p.slots, Shuffle: st.Shuffle, Repeat: st.Repeat}
	if !listening.ValidOrder(plan.Order, len(q)) {
		plan.Reorder(len(q), st.Index, false)
	}
	return plan.Step(st.Index, delta)
}

// DormantSeek updates the saved position on a paused dormant track.
func (p *Playback) DormantSeek(seconds float64) bool {
	st := p.State.Peek()
	if st.ID == "" || st.Duration <= 0 {
		return false
	}
	pos := time.Duration(seconds * float64(time.Second))
	if pos < 0 {
		pos = 0
	} else if pos > st.Duration {
		pos = st.Duration
	}
	st.Position = pos
	st.Ended = false
	p.setState(st)
	return true
}

// DormantShuffle toggles shuffle on a dormant queue while keeping the active
// track occurrence selected.
func (p *Playback) DormantShuffle(on bool) bool {
	n := len(p.original)
	if n == 0 {
		return false
	}
	st := p.State.Peek()
	occ := st.Index
	if listening.ValidOrder(p.slots, n) && st.Index >= 0 && st.Index < n {
		occ = p.slots[st.Index]
	}
	if occ < 0 || occ >= n {
		occ = 0
	}
	plan := queue.Order{Repeat: st.Repeat}
	plan.Reorder(n, occ, on)
	p.slots = plan.Order
	display := p.original
	if on {
		display = shuffledTracks(p.original, p.slots)
	}
	p.order.Set(display)
	st.Shuffle = on
	st.Index = plan.IndexOf(occ)
	if st.Index < 0 {
		st.Index = 0
	}
	p.applyStatus(st)
	return true
}

// DormantRepeat updates the repeat mode on a dormant queue.
func (p *Playback) DormantRepeat(mode int) bool {
	st := p.State.Peek()
	if st.ID == "" {
		return false
	}
	st.Repeat = ((mode % 3) + 3) % 3
	p.setState(st)
	return true
}

// DormantVolume updates the displayed volume when no live session is active.
func (p *Playback) DormantVolume(volume float64) {
	st := p.State.Peek()
	if st.ID == "" && !st.Loading {
		return
	}
	st.Volume = volume
	p.setState(st)
}

// PreviewSelection runs only after the host accepts a jump. Use the SDK's
// display order, including repeated occurrences and repeat-all boundaries.
func (p *Playback) PreviewSelection(cmd listening.Command) {
	st := p.State.Peek()
	q := p.order.Peek()
	i := int(cmd.Value)
	if cmd.Action != "playAt" {
		plan := queue.Order{Order: p.slots, Repeat: st.Repeat}
		if len(plan.Order) != len(q) {
			plan.Reorder(len(q), st.Index, false)
		}
		delta := 1
		if cmd.Action == "previous" {
			delta = -1
		}
		i = plan.Step(st.Index, delta)
	}
	if i < 0 || i >= len(q) {
		// Previous on the first track seeks rather than changing songs.
		st.SelectionID = cmd.SelectionID
		p.setState(st)
		return
	}
	p.playing.Set(true)
	p.ClearSwitchingStream()
	p.clearSlowConnection()
	p.applyStatus(listening.Status{SelectionID: cmd.SelectionID, ID: q[i].ID, Index: i, Loading: true,
		Volume: st.Volume, Shuffle: st.Shuffle, Repeat: st.Repeat})
}

func (p *Playback) Update(st listening.Status) {
	if st.Details != nil {
		p.Details.Set(st.Details)
		p.Inspecting.Set(false)
		st.Details = nil
	}
	if st.Order != nil {
		p.slots = st.Order
		q := p.original
		if st.Shuffle {
			q = shuffledTracks(q, st.Order)
		}
		p.order.Set(q)
	}
	// A queued tick can carry a one-shot order or inspection result, but
	// must not paint an earlier selection over a second, faster click.
	if st.SelectionID >= p.State.Peek().SelectionID {
		p.applyStatus(st)
	}
}

func (p *Playback) applyStatus(st listening.Status) {
	prev := p.State.Peek()
	if st.ID != prev.ID {
		p.Lines.Set(nil)
	}
	// A loading decoder reports Playing=false even when it will start
	// automatically. Preserve Pause/Resume until this selection is ready.
	if st.Loading && st.Failure == "" {
		if !prev.Loading || prev.ID != st.ID || (st.Order == nil && prev.Index != st.Index) {
			p.playing.Set(true)
		}
	} else {
		p.playing.Set(st.Playing && st.Failure == "")
	}
	st.Order = nil
	var track listening.Track
	if q := p.order.Peek(); st.Index >= 0 && st.Index < len(q) && q[st.Index].ID == st.ID {
		track = q[st.Index]
	}
	if st.Duration <= 0 && st.Failure == "" && track.Duration > 0 {
		st.Duration = track.Duration
	}
	p.current.Set(track)
	// The decoder may report a new song before its signal path. Hold only
	// the badge across that gap; stream selection must use the live status.
	if st.Codec != "" || st.ID == "" || st.Failure != "" {
		p.badgeQuality.Set(qualityKey{st.Codec, st.Signal.BitDepth, st.Signal.SampleRate, st.Signal.Bitrate})
	}
	// Reset overlay presentation whenever playback becomes inactive so a
	// subsequent Begin starts in the mini player instead of snapping fullscreen.
	if track.ID == "" && !st.Loading {
		p.expanded.Set(false)
		p.present.Set(false)
		p.clearSlowConnection()
	}
	p.setState(st)
}

// Keep each occurrence's source row and credits across shuffle, including
// playlists with several copies of the same song.
func shuffledTracks(original []listening.Track, order []int) []listening.Track {
	if len(order) != len(original) {
		return original
	}
	q := make([]listening.Track, len(order))
	for i, slot := range order {
		if slot < 0 || slot >= len(original) {
			return original
		}
		q[i] = original[slot]
	}
	return q
}

func (p *Playback) Clear() {
	p.cancelPage()
	p.original = nil
	p.slots = nil
	p.preferredStream = playerstate.StreamSwitch{}
	p.order.Set(nil)
	p.expanded.Set(false)
	p.pane.Set(lyricsPane)
	p.paneChosen.Set(false)
	p.lastDeckPane = lyricsPane
	p.ClearSwitchingStream()
	if p.streamsCancel != nil {
		p.streamsCancel()
		p.streamsCancel = nil
	}
	p.streamsSong = ""
	clear(p.streamsCache)
	p.streamsSig.Set(nil)
	p.streamsLoading.Set(false)
	p.streamsResolved.Set("")
	p.streamsFailed.Set("")
	p.clearSlowConnection()
	p.Video.Set(nil)
	p.NextVideo.Set(nil)
	p.VideoSwitching.Set(false)
	p.VideoSwitchFailed.Set(false)
	p.VideoQuality.Set("")
	p.VideoFallbackReason.Set("")
	p.VideoQualities.Set(nil)
	p.VideoStreamID.Set("")
	p.VideoStreams.Set(nil)
	p.VideoAudioGroup.Set("")
	p.VideoAudioTracks.Set(nil)
	p.VideoSubtitles.Set(nil)
	p.VideoSubtitleID.Set("")
	p.VideoSubtitleCues.Set(nil)
	p.VideoChoicesLoading.Set(false)
	p.applyStatus(listening.Status{})
}

func (p *Playback) slow() bool {
	return p != nil && p.slowConnection != nil && p.slowConnection.Get() && !p.failed()
}

func (p *Playback) clearSlowConnection() {
	if p != nil && p.slowConnection != nil && p.slowConnection.Peek() {
		p.slowConnection.Set(false)
	}
}

// watchSlowPlayback arms a UI-thread timer while an online track remains in
// initial loading or mid-playback buffering, clearing it immediately once
// playback resumes, fails, switches tracks, or unmounts.
func (a *App) watchSlowPlayback() {
	p := a.Player
	if p == nil || p.slowConnection == nil {
		return
	}
	c := ui.Current()
	type slowKey struct {
		id       string
		index    int
		loading  bool
		rebuffer bool
		local    bool
		failed   bool
		intent   bool
	}
	read := func() slowKey {
		st := p.status.Get()
		return slowKey{
			id:       st.ID,
			index:    st.Index,
			loading:  st.Loading,
			rebuffer: st.Loading && st.Playing,
			local:    st.Local,
			failed:   st.Failure != "",
			intent:   p.playing.Get(),
		}
	}
	var cancel func()
	var gen uint64
	stop := func() {
		gen++
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	apply := func(k slowKey, trackChanged bool) {
		want := k.loading && !k.local && !k.failed && k.intent
		if !want {
			stop()
			p.clearSlowConnection()
			return
		}
		if trackChanged {
			stop()
			p.clearSlowConnection()
		} else if p.slowConnection.Peek() {
			return
		}
		stop()
		delay := slowOpenDelay
		if k.rebuffer {
			delay = slowRebufferDelay
		}
		myGen := gen
		cancel = c.After(delay, func() {
			if gen == myGen {
				cancel = nil
				p.slowConnection.Set(true)
			}
		})
	}
	ui.Watch(read, func(next, prev slowKey) {
		apply(next, next.id != prev.id || next.index != prev.index)
	})
	if cur := ui.Untrack(read); cur.loading && !cur.local && !cur.failed && cur.intent && !p.slowConnection.Peek() {
		apply(cur, false)
	}
	ui.OnCleanup(func() {
		stop()
		p.clearSlowConnection()
	})
}

func (p *Playback) HasNext() bool {
	st := p.status.Get()
	return st.ID != "" && (st.Repeat == 2 || st.Index+1 < len(p.order.Get()))
}

func (p *Playback) Previous() {
	p.Send("previous", 0)
}

func (p *Playback) play(q []listening.Track, index int) {
	p.playSynced(q, index, player.SyncAnchor{})
}

func (p *Playback) playSynced(q []listening.Track, index int, anchor player.SyncAnchor) {
	if index >= 0 && index < len(q) {
		st := p.State.Peek()
		start := listening.Start{
			Index: index, Shuffle: st.Shuffle, Repeat: st.Repeat,
			Origin: q[index].Origin, Account: q[index].Account, Storefront: q[index].Storefront,
		}
		if anchor.IsLive() || anchor.Offset > 0 {
			start.Position = anchor.PositionAt(time.Now())
			start.SyncAnchor = anchor
		}
		p.Play(q, start)
	}
}

// Play All starts in display order, even after shuffling or looping one
// song in a different queue. Repeat All still applies to the new list.
func (p *Playback) playAll(q []listening.Track, index int) {
	if index >= 0 && index < len(q) {
		start := listening.Start{
			Index: index, Origin: q[index].Origin,
			Account: q[index].Account, Storefront: q[index].Storefront,
		}
		if p.State.Peek().Repeat == 2 {
			start.Repeat = 2
		}
		p.Play(q, start)
	}
}

func (p *Playback) playFrom(i int) {
	if q := p.order.Peek(); i >= 0 && i < len(q) {
		switch p.State.Peek().Failure {
		case "account", "session":
			// A closed session or stale account binding cannot accept playAt.
			if p.Play == nil {
				return
			}
			if orig, start, ok := p.DormantStart(i, 0); ok {
				p.Play(orig, start)
			}
		default:
			p.Send("playAt", float64(i))
		}
	}
}

func (p *Playback) Resume() {
	if p.resumePage != nil {
		if !p.playing.Peek() {
			p.resumePage()
		}
		return
	}
	st := p.State.Peek()
	if st.Failure != "" {
		p.playFrom(st.Index)
	} else {
		if st.Loading {
			p.playing.Set(true)
		}
		p.Send("resume", 0)
	}
}

func (p *Playback) Pause() {
	if p.resumePage != nil {
		p.cancelRead()
		p.playing.Set(false)
		return
	}
	if p.State.Peek().Loading {
		p.playing.Set(false)
	}
	p.Send("pause", 0)
}

func (p *Playback) toggle() {
	if p.playing.Peek() {
		p.Pause()
	} else {
		p.Resume()
	}
}

func onValue(on bool) float64 {
	if on {
		return 1
	}
	return 0
}

func jobItemRightsRestricted(it *domain.JobItem) bool {
	return it != nil && it.Status == domain.ItemUnavailable &&
		(store.IsRightsUnavailable(it.StatusMessage) || store.IsRightsUnavailable(it.Error))
}

func albumTrackRightsRestricted(t client.AlbumTrack, it *domain.JobItem) bool {
	if jobItemRightsRestricted(it) {
		return true
	}
	return t.State == domain.AudioUnavailable && t.DurationMS <= 0
}

func (a *App) detailItemsByAdamID() map[string]*domain.JobItem {
	j := a.Store.Detail()
	if j == nil {
		return nil
	}
	items := a.Store.JobItems(j.ID)
	if len(items) == 0 {
		return nil
	}
	byID := make(map[string]*domain.JobItem, len(items))
	for i := range items {
		if aid := items[i].AdamID; aid != "" {
			if _, exists := byID[aid]; !exists {
				byID[aid] = &items[i]
			}
		}
	}
	return byID
}

func isPlayableSongID(id string) bool {
	return ampapi.IsCatalogID(id) || ampapi.IsLibrarySongID(id)
}

func isPlayableAlbumTrack(t client.AlbumTrack) bool {
	if ampapi.IsCatalogID(t.ID) {
		return true
	}
	return ampapi.IsLibrarySongID(t.ID) && t.URL != ""
}

// The primary queue is the track list on screen. A job can be visible
// while catalog metadata loads and may contain only part of the album.
func (a *App) firstPlayable() (index int, item string) {
	p := a.Player
	page := &a.Store.Search.Album
	if page.ID != "" && page.Status == store.SearchReady {
		byAdam := a.detailItemsByAdamID()
		for i, t := range page.Album.Tracks {
			isVideo := t.Kind == "music-video"
			if (!isVideo && !p.Enabled()) || (isVideo && !p.CanPlayVideo()) {
				continue
			}
			if isPlayableAlbumTrack(t) && !albumTrackRightsRestricted(t, byAdam[t.ID]) {
				return i, ""
			}
		}
	} else if job := a.Store.Detail(); job != nil {
		items := a.Store.JobItems(job.ID)
		for i := range items {
			isVideo := items[i].Kind == "music-video"
			if (!isVideo && !p.Enabled()) || (isVideo && !p.CanPlayVideo()) {
				continue
			}
			if isPlayableSongID(items[i].AdamID) && !jobItemRightsRestricted(&items[i]) {
				return -1, items[i].ID
			}
		}
	}
	return -1, ""
}

// collectionPlayableLoading reports whether the current album/playlist/job page
// is still loading tracks so the Play all button stays anchored beside Download
// and Copy Link from frame 0 instead of popping in late and shifting buttons.
func (a *App) collectionPlayableLoading() bool {
	if a.Player == nil || !a.Player.Enabled() {
		return false
	}
	if page := &a.Store.Search.Album; page.ID != "" {
		return page.Status == store.SearchLoading
	}
	if j := a.Store.Detail(); j != nil && !j.IsMusicVideo() && j.TotalItems > 0 && len(a.Store.JobItems(j.ID)) == 0 {
		return true
	}
	return false
}

func (a *App) playerCollection(live bool) {
	if a.Player == nil {
		return
	}
	isStandaloneMV := func() (*store.Job, bool) {
		if a.Store.Search.Album.ID != "" {
			return nil, false
		}
		j := a.Store.Detail()
		if !j.IsMusicVideo() {
			return nil, false
		}
		vidID := j.ResourceID
		if vidID == "" {
			if it := videoItem(j); it != nil {
				vidID = it.AdamID
			}
		}
		if !ampapi.IsCatalogID(vidID) {
			return nil, false
		}
		return j, true
	}
	ui.Show(func() bool {
		if !a.Player.Enabled() && !a.Player.CanPlayVideo() {
			return false
		}
		_ = a.sig.revAlbum.Get()
		_ = a.sig.revJobStatus.Get()
		_ = a.sig.revRecords.Get()
		if _, ok := isStandaloneMV(); ok {
			return a.Player.CanPlayVideo()
		}
		index, id := a.firstPlayable()
		return index >= 0 || id != "" || a.collectionPlayableLoading()
	}, func() {
		label := locales.PlayerPlayAll()
		if _, ok := isStandaloneMV(); ok {
			label = locales.PlayerPlay()
		}
		button(buttonOnArt, label, icPlayerPlay).Key("play-all").OnClick(func() {
			if !live || (!a.Player.Enabled() && !a.Player.CanPlayVideo()) {
				return
			}
			if j, ok := isStandaloneMV(); ok {
				a.playVideoJob(j)
				return
			}
			if index, item := a.firstPlayable(); index >= 0 {
				q, idx := a.albumQueue(index)
				a.Player.playAll(q, idx)
				if idx >= 0 && idx < len(q) && q[idx].IsVideo {
					a.Player.expanded.Set(true)
				}
			} else if item != "" {
				q, idx := a.jobQueue(item)
				a.Player.playAll(q, idx)
				if idx >= 0 && idx < len(q) && q[idx].IsVideo {
					a.Player.expanded.Set(true)
				}
			}
		})
	})
}

func (a *App) playAlbum(index int) {
	q, idx := a.albumQueue(index)
	a.Player.play(q, idx)
	if idx >= 0 && idx < len(q) && q[idx].IsVideo {
		a.Player.expanded.Set(true)
	}
}

func (a *App) playJob(item string) {
	q, idx := a.jobQueue(item)
	a.Player.play(q, idx)
	if idx >= 0 && idx < len(q) && q[idx].IsVideo {
		a.Player.expanded.Set(true)
	}
}

func albumPageOrigin(page *store.AlbumPage) listening.Origin {
	if page == nil {
		return listening.Origin{}
	}
	if page.Kind() == domain.ResourcePlaylist {
		if page.From.Playlist != "" {
			catalogID := ""
			if page.ID != "" && page.ID != page.From.Playlist {
				catalogID = page.ID
			}
			return listening.Origin{
				Kind:      listening.OriginPlaylist,
				ID:        page.From.Playlist,
				CatalogID: catalogID,
				Version:   page.From.Version,
			}
		}
		if id := uikit.FirstNonEmptyStr(page.Album.ID, page.ID); id != "" {
			return listening.Origin{Kind: listening.OriginPlaylist, ID: id}
		}
		return listening.Origin{}
	}
	if id := uikit.FirstNonEmptyStr(page.Album.ID, page.ID); id != "" {
		return listening.Origin{Kind: listening.OriginAlbum, ID: id}
	}
	return listening.Origin{}
}

func jobOrigin(j *store.Job) listening.Origin {
	if j == nil || j.Type == "song" {
		return listening.Origin{}
	}
	switch j.ResourceKind {
	case domain.ResourceAlbum:
		if j.ResourceID != "" {
			return listening.Origin{Kind: listening.OriginAlbum, ID: j.ResourceID}
		}
	case domain.ResourcePlaylist:
		if j.ResourceID != "" {
			return listening.Origin{Kind: listening.OriginPlaylist, ID: j.ResourceID}
		}
	}
	switch j.Type {
	case "station":
		if u, err := ampapi.ParseURL(j.Input, "album"); err == nil && u.Type == ampapi.TypeStation && u.ID != "" {
			return listening.Origin{Kind: listening.OriginStation, ID: u.ID}
		}
	case "artist":
		return listening.Origin{Kind: listening.OriginArtist}
	}
	return listening.Origin{}
}

func (a *App) albumQueue(index int) ([]listening.Track, int) {
	return a.pageQueue(&a.Store.Search.Album, index, a.detailItemsByAdamID())
}

func (a *App) pageQueue(page *store.AlbumPage, index int, byAdam map[string]*domain.JobItem) ([]listening.Track, int) {
	tracks := page.Album.Tracks
	if index < 0 || index >= len(tracks) {
		return nil, -1
	}
	album := albumOf(page)
	bg := uikit.FirstNonEmptyStr(page.Album.ArtworkBgColor, page.Hit.ArtworkBgColor)
	sf := uikit.FirstNonEmptyStr(page.Album.Storefront, page.Storefront, a.Store.SearchRegion())
	origin := albumPageOrigin(page)
	albumID := uikit.FirstNonEmptyStr(page.Album.ID, page.ID)
	// A playlist's title and curator are not a song's album and artist.
	if page.Kind() == domain.ResourcePlaylist {
		album.title, album.artist, album.motion = "", "", ""
		albumID = ""
	}
	q := make([]listening.Track, 0, len(tracks))
	start := -1
	for i, t := range tracks {
		if isPlayableAlbumTrack(t) && !albumTrackRightsRestricted(t, byAdam[t.ID]) {
			if i == index {
				start = len(q)
			}
			art, color := t.ArtworkURL, t.ArtworkBgColor
			if art == "" {
				art, color = album.artwork, bg
			}
			artistID := ""
			var artistCredits []ampapi.ArtistCredit
			if len(t.ArtistCredits) > 0 {
				artistCredits = ampCredits(t.ArtistCredits)
				if len(t.ArtistCredits) == 1 && (t.ArtistName == "" || t.ArtistName == t.ArtistCredits[0].Name) {
					artistID = t.ArtistCredits[0].ID
				}
			} else if albumID != "" && (t.ArtistName == "" || t.ArtistName == page.Album.ArtistName) {
				artistID = uikit.FirstNonEmptyStr(page.Album.ArtistID, page.Hit.ArtistID)
				artistCredits = ampCredits(page.Album.ArtistCredits)
			}
			q = append(q, listening.Track{
				Entry: albumEntry(page.ID, i), ID: t.ID, Title: t.Name, Artist: uikit.FirstNonEmptyStr(t.ArtistName, album.artist),
				Album: uikit.FirstNonEmptyStr(t.AlbumName, album.title), Cover: art, Background: color, Motion: album.motion,
				Storefront: uikit.FirstNonEmptyStr(store.LinkStorefront(t.URL), sf), Account: page.From.Account,
				AlbumID: songAlbumID(albumID, t.ID, t.URL), ArtistID: artistID, ArtistCredits: artistCredits,
				Duration: time.Duration(t.DurationMS) * time.Millisecond, Origin: origin, IsVideo: t.Kind == "music-video",
				Atmos: listening.AtmosHintFromTraits(t.AudioTraits),
			})
		}
	}
	return q, start
}

func (a *App) jobQueue(item string) ([]listening.Track, int) {
	j := a.Store.Detail()
	if j == nil {
		return nil, -1
	}
	var q []listening.Track
	var master, albumID string
	if j.ResourceKind == domain.ResourceAlbum {
		master, albumID = j.MotionArtworkURL, j.ResourceID
	}
	origin := jobOrigin(j)
	start := -1
	items := a.Store.JobItems(j.ID)
	for i := range items {
		t := items[i]
		if !isPlayableSongID(t.AdamID) || jobItemRightsRestricted(&items[i]) {
			continue
		}
		if t.ID == item {
			start = len(q)
		}
		art := uikit.FirstNonEmptyStr(t.ArtworkURL, j.ArtworkURL)
		var bg string
		if art == j.ArtworkURL {
			bg = j.ArtworkBgColor
		}
		q = append(q, listening.Track{Entry: t.ID, ID: t.AdamID, Title: t.Title, Artist: t.Artist, Album: t.Album, Cover: art, Background: bg, Motion: master,
			Storefront: uikit.FirstNonEmptyStr(j.Storefront, a.Store.SearchRegion()), AlbumID: albumID, Duration: time.Duration(t.DurationMS) * time.Millisecond, Origin: origin, IsVideo: t.Kind == "music-video"})
	}
	return q, start
}

// Use a song’s album relationship or its own Apple album link. Never
// borrow a playlist ID or follow an album link for a different track.
func songAlbumID(album, song, rawURL string) string {
	if ampapi.IsCatalogID(album) || ampapi.IsLibraryAlbumID(album) {
		return album
	}
	u, err := ampapi.ParseURL(rawURL, "album")
	if err == nil && u.Type == ampapi.TypeAlbum && (ampapi.IsCatalogID(u.ID) || ampapi.IsLibraryAlbumID(u.ID)) && (u.TrackID == "" || u.TrackID == song) {
		return u.ID
	}
	return ""
}

func (a *App) canPlaySong(h client.SearchHit) bool {
	if !a.Player.Enabled() || !isPlayableSongID(h.ID) {
		return false
	}
	_ = a.sig.revRecords.Get()
	r := a.Store.HitRecord(h)
	return r == nil || r.SongState != domain.AudioUnavailable || h.DurationMS > 0
}

func (a *App) playSong(h client.SearchHit, account string) {
	a.playSongSynced(h, account, "", player.SyncAnchor{})
}

// A recognized track can carry a storefront separately from its catalog link.
// Keep the original URL intact for album and library resolution.
func (a *App) songStorefront(h client.SearchHit, account, fallback string) string {
	return uikit.FirstNonEmptyStr(a.Store.PlaybackStorefront(h.URL, account), strings.ToLower(strings.TrimSpace(fallback)), a.Store.SearchRegion())
}

func (a *App) playSongSynced(h client.SearchHit, account, fallback string, anchor player.SyncAnchor) {
	isVideo := h.Type == "music-video"
	t := listening.Track{ID: h.ID, Title: h.Name, Artist: h.ArtistName, ArtistID: h.ArtistID, ArtistCredits: ampCredits(h.ArtistCredits), Album: h.AlbumName,
		Cover: h.ArtworkURL, Background: h.ArtworkBgColor, Account: account,
		Storefront: a.songStorefront(h, account, fallback),
		Duration:   time.Duration(h.DurationMS) * time.Millisecond, IsVideo: isVideo,
		Atmos: listening.AtmosHintFromTraits(h.AudioTraits)}
	t.AlbumID = songAlbumID(h.AlbumID, h.ID, h.URL)
	a.Player.playSynced([]listening.Track{t}, 0, anchor)
	if isVideo {
		a.Player.expanded.Set(true)
	}
}

func (a *App) playerSearch(h client.SearchHit, sleeve func() s.Transform) {
	if a.Player == nil {
		return
	}
	ui.Show(func() bool { return a.canPlaySong(h) }, func() {
		a.playerEntry(h.ID, "", sleeve, func() { a.playSong(h, "") })
	})
}

func albumEntry(page string, index int) string {
	return page + ":" + strconv.Itoa(index)
}

func (a *App) playerNumber(number ui.Element, id string, index int, item string, playable func() bool) {
	a.playerNumberWithKind(number, id, index, item, false, playable)
}

// matchesTrack reports whether the currently playing track corresponds to
// (id, entry). When playback was started without a container occurrence key
// (e.g. single song from Search or Recognize), it matches by catalog track ID
// on the first occurrence; when cur.Entry is set, it matches strictly by Entry
// so duplicate tracks in playlists stay distinct.
func (p *Playback) matchesTrack(id, entry string, firstOccurrence bool) bool {
	if p == nil || id == "" {
		return false
	}
	cur := p.Current()
	if cur.ID != id {
		return false
	}
	if entry == "" {
		return true
	}
	if cur.Entry == "" {
		return firstOccurrence
	}
	return cur.Entry == entry
}

func (a *App) isFirstAlbumTrackOccurrence(trackIdx int, id string) bool {
	tracks := a.Store.Search.Album.Album.Tracks
	if trackIdx <= 0 || trackIdx >= len(tracks) {
		return true
	}
	for i := range trackIdx {
		if tracks[i].ID == id {
			return false
		}
	}
	return true
}

func (a *App) playerNumberWithKind(number ui.Element, id string, index int, item string, isVideo bool, playable func() bool) {
	p := a.Player
	if p == nil || !isPlayableSongID(id) {
		return
	}
	entry := item
	firstOccurrence := true
	play := func() { a.playJob(item) }
	if item == "" {
		entry = albumEntry(a.Store.Search.Album.ID, index)
		firstOccurrence = a.isFirstAlbumTrackOccurrence(index, id)
		play = func() { a.playAlbum(index) }
	}
	canPlay := func() bool {
		ok := p.Enabled()
		if isVideo {
			ok = p.CanPlayVideo()
		}
		return ok && (playable == nil || playable())
	}
	number.Style(s.When(canPlay, s.GroupHover(s.Opacity(0)), s.GroupFocusWithin(s.Opacity(0))),
		s.When(func() bool { return canPlay() && a.isTouch() }, s.Opacity(0)),
		s.When(func() bool { return canPlay() && p.matchesTrack(id, entry, firstOccurrence) }, s.Opacity(0)))
	ui.Show(canPlay, func() { a.playerEntryWithOccurrence(id, entry, firstOccurrence, nil, play) })
}

func (a *App) playerEntry(id, entry string, sleeve func() s.Transform, play func()) {
	a.playerEntryWithOccurrence(id, entry, true, sleeve, play)
}

func (a *App) playerEntryWithOccurrence(id, entry string, firstOccurrence bool, sleeve func() s.Transform, play func()) {
	p := a.Player
	current := func() bool { return p.matchesTrack(id, entry, firstOccurrence) }
	playing := func() bool { return current() && p.playing.Get() }
	b := ui.ButtonBase().Key("play-"+id).Style(s.Position(s.Absolute), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
		s.Opacity(0), s.GroupHover(s.Opacity(1)), s.GroupFocusWithin(s.Opacity(1)),
		s.When(a.isTouch, s.Opacity(.86)), s.When(current, s.Opacity(1)))
	var hovered *ui.Signal[bool]
	iconSize := float32(17)
	if entry != "" {
		hovered = ui.NewSignal(false)
		b.OnHover(hovered.Set)
		// Center the transparent hit box directly over the track-number column
		// so single- and multi-digit indices share the exact same icon axis
		// without drawing a box-inside-box frame on top of the row highlight.
		b.Style(s.Width(trackControl), s.Height(trackControl),
			s.Left(trackPadX+(trackNumber-trackControl)*.5), s.Top(trackPadY+(trackNamesHeight-trackControl)*.5))
		iconSize = 14
	} else {
		const size = songHeight - 2*padTile
		// Search song cards belong to a single-stop roving grid; keep the
		// cover play button clickable without adding extra Tab stops per card.
		b.TabStop(false)
		// The row centers the cover vertically inside its one-DIP border.
		b.Style(s.Left(padTile), s.Top(padTile-1), s.Width(size), s.Height(size), s.Radius(radiusControl))
	}
	label := func() string {
		if playing() {
			return locales.PlayerPause()
		}
		return locales.PlayerPlay()
	}
	b.Label(label).OnClick(func() {
		if current() {
			p.toggle()
		} else {
			play()
		}
	})
	iconColor := func() s.Color {
		if entry == "" {
			return s.RGB(255, 255, 255)
		}
		if current() {
			return adaptiveInk.Accent
		}
		if hovered.Get() {
			return adaptiveInk.Fg
		}
		return adaptiveInk.Muted
	}
	b.Children(func() {
		icon := func() *ui.SVG {
			if playing() {
				return icPlayerPause
			}
			return icPlayerPlay
		}
		// Keep the glyph upright and the hit target fixed while the sleeve tilts.
		follow := func(el ui.Element) {
			if sleeve != nil {
				el.Style(ui.LivePose(func() s.Transform { return s.Transform{X: sleeve().X} }))
			}
		}
		if entry == "" {
			// Shadow the glyph, not the artwork or the exposed vinyl.
			// Desktop uses native hardware Element.Blur(1.65); js/wasm uses a
			// pre-baked Gaussian canvas cache so cover hovers/sleeve tilts never
			// allocate per-icon WebGL2 blur FBOs.
			if runtime.GOOS != "js" {
				shadow := ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Left(0), s.Right(0),
					s.Top(1), s.Bottom(-1), s.Align(s.Center), s.Justify(s.Center))
				shadow.Blur(1.65)
				shadow.Children(func() {
					ui.Icon(icon).Style(s.FontSize(iconSize+2), s.TextColor(s.RGBA(0, 0, 0, 0.85)))
				})
				follow(shadow)
			} else {
				shadow := ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Left(0), s.Right(0),
					s.Top(1), s.Bottom(-1)).Draw(func(paint *ui.Painter, r ui.Rect) {
					p.PaintCoverIconShadow(paint, r, icon(), iconSize+2)
				})
				ui.Effect(func() {
					_ = playing()
					shadow.Repaint()
				})
				follow(shadow)
			}
		}
		follow(ui.Icon(icon).Style(s.FontSize(iconSize), s.TextColor(iconColor)))
	})
}

func (p *Playback) glassState() *spatialui.GlassState {
	if p == nil {
		return nil
	}
	return &p.GlassState
}
