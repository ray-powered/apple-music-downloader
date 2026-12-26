package settings

import (
	"regexp"
	"strings"

	"amdl/apps/desktop/internal/region"
	"amdl/apps/desktop/internal/ui/cdnopt"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/config"
)

// Settings edit the runtime keys of GET /api/v1/config. Embedded tags and
// the ALAC diagnostic switch share one exclusion list. The classic console
// maps the same keys in apps/console/static/js/lib/settings.js (FIELDS).
// Switches, choices and lists apply immediately. Numbers and paths commit
// on Return or blur. Changing the downloads folder or naming templates
// requires confirmation because it can cause repeated downloads.

// fieldKind is how a key is edited.
type fieldKind int

const (
	FieldSwitch fieldKind = iota
	FieldSelect
	fieldNumber
	fieldPath
	fieldTemplate
	// fieldText is any other one-line text, such as an address.
	fieldText
	fieldToken
	// fieldList is an ordered choice of options, at least one.
	fieldList
	// fieldSet is an unordered choice of options.
	fieldSet
	// FieldTags shows enabled tags and stores the exclusions.
	FieldTags
	FieldALACBroken
)

// option is a value a select, list or set offers. Numbers are float64, as
// JSON decodes the configuration.
type option struct {
	value   any
	label   string
	labelFn func() string
}

func (o option) Label() string {
	if o.labelFn != nil {
		return o.labelFn()
	}
	return o.label
}

// ConfigField is one runtime key in Settings.
type ConfigField struct {
	Key, section, Group string
	Kind                fieldKind
	labelFn, helpFn     func() string
	// helpValFn returns dynamic help copy based on the field's current value.
	HelpValFn func(v any) string
	options   []option
	min, max  int
	unit      string
	unitFn    func() string
	// custom lets a select take any other value that pattern (or normalize)
	// accepts; formatCustom optionally formats the saved custom value for
	// editing without the unit or a translated preset label.
	custom       bool
	pattern      *regexp.Regexp
	normalize    func(string) (string, bool)
	formatCustom func(string) string
	hintFn       func() string
	// confirm asks before a change applies.
	confirm bool
	// placeholder is shown inside an empty text input.
	placeholder string
	// probeTarget names the POST /api/v1/config/test-network target when the
	// field offers an inline connectivity test button.
	probeTarget string
}

func (f *ConfigField) Label() string {
	if f.labelFn != nil {
		return f.labelFn()
	}
	return f.Key
}

func (f *ConfigField) Help() string {
	if f.helpFn != nil {
		return f.helpFn()
	}
	return ""
}

func (f *ConfigField) Hint() string {
	if f.hintFn != nil {
		return f.hintFn()
	}
	return ""
}

func (f *ConfigField) Unit() string {
	if f.unitFn != nil {
		return f.unitFn()
	}
	return f.unit
}

func FieldGroupLabel(g string) string {
	switch g {
	case "Lyrics":
		return locales.FieldGroupLyrics()
	case "Catalog":
		return locales.FieldGroupCatalog()
	case "Lossless":
		return locales.FieldGroupLossless()
	case "Integrity":
		return locales.FieldGroupIntegrity()
	case "Loudness":
		return locales.FieldGroupLoudness()
	case "VideoQuality":
		return locales.FieldGroupMusicVideoQuality()
	case "MVSubtitles":
		return locales.FieldGroupMusicVideoSubtitles()
	case "Music videos":
		return locales.FieldGroupMusicVideos()
	case "Appearance":
		return locales.FieldGroupAppearance()
	case "Artwork":
		return locales.FieldGroupArtwork()
	case "CoverFiles":
		return locales.FieldGroupCoverFiles()
	case "Motion":
		return locales.FieldGroupMotion()
	case "Behavior":
		return locales.FieldGroupBehavior()
	case "Parallel":
		return locales.FieldGroupParallel()
	case "Failure":
		return locales.FieldGroupFailure()
	case "AutoDownload":
		return locales.FieldGroupAutoDownload()
	case "Library":
		return locales.FieldGroupLibrary()
	case "File names":
		return locales.FieldGroupFileNames()
	case "Remote wrapper":
		return locales.FieldGroupRemoteWrapper()
	default:
		return g
	}
}

