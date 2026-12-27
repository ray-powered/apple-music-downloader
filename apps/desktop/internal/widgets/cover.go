package widgets

import (
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Cover is an album cover. It colors in as its album downloads: Color 0
// shows it in grayscale, 1 in full color.
type Cover struct {
	Image ui.ImageSource
	// ArtTemplate and ArtPx, when paired with HoldArt, make ShowCover / Show
	// retain the artwork entry directly via a per-entry Signal and release it
	// on unmount or key change. When set, Image acts as an optional fallback
	// (e.g. a smaller already-cached image during a flight) until the held
	// Signal resolves.
	ArtTemplate string
	ArtPx       int
	HoldArt     func(template string, px int) (*ui.Signal[ui.ImageSource], func())
	// ArtKey, when set, normalizes (template, px) to a deduplicated (key,
	// bucket) pair so presigned URL signature rotations avoid hold churn and
	// cross-bucket resizes preserve the previous image until the new bucket
	// decodes.
	ArtKey func(template string, px int) (string, int)
	// UpdateArtSource, when set, delivers a rotated template URL for the same
	// ArtKey without churning HoldArt so expired-signature retries pick up the
	// fresh signature immediately.
	UpdateArtSource func(template string, px int)
	// EntityKey, when set, identifies the stable domain item (such as a
	// playlist or album ID) shown by this Cover. If the same entity's artwork
	// URL changes, the previous image stays visible until the replacement
	// decodes, preventing any blank gap. Different entities never inherit each
	// other's artwork.
	EntityKey string
	// Placeholder fills the box until the image arrives: the album's
	// background color, or a neutral one.
	Placeholder s.Color
	Size        float32
	// Wide uses Size as the width of a 16:9 video poster. Queue rows
	// intentionally leave it off to center-crop into their square slot.
	Wide   bool
	Radius float32
	Color  float32
	// Dim darkens a grayscale cover, as a queued or failed job's.
	Dim float32
	// Jump shows Color at once rather than easing to it, for a caller that
	// moves it every frame, as the album page's flight does.
	Jump bool
	// Shadow is how much of a hero cover's large soft shadow it drops: 0
	// none, 1 all of it.
	Shadow float32
	// Border, when set (alpha > 0), draws a 1 DIP hairline outline over the
	// cover's rounded corners without shrinking the inner artwork box.
	Border s.Color
	// Video, when set, plays over the still: the motion cover, which fades
	// in once its first frame is there, and out, still playing, once Video
	// is unset. The still stays underneath as its poster.
	Video *ui.VideoPlayer
	// VideoFadeOut attenuates the motion cover toward the static still
	// underneath (0 shows the video at full opacity; 1 hides it completely),
	// e.g. while a cover flies back to or from a static card.
	VideoFadeOut float32
	// HoldVideo, when set, is called when a VideoPlayer is mounted in the
	// cover and returns a release callback run on unmount (keeping active
	// motion covers alive past idleClose in retained mode).
	HoldVideo func(*ui.VideoPlayer) func()
	// Place, when set, makes the cover a slot of Size in its layout, in
	// which its picture shows where Place puts it, as a flight does the
	// album page's cover (face).
	Place func(slot ui.Element) Placement
}

func (cv Cover) height(width float32) float32 {
	if cv.Wide {
		return width * 9 / 16
	}
	return width
}

// Placement is where a placed cover's picture shows (Cover's Place): X and
// Y DIPs from its slot's top left corner, at Scale of the slot's size and
// with corners of Radius in the final picture. A zero Scale hides the
// picture until the slot has bounds. Effect sees the unscaled slot.
type Placement struct {
	X, Y, Scale, Radius float32
	Effect              ui.ElementEffect
}

// coverSwap is how long the motion cover takes to fade in (or out) over the
// static still underneath: a clean opacity-only transition without blur or scale.
const coverSwap = 450 * time.Millisecond

// coverReveal is how long newly decoded artwork takes to fade in over its
// palette Placeholder color when arriving asynchronously. Covers already
// cached at mount time show immediately at full opacity without flashing.
const coverReveal = 220 * time.Millisecond

var ctxMotionScalers sync.Map // map[*ui.Context]func(ui.Animation) ui.Animation

// BindMotionScaler registers an optional per-context animation speed scaler
// (used by Ctrl+Option+M's global playback speed) and removes it on cleanup.
func BindMotionScaler(c *ui.Context, scale func(ui.Animation) ui.Animation) {
	if c == nil || scale == nil {
		return
	}
	ctxMotionScalers.Store(c, scale)
	ui.OnCleanup(func() {
		ctxMotionScalers.Delete(c)
	})
}

func scaleAnim(c *ui.Context, a ui.Animation) ui.Animation {
	if c == nil {
		return a
	}
	if v, ok := ctxMotionScalers.Load(c); ok {
		if fn, ok := v.(func(ui.Animation) ui.Animation); ok && fn != nil {
			return fn(a)
		}
	}
	return a
}

// Show builds the cover. For static covers (Place == nil), it avoids reactive
// Watch/binding overhead on fixed properties while still supporting reactive
// HoldArt and Video playback.
func (cv Cover) Show() ui.Element {
	if cv.Place != nil {
		return ShowCover(func() Cover { return cv })
	}
	var resolvedImage func() ui.ImageSource
	if cv.ArtTemplate != "" && cv.HoldArt != nil {
		sig, rel := cv.HoldArt(cv.ArtTemplate, cv.ArtPx)
		if rel != nil {
			ui.OnCleanup(rel)
		}
		if sig != nil {
			resolvedImage = func() ui.ImageSource {
				if img := sig.Get(); img != nil {
					return img
				}
				return cv.Image
			}
		}
	}
	return showStaticCover(cv, resolvedImage)
}

// ShowArtwork keeps the style fixed but follows the artwork URL and
// requested resolution as a library item or the display changes. source
// supplies ArtTemplate and ArtPx. HoldArt and ArtKey work as in ShowCover.
func (cv Cover) ShowArtwork(source func() (template string, px int)) ui.Element {
	if cv.HoldArt == nil {
		return cv.Show()
	}
	read := func() Cover {
		v := cv
		v.ArtTemplate, v.ArtPx = source()
		return v
	}
	if cv.Place != nil {
		return ShowCover(read)
	}
	return showStaticCover(cv, coverImage(read, ui.Untrack(read)))
}

// Keep watching playback while paused, when neither Err nor Ready is read.
// The same player can resume without a change to the cover itself.
func videoAlive(p *ui.VideoPlayer) bool {
	return p != nil && p.IsPlaying() && p.Err() == nil
}

func showStaticCover(cv Cover, resolvedImage func() ui.ImageSource) ui.Element {
	c := ui.Current()
	var revealAnim *ui.Animated
	if resolvedImage != nil {
		hasImg := func() bool { return resolvedImage() != nil }
		initReveal := float32(0)
		if ui.Untrack(hasImg) {
			initReveal = 1
		}
		revealAnim = ui.NewAnimated(initReveal, ui.Animation{Duration: coverReveal, Ease: ui.EaseOut})
		wasHasImg := initReveal > 0.5
		ui.Watch(hasImg, func(has, _ bool) {
			if has == wasHasImg {
				return
			}
			wasHasImg = has
			if has {
				revealAnim.Animate(1, scaleAnim(c, ui.Animation{Duration: coverReveal, Ease: ui.EaseOut}))
			} else {
				revealAnim.Jump(0)
			}
		})
	}

	initColor := min(max(cv.Color, 0), 1)

	var videoAnim *ui.Animated
	var shownPlayer *ui.Signal[*ui.VideoPlayer]
	if cv.Video != nil {
		active0 := ui.Untrack(func() bool { return videoAlive(cv.Video) })
		ready0 := active0 && ui.Untrack(func() bool { return cv.Video.Ready() })
		initVideo := float32(0)
		if ready0 {
			initVideo = 1
		}
		var initPlayer *ui.VideoPlayer
		if active0 {
			initPlayer = cv.Video
		}
		videoAnim = ui.NewAnimated(initVideo, ui.Animation{Duration: coverSwap, Ease: ui.EaseInOut, NonMotion: true})
		shownPlayer = ui.NewSignal(initPlayer)
		type staticVideoState struct {
			target float32
			active bool
		}
		ui.Watch(func() staticVideoState {
			active := videoAlive(cv.Video)
			var st staticVideoState
			st.active = active
			if active && cv.Video.Ready() {
				st.target = 1
			}
			return st
		}, func(next, _ staticVideoState) {
			videoAnim.Animate(next.target, scaleAnim(c, ui.Animation{Duration: coverSwap, Ease: ui.EaseInOut, NonMotion: true}))
			if next.active {
				shownPlayer.Set(cv.Video)
			} else {
				prev := shownPlayer.Peek()
				if prev != nil && (!prev.Playing() || ui.Untrack(func() error { return prev.Err() }) != nil) {
					videoAnim.Jump(0)
					shownPlayer.Set(nil)
				} else if videoAnim.Peek() < 0.001 {
					shownPlayer.Set(nil)
				}
			}
		})
		ui.Watch(func() bool {
			return !videoAlive(cv.Video) && videoAnim.Get() < 0.001
		}, func(clear, _ bool) {
			if clear {
				shownPlayer.Set(nil)
			}
		})
	}

	bg := s.Transparent
	if cv.Placeholder.A > 0 {
		bg = cv.Placeholder
	}
	inset := s.BoxShadow{Spread: 1, Color: s.RGBA(255, 255, 255, 0.06), Inset: true}
	shadows := []s.BoxShadow{inset}
	if k := min(max(cv.Shadow, 0), 1); k > 0 {
		shadows = []s.BoxShadow{
			{Y: k * cv.Size / 8, Blur: k * cv.Size / 3, Color: s.RGBA(0, 0, 0, 0.45*k)},
			inset,
		}
	}

	attrs := []s.Attr{
		s.Width(s.Px(cv.Size)),
		s.Height(s.Px(cv.height(cv.Size))),
		s.Radius(cv.Radius),
		s.Background(bg),
		s.Shadow(shadows[0], shadows[1:]...),
	}
	videoScale := 1 - min(max(cv.VideoFadeOut, 0), 1)
	videoOpacity := func() float32 {
		if videoAnim == nil {
			return 0
		}
		return videoAnim.Get() * videoScale
	}
	if shownPlayer != nil {
		attrs = append(attrs, s.Overflow(func() s.OverflowMode {
			if shownPlayer.Get() != nil && videoOpacity() > 0.001 {
				return s.Clip
			}
			return s.Visible
		}))
	}
	box := ui.Box().Style(attrs...)

	roundRadius := func() float32 {
		if shownPlayer != nil && shownPlayer.Get() != nil && videoOpacity() > 0.001 {
			return 0
		}
		return cv.Radius
	}

	box.Children(func() {
		addImage := func(gray bool, opacity float32) {
			imgAttrs := []s.Attr{
				s.Width(s.Fill), s.Height(s.Fill),
				s.Position(s.Absolute), s.Top(0), s.Left(0),
			}
			if shownPlayer != nil {
				imgAttrs = append(imgAttrs, s.Radius(roundRadius))
			} else {
				imgAttrs = append(imgAttrs, s.Radius(cv.Radius))
			}
			if resolvedImage != nil {
				op := opacity
				imgAttrs = append(imgAttrs, ui.LiveOpacity(func() float32 {
					return op * revealAnim.Get()
				}))
				ui.Show(func() bool { return resolvedImage() != nil }, func() {
					img := ui.Image(resolvedImage).Fit(ui.Cover)
					if gray {
						img = img.Grayscale(true)
					}
					img.Style(imgAttrs...)
				})
			} else if cv.Image != nil {
				if opacity < 0.999 {
					imgAttrs = append(imgAttrs, s.Opacity(opacity))
				}
				img := ui.Image(func() ui.ImageSource { return cv.Image }).Fit(ui.Cover)
				if gray {
					img = img.Grayscale(true)
				}
				img.Style(imgAttrs...)
			}
		}
		if initColor < 0.999 {
			op := float32(1)
			if cv.Dim > 0 {
				op = 1 - cv.Dim*(1-initColor)
			}
			addImage(true, op)
		}
		if initColor > 0.001 {
			addImage(false, initColor)
		}
		if shownPlayer != nil {
			ui.DynamicOn(shownPlayer.Get, func(p *ui.VideoPlayer) {
				if p == nil {
					return
				}
				if cv.HoldVideo != nil {
					if release := cv.HoldVideo(p); release != nil {
						ui.OnCleanup(release)
					}
				}
				ui.Video(p).Fit(ui.Cover).Style(
					s.Width(s.Fill), s.Height(s.Fill),
					s.Position(s.Absolute), s.Top(0), s.Left(0),
					ui.LiveOpacity(videoOpacity),
				)
			})
		}
		if cv.Border.IsSet() && cv.Border.A > 0 {
			ui.Box().Style(
				s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
				s.Radius(cv.Radius),
				s.BorderWidth(1),
				s.BorderColor(cv.Border),
			).PassThrough(true)
		}
	})
	return box
}

// ShowCover builds a reactive Cover whose state follows read.
func ShowCover(read func() Cover) ui.Element {
	cv0 := ui.Untrack(read)
	if cv0.Place == nil {
		return showCoverFace(read, func() (float32, float32) {
			cv := read()
			return cv.Size, cv.Radius
		})
	}
	slot := ui.Box().Style(
		s.Width(func() s.Length { return s.Px(read().Size) }),
		s.Height(func() s.Length { cv := read(); return s.Px(cv.height(cv.Size)) }),
	)
	slot.Children(func() {
		place := func() Placement {
			cv := read()
			if cv.Place == nil {
				return Placement{Scale: 1, Radius: cv.Radius}
			}
			return cv.Place(slot)
		}
		// Keep the bitmap in a stable slot. Laying it out at its moving
		// size rounds both edges on every frame, freezing the end of a
		// spring until the last pixel changes. The uniform pose preserves
		// fractional motion. The radius is specified in screen DIPs.
		face := showCoverFace(read, func() (float32, float32) {
			cv := read()
			p := place()
			if p.Scale <= 0 {
				return 0, 0
			}
			return cv.Size, p.Radius / p.Scale
		}).Style(
			s.Position(s.Absolute),
			s.Left(0), s.Top(0),
			ui.LivePose(func() s.Transform {
				p := place()
				if p.Scale <= 0 || p.Scale == 1 && p.X == 0 && p.Y == 0 {
					return s.Transform{}
				}
				return s.Transform{X: p.X, Y: p.Y, Scale: p.Scale, OriginX: s.Frac(0), OriginY: s.Frac(0)}
			}),
		)
		ui.Effect(func() {
			p := place()
			face.Effect(p.Effect)
		})
	})
	return slot
}

type coverState struct {
	videoTarget float32
	player      *ui.VideoPlayer
	color       float32
	jump        bool
	active      bool
}

type artIdentity struct {
	key    string
	bucket int
	entity string
	hasArt bool
}

type artWatch struct {
	id       artIdentity
	template string
}

// coverImage holds a changing artwork source for either a fixed or a
// reactive cover. A larger bucket of the same artwork — or an updated URL for
// the same EntityKey — keeps the previous picture visible until the new image
// decodes. Another item must never inherit that picture.
func coverImage(read func() Cover, cv0 Cover) func() ui.ImageSource {
	artWatchOf := func(cv Cover) artWatch {
		if cv.ArtTemplate == "" || cv.HoldArt == nil {
			return artWatch{}
		}
		if cv.ArtKey != nil {
			k, b := cv.ArtKey(cv.ArtTemplate, cv.ArtPx)
			return artWatch{
				id:       artIdentity{key: k, bucket: b, entity: cv.EntityKey, hasArt: k != ""},
				template: cv.ArtTemplate,
			}
		}
		return artWatch{
			id:       artIdentity{key: cv.ArtTemplate, bucket: cv.ArtPx, entity: cv.EntityKey, hasArt: true},
			template: cv.ArtTemplate,
		}
	}

	var heldSig *ui.Signal[*ui.Signal[ui.ImageSource]]
	var prevImg *ui.Signal[ui.ImageSource]
	if cv0.HoldArt != nil {
		// Acquire the initial artwork hold synchronously during mount so covers
		// already decoded in cache start at revealAnim=1 with zero 1-frame
		// placeholder flash (matching showStaticCover).
		cur := artWatchOf(cv0)
		var initSig *ui.Signal[ui.ImageSource]
		var holdRel func()
		if cur.id.hasArt {
			initSig, holdRel = cv0.HoldArt(cv0.ArtTemplate, cv0.ArtPx)
		}
		heldSig = ui.NewSignal[*ui.Signal[ui.ImageSource]](initSig)
		prevImg = ui.NewSignal[ui.ImageSource](nil)
		ui.OnCleanup(func() {
			if holdRel != nil {
				holdRel()
				holdRel = nil
			}
		})
		ui.Watch(func() artWatch {
			return artWatchOf(read())
		}, func(next, _ artWatch) {
			if next.id == cur.id {
				if next.template != cur.template {
					cur.template = next.template
					if next.id.hasArt && next.template != "" {
						cv := ui.Untrack(read)
						if cv.UpdateArtSource != nil {
							cv.UpdateArtSource(next.template, cv.ArtPx)
						}
					}
				}
				return
			}
			prev := cur.id
			cur = next
			var carry ui.ImageSource
			sameArtwork := next.id.hasArt && prev.hasArt && next.id.key == prev.key
			sameEntity := next.id.hasArt && prev.hasArt && next.id.entity != "" && next.id.entity == prev.entity
			if sameArtwork || sameEntity {
				if s := heldSig.Peek(); s != nil {
					carry = s.Peek()
				}
				if carry == nil {
					carry = prevImg.Peek()
				}
			}
			var newSig *ui.Signal[ui.ImageSource]
			var newRel func()
			if next.id.hasArt {
				cv := ui.Untrack(read)
				if cv.HoldArt != nil && cv.ArtTemplate != "" {
					newSig, newRel = cv.HoldArt(cv.ArtTemplate, cv.ArtPx)
				}
			}
			if holdRel != nil {
				holdRel()
			}
			holdRel = newRel
			if newSig != nil && newSig.Peek() != nil {
				carry = nil
			}
			prevImg.Set(carry)
			heldSig.Set(newSig)
		})
		ui.Watch(func() bool {
			if prevImg.Get() == nil {
				return false
			}
			sig := heldSig.Get()
			return sig != nil && sig.Get() != nil
		}, func(clear, _ bool) {
			if clear {
				prevImg.Set(nil)
			}
		})
	}

	return func() ui.ImageSource {
		if heldSig != nil {
			if sig := heldSig.Get(); sig != nil {
				if img := sig.Get(); img != nil {
					return img
				}
				if p := prevImg.Get(); p != nil {
					return p
				}
			}
		}
		return read().Image
	}
}

// Stills round their own corners to avoid an extra mask. Only the video,
// whose frames are square, needs a clip. MyGo can fold a uniform scale
// into the clip's rectangle and corner radii.
func showCoverFace(read func() Cover, dims func() (size, radius float32)) ui.Element {
	c := ui.Current()
	cv0 := ui.Untrack(read)
	active0 := ui.Untrack(func() bool { return videoAlive(cv0.Video) })
	ready0 := active0 && ui.Untrack(func() bool { return cv0.Video.Ready() })
	initVideo := float32(0)
	if ready0 {
		initVideo = 1
	}
	var initPlayer *ui.VideoPlayer
	if active0 {
		initPlayer = cv0.Video
	}
	initColor := min(max(cv0.Color, 0), 1)

	videoAnim := ui.NewAnimated(initVideo, ui.Animation{Duration: coverSwap, Ease: ui.EaseInOut, NonMotion: true})
	colorAnim := ui.NewAnimated(initColor, ui.Smooth)
	shownPlayer := ui.NewSignal(initPlayer)

	resolvedImage := coverImage(read, cv0)

	hasImg := func() bool { return resolvedImage() != nil }
	initReveal := float32(0)
	if ui.Untrack(hasImg) {
		initReveal = 1
	}
	revealAnim := ui.NewAnimated(initReveal, ui.Animation{Duration: coverReveal, Ease: ui.EaseOut})
	wasHasImg := initReveal > 0.5
	ui.Watch(hasImg, func(has, _ bool) {
		if has == wasHasImg {
			return
		}
		wasHasImg = has
		if has {
			revealAnim.Animate(1, scaleAnim(c, ui.Animation{Duration: coverReveal, Ease: ui.EaseOut}))
		} else {
			revealAnim.Jump(0)
		}
	})

	ui.Watch(func() coverState {
		cv := read()
		active := videoAlive(cv.Video)
		var st coverState
		if active && cv.Video.Ready() {
			st.videoTarget = 1
		}
		if active {
			st.player = cv.Video
		}
		st.color = min(max(cv.Color, 0), 1)
		st.jump = cv.Jump
		st.active = active
		return st
	}, func(next, _ coverState) {
		videoAnim.Animate(next.videoTarget, scaleAnim(c, ui.Animation{Duration: coverSwap, Ease: ui.EaseInOut, NonMotion: true}))
		if next.active {
			shownPlayer.Set(next.player)
		} else {
			prev := shownPlayer.Peek()
			if prev != nil && (!prev.Playing() || ui.Untrack(func() error { return prev.Err() }) != nil) {
				videoAnim.Jump(0)
				shownPlayer.Set(nil)
			} else if videoAnim.Peek() < 0.001 {
				shownPlayer.Set(nil)
			}
		}
		if next.jump {
			colorAnim.Jump(next.color)
		} else {
			colorAnim.Set(next.color)
		}
	})

	ui.Watch(func() bool {
		cv := read()
		active := videoAlive(cv.Video)
		return !active && videoAnim.Get() < 0.001
	}, func(clear, _ bool) {
		if clear {
			shownPlayer.Set(nil)
		}
	})

	videoOpacity := func() float32 {
		fade := min(max(read().VideoFadeOut, 0), 1)
		return videoAnim.Get() * (1 - fade)
	}
	clipped := func() bool {
		return shownPlayer.Get() != nil && videoOpacity() > 0.001
	}
	roundRadius := func() float32 {
		if clipped() {
			return 0
		}
		_, r := dims()
		return r
	}

	box := ui.Box().Style(
		s.Width(func() s.Length { sz, _ := dims(); return s.Px(sz) }),
		s.Height(func() s.Length { sz, _ := dims(); return s.Px(read().height(sz)) }),
		s.Radius(func() float32 { _, r := dims(); return r }),
		s.Background(func() s.Color {
			if c := read().Placeholder; c.A > 0 {
				return c
			}
			return s.Transparent
		}),
		s.Overflow(func() s.OverflowMode {
			if clipped() {
				return s.Clip
			}
			return s.Visible
		}),
		s.Shadow(func() []s.BoxShadow {
			cv := read()
			sz, _ := dims()
			ring := float32(1)
			if cv.Size > 0 {
				ring = sz / cv.Size
			}
			inset := s.BoxShadow{Spread: ring, Color: s.RGBA(255, 255, 255, 0.06), Inset: true}
			if k := min(max(cv.Shadow, 0), 1); k > 0 {
				return []s.BoxShadow{
					{Y: k * sz / 8, Blur: k * sz / 3, Color: s.RGBA(0, 0, 0, 0.45*k)},
					inset,
				}
			}
			return []s.BoxShadow{inset}
		}),
	)

	box.Children(func() {
		ui.Show(func() bool {
			return colorAnim.Get() < 0.999 && resolvedImage() != nil
		}, func() {
			ui.Image(resolvedImage).Fit(ui.Cover).Grayscale(true).Style(
				s.Width(s.Fill), s.Height(s.Fill), s.Radius(roundRadius),
				s.Position(s.Absolute), s.Top(0), s.Left(0),
				ui.LiveOpacity(func() float32 {
					op := float32(1)
					if dim := read().Dim; dim > 0 {
						op = 1 - dim*(1-colorAnim.Get())
					}
					return op * revealAnim.Get()
				}),
			)
		})
		ui.Show(func() bool {
			return colorAnim.Get() > 0.001 && resolvedImage() != nil
		}, func() {
			ui.Image(resolvedImage).Fit(ui.Cover).Style(
				s.Width(s.Fill), s.Height(s.Fill), s.Radius(roundRadius),
				s.Position(s.Absolute), s.Top(0), s.Left(0),
				ui.LiveOpacity(func() float32 {
					return colorAnim.Get() * revealAnim.Get()
				}),
			)
		})
		ui.DynamicOn(shownPlayer.Get, func(p *ui.VideoPlayer) {
			if p == nil {
				return
			}
			if hold := ui.Untrack(read).HoldVideo; hold != nil {
				if release := hold(p); release != nil {
					ui.OnCleanup(release)
				}
			}
			ui.Video(p).Fit(ui.Cover).Style(
				s.Width(s.Fill), s.Height(s.Fill),
				s.Position(s.Absolute), s.Top(0), s.Left(0),
				ui.LiveOpacity(videoOpacity),
			)
		})
		ui.Show(func() bool {
			b := read().Border
			return b.IsSet() && b.A > 0
		}, func() {
			ui.Box().Style(
				s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
				s.Radius(func() float32 { _, r := dims(); return r }),
				s.BorderWidth(1),
				s.BorderColor(func() s.Color { return read().Border }),
			).PassThrough(true)
		})
	})
	return box
}