func tagOptions() []option {
	var options []option
	for _, key := range config.EmbeddedTagNames() {
		if key == AlacBrokenTagName {
			continue // This diagnostic belongs with the integrity controls.
		}
		options = append(options, option{value: key, label: key})
	}
	return options
}

func formatCustomCoverSize(saved string) string {
	if w, h, ok := strings.Cut(saved, "x"); ok && w != "" && w == h {
		return w
	}
	return saved
}

func storefrontOption(code string) option {
	upper := strings.ToUpper(code)
	return option{
		value: code,
		labelFn: func() string {
			name := region.Name(code)
			if name == "" || strings.EqualFold(name, code) {
				return upper
			}
			return name + " (" + upper + ")"
		},
	}
}

var ConfigFields = []ConfigField{
	// Shown only while no account is known (fieldHidden).
	{Key: "catalog.default_storefront", section: "account", Group: "Catalog", Kind: FieldSelect, labelFn: locales.FieldStorefrontLabel,
		options: []option{
			storefrontOption("cn"),
			storefrontOption("us"),
			storefrontOption("jp"),
			storefrontOption("gb"),
			storefrontOption("hk"),
			storefrontOption("tw"),
		},
		custom: true, pattern: regexp.MustCompile(`^[a-z]{2}$`), hintFn: locales.FieldStorefrontHint, placeholder: "de"},
	{Key: "catalog.language", section: "account", Group: "Catalog", Kind: FieldSelect, labelFn: locales.FieldCatalogLangLabel,
		options: []option{
			{value: "", labelFn: locales.FieldCatalogLangFollowStorefront},
			{value: "zh-Hans_CN", labelFn: locales.FieldCatalogLangZhHans},
			{value: "en-US", labelFn: locales.FieldCatalogLangEnUS},
			{value: "ja-JP", labelFn: locales.FieldCatalogLangJaJP},
			{value: "zh-Hant_TW", labelFn: locales.FieldCatalogLangZhHant},
		},
		custom: true, pattern: regexp.MustCompile(`^[A-Za-z]{2,3}([-_][A-Za-z0-9]+)*$`), hintFn: locales.FieldCatalogLangHint, placeholder: "ko-KR"},
	{Key: "wrapper.enabled", section: "account", Group: "Remote wrapper", Kind: FieldSwitch, labelFn: locales.FieldWrapperEnabledLabel},
	{Key: "wrapper.address", section: "account", Group: "Remote wrapper", Kind: fieldText, labelFn: locales.FieldWrapperAddressLabel,
		placeholder: "https://wrapper.example.com", probeTarget: "remote_wrapper"},
	{Key: "wrapper.token", section: "account", Group: "Remote wrapper", Kind: fieldToken, labelFn: locales.FieldRemoteWrapperTokenLabel},
	{Key: "wrapper.max_requests_per_second", section: "account", Group: "Remote wrapper", Kind: fieldNumber, labelFn: locales.FieldWrapperRateLimitLabel,
		helpFn: locales.FieldWrapperRateLimitHelp, min: 0, max: 1000, unitFn: locales.FieldUnitReqPerSec},

	{Key: "download.quality_priority", section: "quality", Kind: fieldList, labelFn: locales.FieldQualityPriorityLabel,
		min: 1, options: []option{
			{value: "alac", labelFn: locales.FieldOptALAC},
			{value: "ec3", labelFn: locales.FieldOptEC3},
			{value: "ac3", labelFn: locales.FieldOptAC3},
			{value: "aac", labelFn: locales.FieldOptAAC},
			{value: "aac-classic", labelFn: locales.FieldOptAACClassic},
			{value: "he", label: "HE-AAC"},
			{value: "xhe", label: "xHE-AAC (USAC)"},
			{value: "aac-binaural", labelFn: locales.FieldOptAACBinaural},
			{value: "aac-downmix", labelFn: locales.FieldOptAACDownmix},
			{value: "he-binaural", labelFn: locales.FieldOptHEBinaural},
			{value: "he-downmix", labelFn: locales.FieldOptHEDownmix},
		}},
	{Key: "download.codec_alternative", section: "quality", Kind: FieldSwitch, labelFn: locales.FieldCodecAltLabel},
	{Key: "download.alac_max_sample_rate", section: "quality", Group: "Lossless", Kind: FieldSelect, labelFn: locales.FieldALACRateLabel,
		options: []option{
			{value: 44100.0, label: "44.1 kHz"}, {value: 48000.0, label: "48 kHz"}, {value: 88200.0, label: "88.2 kHz"},
			{value: 96000.0, label: "96 kHz"}, {value: 176400.0, label: "176.4 kHz"}, {value: 192000.0, label: "192 kHz"},
		}},
	{Key: "download.alac_max_bit_depth", section: "quality", Group: "Lossless", Kind: FieldSelect, labelFn: locales.FieldALACDepthLabel,
		options: []option{{value: 16.0, label: "16-bit"}, {value: 24.0, label: "24-bit"}}},
	{Key: "download.lossless_format", section: "quality", Group: "Lossless", Kind: FieldSelect, labelFn: locales.FieldLosslessFormatLabel,
		options: []option{
			{value: "alac", labelFn: locales.FieldOptLosslessALAC},
			{value: "flac", labelFn: locales.FieldOptLosslessFLAC},
		}},
	{Key: "download.check_integrity", section: "quality", Group: "Integrity", Kind: FieldSwitch, labelFn: locales.FieldCheckIntegrityLabel,
		helpFn: locales.FieldCheckIntegrityHelp},
	{Key: "download.alac_escape_repair", section: "quality", Group: "Integrity", Kind: FieldSelect, labelFn: locales.FieldALACEscapeRepairLabel,
		HelpValFn: func(v any) string {
			switch uikit.ValueText(v) {
			case "end_only":
				return locales.FieldALACEscapeRepairHelpEndOnly()
			case "conceal":
				return locales.FieldALACEscapeRepairHelpConceal()
			default:
				return locales.FieldALACEscapeRepairHelpNone()
			}
		},
		options: []option{
			{value: "none", labelFn: locales.FieldOptALACEscapeNone},
			{value: "end_only", labelFn: locales.FieldOptALACEscapeEndOnly},
			{value: "conceal", labelFn: locales.FieldOptALACEscapeConceal},
		}},
	{Key: "download.alac_repair_remote_url", section: "quality", Group: "Integrity", Kind: fieldText,
		labelFn: locales.FieldALACRepairRemoteURLLabel, helpFn: locales.FieldALACRepairRemoteURLHelp,
		placeholder: "https://repair.amdl.dev", probeTarget: "alac_repair_remote"},
	{Key: "download.alac_repair_remote_token", section: "quality", Group: "Integrity", Kind: fieldToken,
		labelFn: locales.FieldALACRepairRemoteTokenLabel, helpFn: locales.FieldALACRepairRemoteTokenHelp},
	{Key: "download.alac_repair_remote_mark", section: "quality", Group: "Integrity", Kind: FieldSelect,
		labelFn: locales.FieldALACRepairMarkLabel,
		HelpValFn: func(v any) string {
			if uikit.ValueText(v) == "clear" {
				return locales.FieldALACRepairMarkHelpClear()
			}
			return locales.FieldALACRepairMarkHelpRepaired()
		},
		options: []option{
			{value: "repaired", labelFn: locales.FieldOptALACRepairMarkRepaired},
			{value: "clear", labelFn: locales.FieldOptALACRepairMarkClear},
		}},
	{Key: disabledTagsConfigKey, section: "quality", Group: "Integrity", Kind: FieldALACBroken,
		labelFn: locales.FieldALACBrokenLabel},
	{Key: "download.replaygain", section: "quality", Group: "Loudness", Kind: FieldSelect, labelFn: locales.FieldReplayGainLabel,
		HelpValFn: func(v any) string {
			switch uikit.ValueText(v) {
			case "track":
				return locales.FieldReplayGainHelpTrack()
			case "album":
				return locales.FieldReplayGainHelpAlbum()
			default:
				return locales.FieldReplayGainHelpOff()
			}
		},
		options: []option{
			{value: "off", labelFn: locales.FieldOptReplayGainOff},
			{value: "track", labelFn: locales.FieldOptReplayGainTrack},
			{value: "album", labelFn: locales.FieldOptReplayGainAlbum},
		}},
	{Key: "download.music_video_quality", section: "music_video", Group: "VideoQuality", Kind: FieldSelect, labelFn: locales.FieldMVQualityLabel,
		options: []option{
			{value: "2160p", labelFn: locales.FieldOptMV2160p},
			{value: "1080p", label: "1080p HD"},
			{value: "720p", label: "720p HD"},
			{value: "480p", label: "480p SD"},
			{value: "sd", label: "SD"},
		}},
	{Key: "download.music_video_codec", section: "music_video", Group: "VideoQuality", Kind: FieldSelect, labelFn: locales.FieldMVCodecLabel,
		options: []option{
			{value: "hevc", labelFn: locales.FieldOptMVHEVC},
			{value: "h264", labelFn: locales.FieldOptMVH264},
		}},
	{Key: "download.music_video_dynamic_range", section: "music_video", Group: "VideoQuality", Kind: FieldSelect, labelFn: locales.FieldMVRangeLabel,
		options: []option{
			{value: "hdr", labelFn: locales.FieldOptMVRangeHDR},
			{value: "dv", labelFn: locales.FieldOptMVRangeDV},
			{value: "sdr", labelFn: locales.FieldOptMVRangeSDR},
		}},
	{Key: "download.music_video_audio", section: "music_video", Group: "VideoQuality", Kind: FieldSelect, labelFn: locales.FieldMVAudioLabel,
		options: []option{
			{value: "aac", labelFn: locales.FieldOptMVAudioAAC},
			{value: "atmos", labelFn: locales.FieldOptMVAudioAtmos},
			{value: "ac3", labelFn: locales.FieldOptMVAudioAC3},
		}},
	{Key: "download.music_video_embed_subtitles", section: "music_video", Group: "MVSubtitles", Kind: FieldSwitch, labelFn: locales.FieldMVEmbedSubtitlesLabel},
	{Key: "download.music_video_subtitle_files", section: "music_video", Group: "MVSubtitles", Kind: fieldSet, labelFn: locales.FieldMVSubtitleFilesLabel,
		options: []option{
			{value: "srt", labelFn: locales.FieldMVSubtitleSRT},
			{value: "vtt", labelFn: locales.FieldMVSubtitleVTT},
		}},
	{Key: "download.music_video_path_format", section: "music_video", Group: "File names", Kind: fieldTemplate, confirm: true, labelFn: locales.FieldMusicVideoPathLabel},

	{Key: "download.downloads_dir", section: "files", Kind: fieldPath, confirm: true, labelFn: locales.FieldDownloadsDirLabel},
	{Key: "download.temp_dir", section: "files", Kind: fieldPath, labelFn: locales.FieldTempDirLabel},
	{Key: "download.overwrite_existing", section: "files", Kind: FieldSwitch, labelFn: locales.FieldOverwriteLabel},
	{Key: "download.library_path_format", section: "files", Group: "File names", Kind: fieldTemplate, confirm: true, labelFn: locales.FieldLibraryPathLabel,
		helpFn: locales.FieldLibraryPathHelp},
	{Key: "download.playlist_path_format", section: "files", Group: "File names", Kind: fieldTemplate, confirm: true, labelFn: locales.FieldPlaylistPathLabel,
		helpFn: locales.FieldPlaylistPathHelp},
	{Key: "download.station_path_format", section: "files", Group: "File names", Kind: fieldTemplate, confirm: true, labelFn: locales.FieldStationPathLabel,
		helpFn: locales.FieldStationPathHelp},
	{Key: "download.disc_folder_format", section: "files", Group: "File names", Kind: FieldSelect, labelFn: locales.FieldDiscFolderLabel,
		options: []option{
			{value: "", labelFn: locales.StatusOff}, {value: "CD{DiscNumber}", label: "CD1"}, {value: "Disc {DiscNumber}", label: "Disc 1"},
			{value: "CD{DiscNumber:02d}", label: "CD01"}, {value: "Disc {DiscNumber:02d}", label: "Disc 01"},
		}, custom: true, hintFn: locales.FieldDiscFolderHint, placeholder: "CD{DiscNumber}"},

	{Key: disabledTagsConfigKey, section: "files", Group: "Tags", Kind: FieldTags, labelFn: locales.FieldTagsLabel,
		helpFn: locales.FieldTagsHelp, options: tagOptions()},

	{Key: "download.cover_size", section: "lyrics_artwork", Group: "Artwork", Kind: FieldSelect, labelFn: locales.FieldCoverSizeLabel,
		options: []option{
			{value: config.CoverSizeOriginal, labelFn: locales.FieldOptCoverSizeOriginal},
			{value: "5000x5000", label: "5000 px"}, {value: "3000x3000", label: "3000 px"}, {value: "1400x1400", label: "1400 px"},
			{value: "600x600", label: "600 px"}, {value: "300x300", label: "300 px"},
		}, custom: true, normalize: config.NormalizeCoverSize, formatCustom: formatCustomCoverSize, unit: "px",
		hintFn: locales.FieldCoverSizeHint, placeholder: "2000 / 1200×800"},
	{Key: "download.cover_format", section: "lyrics_artwork", Group: "Artwork", Kind: FieldSelect, labelFn: locales.FieldCoverFormatLabel,
		options: []option{
			{value: "jpg", label: "JPEG (.jpg)"},
			{value: config.CoverFormatJPG100, label: "JPEG 100% (.jpg)"},
			{value: "jpeg", label: "JPEG (.jpeg)"},
			{value: "png", label: "PNG (.png)"},
		}},
	{Key: "download.embed_cover", section: "lyrics_artwork", Group: "Artwork", Kind: FieldSwitch, labelFn: locales.FieldEmbedCoverLabel},
	{Key: "download.embed_cover_size", section: "lyrics_artwork", Group: "Artwork", Kind: FieldSelect, labelFn: locales.FieldEmbedCoverSizeLabel,
		options: []option{
			{value: "", labelFn: locales.FieldOptSameAsCover},
			{value: config.CoverSizeOriginal, labelFn: locales.FieldOptCoverSizeOriginal},
			{value: "5000x5000", label: "5000 px"}, {value: "3000x3000", label: "3000 px"}, {value: "1400x1400", label: "1400 px"},
			{value: "600x600", label: "600 px"}, {value: "300x300", label: "300 px"},
		}, custom: true, normalize: config.NormalizeCoverSize, formatCustom: formatCustomCoverSize, unit: "px",
		hintFn: locales.FieldCoverSizeHint, placeholder: "2000 / 1200×800"},
	{Key: "download.embed_cover_format", section: "lyrics_artwork", Group: "Artwork", Kind: FieldSelect, labelFn: locales.FieldEmbedCoverFormatLabel,
		options: []option{
			{value: "", labelFn: locales.FieldOptSameAsCover},
			{value: "jpg", label: "JPEG (.jpg)"},
			{value: config.CoverFormatJPG100, label: "JPEG 100% (.jpg)"},
			{value: "jpeg", label: "JPEG (.jpeg)"},
			{value: "png", label: "PNG (.png)"},
		}},
	{Key: "download.save_album_cover", section: "lyrics_artwork", Group: "CoverFiles", Kind: FieldSwitch, labelFn: locales.FieldSaveAlbumCoverLabel},
	{Key: "download.save_artist_cover", section: "lyrics_artwork", Group: "CoverFiles", Kind: FieldSwitch, labelFn: locales.FieldSaveArtistCoverLabel},
	{Key: "download.save_playlist_cover", section: "lyrics_artwork", Group: "CoverFiles", Kind: FieldSwitch, labelFn: locales.FieldSavePlaylistCoverLabel},
	{Key: "catalog.motion_artwork_enabled", section: "lyrics_artwork", Group: "Motion", Kind: FieldSwitch, labelFn: locales.FieldMotionArtworkLabel},
	{Key: "download.motion_cover_files", section: "lyrics_artwork", Group: "Motion", Kind: fieldSet, labelFn: locales.FieldMotionCoverFilesLabel,
		options: []option{
			{value: "square", labelFn: locales.FieldOptMotionSquare},
			{value: "tall", labelFn: locales.FieldOptMotionTall},
		}},
	{Key: "download.motion_cover_quality", section: "lyrics_artwork", Group: "Motion", Kind: FieldSelect, labelFn: locales.FieldMotionCoverQualityLabel,
		options: []option{
			{value: "hevc", labelFn: locales.FieldOptMotionHEVC},
			{value: "h264", labelFn: locales.FieldOptMotionH264},
			{value: "balanced", labelFn: locales.FieldOptMotionBalanced},
		}},
	{Key: "download.embed_lyrics", section: "lyrics_artwork", Group: "Lyrics", Kind: FieldSwitch, labelFn: locales.FieldEmbedLyricsLabel},
	{Key: "download.lyrics_timing", section: "lyrics_artwork", Group: "Lyrics", Kind: FieldSelect, labelFn: locales.FieldLyricsTimingLabel,
		options: []option{{value: "line", labelFn: locales.FieldOptLineByLine}, {value: "word", labelFn: locales.FieldOptWordByWord}}},
	{Key: "download.lyrics_extras", section: "lyrics_artwork", Group: "Lyrics", Kind: FieldSelect, labelFn: locales.FieldLyricsExtrasLabel,
		options: []option{
			{value: []string{}, labelFn: locales.StatusNone},
			{value: []string{"translation"}, labelFn: locales.FieldOptTranslation},
			{value: []string{"pronunciation"}, labelFn: locales.FieldOptRomanization},
			{value: []string{"translation", "pronunciation"}, labelFn: locales.FieldOptBothLyricsExtras},
		}},
	{Key: "download.lyrics_files", section: "lyrics_artwork", Group: "Lyrics", Kind: fieldSet, labelFn: locales.FieldLyricsFilesLabel,
		options: []option{{value: "lrc", labelFn: locales.FieldLyricsLRC}, {value: "ttml", labelFn: locales.FieldLyricsTTML}}},
	{Key: "download.lyrics_file_timing", section: "lyrics_artwork", Group: "Lyrics", Kind: FieldSelect, labelFn: locales.FieldLyricsTiming,
		options: []option{
			{value: "", labelFn: locales.FieldOptFollowLyrics},
			{value: "line", labelFn: locales.FieldOptLineByLine},
			{value: "word", labelFn: locales.FieldOptWordByWord},
		}},
	{Key: "download.lyrics_file_extras", section: "lyrics_artwork", Group: "Lyrics", Kind: FieldSelect, labelFn: locales.FieldLyricsExtras,
		options: []option{
			{value: "", labelFn: locales.FieldOptFollowLyrics},
			{value: "none", labelFn: locales.StatusNone},
			{value: "translation", labelFn: locales.FieldOptTranslation},
			{value: "pronunciation", labelFn: locales.FieldOptRomanization},
			{value: "both", labelFn: locales.FieldOptBothLyricsExtras},
		}},

	{Key: "catalog.album_track_url_mode", section: "jobs", Group: "Behavior", Kind: FieldSelect, labelFn: locales.FieldAlbumTrackModeLabel,
		options: []option{
			{value: "song", labelFn: locales.FieldOptTrackOnly},
			{value: "album", labelFn: locales.FieldOptWholeAlbum},
		}},
	{Key: "download.radio_duration_seconds", section: "jobs", Group: "Behavior", Kind: fieldNumber, labelFn: locales.FieldRadioDuration,
		helpFn: locales.FieldRadioDefault, min: 0, max: 3600, unitFn: locales.FieldUnitSeconds},
	{Key: "download.max_running_jobs", section: "jobs", Group: "Parallel", Kind: fieldNumber, labelFn: locales.FieldMaxJobsLabel,
		min: 1, max: 32},
	{Key: "download.max_parallel_downloads", section: "jobs", Group: "Parallel", Kind: fieldNumber, labelFn: locales.FieldMaxParallelDownloadsLabel,
		min: 1, max: 64},
	{Key: "catalog.max_parallel_requests", section: "jobs", Group: "Parallel", Kind: fieldNumber, labelFn: locales.FieldMaxParallelRequestsLabel,
		min: 1, max: 64},
	{Key: "download.max_attempts", section: "jobs", Group: "Failure", Kind: fieldNumber, labelFn: locales.FieldMaxAttemptsLabel,
		min: 1, max: 10},
	{Key: "download.give_up_after_runs", section: "jobs", Group: "Failure", Kind: fieldNumber, labelFn: locales.FieldGiveUpRunsLabel,
		helpFn: locales.FieldGiveUpRunsHelp, min: 0, max: 20, unitFn: locales.FieldUnitRuns},
	{Key: cdnopt.MediaCDNAutoKey, section: "network", Kind: FieldSwitch,
		labelFn: locales.FieldMediaCDNAutoLabel, helpFn: locales.FieldMediaCDNAutoHelp},
	{Key: "download.media_cdn_ip", section: "network", Kind: fieldText, labelFn: locales.FieldMediaCDNIPLabel,
		helpFn: locales.FieldMediaCDNIPHelp, placeholder: "17.253.85.134", probeTarget: "media_cdn_ip"},
	{Key: "catalog.proxy", section: "network", Kind: fieldText, labelFn: locales.FieldCatalogProxyLabel,
		helpFn: locales.FieldCatalogProxyHelp, placeholder: "socks5://127.0.0.1:40000", probeTarget: "catalog_proxy"},

	{Key: "library_sync.enabled", section: "library_sync", Group: "AutoDownload", Kind: FieldSwitch, labelFn: locales.FieldLibrarySyncEnabledLabel,
		helpFn: locales.FieldLibrarySyncEnabledHelp},
	{Key: "library_sync.interval_minutes", section: "library_sync", Group: "AutoDownload", Kind: fieldNumber, labelFn: locales.FieldLibrarySyncIntervalLabel,
		min: 1, max: 1440, unitFn: locales.FieldUnitMin},
	{Key: "apple_library.sync_interval_minutes", section: "library_sync", Group: "Library", Kind: fieldNumber, labelFn: locales.FieldAppleSyncIntervalLabel,
		min: 0, max: 1440, unitFn: locales.FieldUnitMin},
	{Key: "apple_library.full_sync_hours", section: "library_sync", Group: "Library", Kind: fieldNumber, labelFn: locales.FieldAppleFullSyncLabel,
		min: 0, max: 720, unitFn: locales.FieldUnitHour},

	{Key: "logging.level", section: "logging", Kind: FieldSelect, labelFn: locales.FieldLogLevelLabel,
		options: []option{
			{value: "debug", labelFn: locales.FieldLogLevelDebug},
			{value: "info", labelFn: locales.FieldLogLevelInfo},
			{value: "warn", labelFn: locales.FieldLogLevelWarn},
			{value: "error", labelFn: locales.FieldLogLevelError},
		}},
}

// FieldsOf are the section's fields, in order.
func FieldsOf(section string) []*ConfigField {
	var out []*ConfigField
	for i := range ConfigFields {
		if ConfigFields[i].section == section {
			out = append(out, &ConfigFields[i])
		}
	}
	return out
}
