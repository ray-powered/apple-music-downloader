package ui

import (
	"regexp"
	"strings"

	"amdl/apps/desktop/internal/region"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/config"
)

// fieldKind is how a key is edited.
type fieldKind int

const (
	fieldSwitch fieldKind = iota
	fieldSelect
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
	// fieldTags shows enabled tags and stores the exclusions.
	fieldTags
	fieldALACBroken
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

// configField is one runtime key in Settings.
type configField struct {
	key, section, group string
	kind                fieldKind
	labelFn, helpFn     func() string
	// helpValFn returns dynamic help copy based on the field's current value.
	helpValFn func(v any) string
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

func (f *configField) Label() string {
	if f.labelFn != nil {
		return f.labelFn()
	}
	return f.key
}

func (f *configField) Help() string {
	if f.helpFn != nil {
		return f.helpFn()
	}
	return ""
}

func (f *configField) Hint() string {
	if f.hintFn != nil {
		return f.hintFn()
	}
	return ""
}

func (f *configField) Unit() string {
	if f.unitFn != nil {
		return f.unitFn()
	}
	return f.unit
}

func fieldGroupLabel(g string) string {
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
		if key == alacBrokenTagName {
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

var configFields = []configField{
	// Shown only while no account is known (fieldHidden).
	{key: "catalog.default_storefront", section: "account", group: "Catalog", kind: fieldSelect, labelFn: locales.FieldStorefrontLabel,
		options: []option{
			storefrontOption("cn"),
			storefrontOption("us"),
			storefrontOption("jp"),
			storefrontOption("gb"),
			storefrontOption("hk"),
			storefrontOption("tw"),
		},
		custom: true, pattern: regexp.MustCompile(`^[a-z]{2}$`), hintFn: locales.FieldStorefrontHint, placeholder: "de"},
	{key: "catalog.language", section: "account", group: "Catalog", kind: fieldSelect, labelFn: locales.FieldCatalogLangLabel,
		options: []option{
			{value: "", labelFn: locales.FieldCatalogLangFollowStorefront},
			{value: "zh-Hans_CN", labelFn: locales.FieldCatalogLangZhHans},
			{value: "en-US", labelFn: locales.FieldCatalogLangEnUS},
			{value: "ja-JP", labelFn: locales.FieldCatalogLangJaJP},
			{value: "zh-Hant_TW", labelFn: locales.FieldCatalogLangZhHant},
		},
		custom: true, pattern: regexp.MustCompile(`^[A-Za-z]{2,3}([-_][A-Za-z0-9]+)*$`), hintFn: locales.FieldCatalogLangHint, placeholder: "ko-KR"},
	{key: "wrapper.enabled", section: "account", group: "Remote wrapper", kind: fieldSwitch, labelFn: locales.FieldWrapperEnabledLabel},
	{key: "wrapper.address", section: "account", group: "Remote wrapper", kind: fieldText, labelFn: locales.FieldWrapperAddressLabel,
		placeholder: "https://wrapper.example.com", probeTarget: "remote_wrapper"},
	{key: "wrapper.token", section: "account", group: "Remote wrapper", kind: fieldToken, labelFn: locales.FieldRemoteWrapperTokenLabel},
	{key: "wrapper.max_requests_per_second", section: "account", group: "Remote wrapper", kind: fieldNumber, labelFn: locales.FieldWrapperRateLimitLabel,
		helpFn: locales.FieldWrapperRateLimitHelp, min: 0, max: 1000, unitFn: locales.FieldUnitReqPerSec},

	{key: "download.quality_priority", section: "quality", kind: fieldList, labelFn: locales.FieldQualityPriorityLabel,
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
	{key: "download.codec_alternative", section: "quality", kind: fieldSwitch, labelFn: locales.FieldCodecAltLabel},
	{key: "download.alac_max_sample_rate", section: "quality", group: "Lossless", kind: fieldSelect, labelFn: locales.FieldALACRateLabel,
		options: []option{
			{value: 44100.0, label: "44.1 kHz"}, {value: 48000.0, label: "48 kHz"}, {value: 88200.0, label: "88.2 kHz"},
			{value: 96000.0, label: "96 kHz"}, {value: 176400.0, label: "176.4 kHz"}, {value: 192000.0, label: "192 kHz"},
		}},
	{key: "download.alac_max_bit_depth", section: "quality", group: "Lossless", kind: fieldSelect, labelFn: locales.FieldALACDepthLabel,
		options: []option{{value: 16.0, label: "16-bit"}, {value: 24.0, label: "24-bit"}}},
	{key: "download.lossless_format", section: "quality", group: "Lossless", kind: fieldSelect, labelFn: locales.FieldLosslessFormatLabel,
		options: []option{
			{value: "alac", labelFn: locales.FieldOptLosslessALAC},
			{value: "flac", labelFn: locales.FieldOptLosslessFLAC},
		}},
	{key: "download.check_integrity", section: "quality", group: "Integrity", kind: fieldSwitch, labelFn: locales.FieldCheckIntegrityLabel,
		helpFn: locales.FieldCheckIntegrityHelp},
	{key: "download.alac_escape_repair", section: "quality", group: "Integrity", kind: fieldSelect, labelFn: locales.FieldALACEscapeRepairLabel,
		helpValFn: func(v any) string {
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
	{key: "download.alac_repair_remote_url", section: "quality", group: "Integrity", kind: fieldText,
		labelFn: locales.FieldALACRepairRemoteURLLabel, helpFn: locales.FieldALACRepairRemoteURLHelp,
		placeholder: "https://repair.amdl.dev", probeTarget: "alac_repair_remote"},
	{key: "download.alac_repair_remote_token", section: "quality", group: "Integrity", kind: fieldToken,
		labelFn: locales.FieldALACRepairRemoteTokenLabel, helpFn: locales.FieldALACRepairRemoteTokenHelp},
	{key: "download.alac_repair_remote_mark", section: "quality", group: "Integrity", kind: fieldSelect,
		labelFn: locales.FieldALACRepairMarkLabel,
		helpValFn: func(v any) string {
			if uikit.ValueText(v) == "clear" {
				return locales.FieldALACRepairMarkHelpClear()
			}
			return locales.FieldALACRepairMarkHelpRepaired()
		},
		options: []option{
			{value: "repaired", labelFn: locales.FieldOptALACRepairMarkRepaired},
			{value: "clear", labelFn: locales.FieldOptALACRepairMarkClear},
		}},
	{key: disabledTagsConfigKey, section: "quality", group: "Integrity", kind: fieldALACBroken,
		labelFn: locales.FieldALACBrokenLabel},
	{key: "download.replaygain", section: "quality", group: "Loudness", kind: fieldSelect, labelFn: locales.FieldReplayGainLabel,
		helpValFn: func(v any) string {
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
	{key: "download.music_video_quality", section: "music_video", group: "VideoQuality", kind: fieldSelect, labelFn: locales.FieldMVQualityLabel,
		options: []option{
			{value: "2160p", labelFn: locales.FieldOptMV2160p},
			{value: "1080p", label: "1080p HD"},
			{value: "720p", label: "720p HD"},
			{value: "480p", label: "480p SD"},
			{value: "sd", label: "SD"},
		}},
	{key: "download.music_video_codec", section: "music_video", group: "VideoQuality", kind: fieldSelect, labelFn: locales.FieldMVCodecLabel,
		options: []option{
			{value: "hevc", labelFn: locales.FieldOptMVHEVC},
			{value: "h264", labelFn: locales.FieldOptMVH264},
		}},
	{key: "download.music_video_dynamic_range", section: "music_video", group: "VideoQuality", kind: fieldSelect, labelFn: locales.FieldMVRangeLabel,
		options: []option{
			{value: "hdr", labelFn: locales.FieldOptMVRangeHDR},
			{value: "dv", labelFn: locales.FieldOptMVRangeDV},
			{value: "sdr", labelFn: locales.FieldOptMVRangeSDR},
		}},
	{key: "download.music_video_audio", section: "music_video", group: "VideoQuality", kind: fieldSelect, labelFn: locales.FieldMVAudioLabel,
		options: []option{
			{value: "aac", labelFn: locales.FieldOptMVAudioAAC},
			{value: "atmos", labelFn: locales.FieldOptMVAudioAtmos},
			{value: "ac3", labelFn: locales.FieldOptMVAudioAC3},
		}},
	{key: "download.music_video_embed_subtitles", section: "music_video", group: "MVSubtitles", kind: fieldSwitch, labelFn: locales.FieldMVEmbedSubtitlesLabel},
	{key: "download.music_video_subtitle_files", section: "music_video", group: "MVSubtitles", kind: fieldSet, labelFn: locales.FieldMVSubtitleFilesLabel,
		options: []option{
			{value: "srt", labelFn: locales.FieldMVSubtitleSRT},
			{value: "vtt", labelFn: locales.FieldMVSubtitleVTT},
		}},
	{key: "download.music_video_path_format", section: "music_video", group: "File names", kind: fieldTemplate, confirm: true, labelFn: locales.FieldMusicVideoPathLabel},

	{key: "download.downloads_dir", section: "files", kind: fieldPath, confirm: true, labelFn: locales.FieldDownloadsDirLabel},
	{key: "download.temp_dir", section: "files", kind: fieldPath, labelFn: locales.FieldTempDirLabel},
	{key: "download.overwrite_existing", section: "files", kind: fieldSwitch, labelFn: locales.FieldOverwriteLabel},
	{key: "download.library_path_format", section: "files", group: "File names", kind: fieldTemplate, confirm: true, labelFn: locales.FieldLibraryPathLabel,
		helpFn: locales.FieldLibraryPathHelp},
	{key: "download.playlist_path_format", section: "files", group: "File names", kind: fieldTemplate, confirm: true, labelFn: locales.FieldPlaylistPathLabel,
		helpFn: locales.FieldPlaylistPathHelp},
	{key: "download.station_path_format", section: "files", group: "File names", kind: fieldTemplate, confirm: true, labelFn: locales.FieldStationPathLabel,
		helpFn: locales.FieldStationPathHelp},
	{key: "download.disc_folder_format", section: "files", group: "File names", kind: fieldSelect, labelFn: locales.FieldDiscFolderLabel,
		options: []option{
			{value: "", labelFn: locales.StatusOff}, {value: "CD{DiscNumber}", label: "CD1"}, {value: "Disc {DiscNumber}", label: "Disc 1"},
			{value: "CD{DiscNumber:02d}", label: "CD01"}, {value: "Disc {DiscNumber:02d}", label: "Disc 01"},
		}, custom: true, hintFn: locales.FieldDiscFolderHint, placeholder: "CD{DiscNumber}"},

	{key: disabledTagsConfigKey, section: "files", group: "Tags", kind: fieldTags, labelFn: locales.FieldTagsLabel,
		helpFn: locales.FieldTagsHelp, options: tagOptions()},

	{key: "download.cover_size", section: "lyrics_artwork", group: "Artwork", kind: fieldSelect, labelFn: locales.FieldCoverSizeLabel,
		options: []option{
			{value: config.CoverSizeOriginal, labelFn: locales.FieldOptCoverSizeOriginal},
			{value: "5000x5000", label: "5000 px"}, {value: "3000x3000", label: "3000 px"}, {value: "1400x1400", label: "1400 px"},
			{value: "600x600", label: "600 px"}, {value: "300x300", label: "300 px"},
		}, custom: true, normalize: config.NormalizeCoverSize, formatCustom: formatCustomCoverSize, unit: "px",
		hintFn: locales.FieldCoverSizeHint, placeholder: "2000 / 1200×800"},
	{key: "download.cover_format", section: "lyrics_artwork", group: "Artwork", kind: fieldSelect, labelFn: locales.FieldCoverFormatLabel,
		options: []option{
			{value: "jpg", label: "JPEG (.jpg)"},
			{value: config.CoverFormatJPG100, label: "JPEG 100% (.jpg)"},
			{value: "jpeg", label: "JPEG (.jpeg)"},
			{value: "png", label: "PNG (.png)"},
		}},
	{key: "download.embed_cover", section: "lyrics_artwork", group: "Artwork", kind: fieldSwitch, labelFn: locales.FieldEmbedCoverLabel},
	{key: "download.embed_cover_size", section: "lyrics_artwork", group: "Artwork", kind: fieldSelect, labelFn: locales.FieldEmbedCoverSizeLabel,
		options: []option{
			{value: "", labelFn: locales.FieldOptSameAsCover},
			{value: config.CoverSizeOriginal, labelFn: locales.FieldOptCoverSizeOriginal},
			{value: "5000x5000", label: "5000 px"}, {value: "3000x3000", label: "3000 px"}, {value: "1400x1400", label: "1400 px"},
			{value: "600x600", label: "600 px"}, {value: "300x300", label: "300 px"},
		}, custom: true, normalize: config.NormalizeCoverSize, formatCustom: formatCustomCoverSize, unit: "px",
		hintFn: locales.FieldCoverSizeHint, placeholder: "2000 / 1200×800"},
	{key: "download.embed_cover_format", section: "lyrics_artwork", group: "Artwork", kind: fieldSelect, labelFn: locales.FieldEmbedCoverFormatLabel,
		options: []option{
			{value: "", labelFn: locales.FieldOptSameAsCover},
			{value: "jpg", label: "JPEG (.jpg)"},
			{value: config.CoverFormatJPG100, label: "JPEG 100% (.jpg)"},
			{value: "jpeg", label: "JPEG (.jpeg)"},
			{value: "png", label: "PNG (.png)"},
		}},
	{key: "download.save_album_cover", section: "lyrics_artwork", group: "CoverFiles", kind: fieldSwitch, labelFn: locales.FieldSaveAlbumCoverLabel},
	{key: "download.save_artist_cover", section: "lyrics_artwork", group: "CoverFiles", kind: fieldSwitch, labelFn: locales.FieldSaveArtistCoverLabel},
	{key: "download.save_playlist_cover", section: "lyrics_artwork", group: "CoverFiles", kind: fieldSwitch, labelFn: locales.FieldSavePlaylistCoverLabel},
	{key: "catalog.motion_artwork_enabled", section: "lyrics_artwork", group: "Motion", kind: fieldSwitch, labelFn: locales.FieldMotionArtworkLabel},
	{key: "download.motion_cover_files", section: "lyrics_artwork", group: "Motion", kind: fieldSet, labelFn: locales.FieldMotionCoverFilesLabel,
		options: []option{
			{value: "square", labelFn: locales.FieldOptMotionSquare},
			{value: "tall", labelFn: locales.FieldOptMotionTall},
		}},
	{key: "download.motion_cover_quality", section: "lyrics_artwork", group: "Motion", kind: fieldSelect, labelFn: locales.FieldMotionCoverQualityLabel,
		options: []option{
			{value: "hevc", labelFn: locales.FieldOptMotionHEVC},
			{value: "h264", labelFn: locales.FieldOptMotionH264},
			{value: "balanced", labelFn: locales.FieldOptMotionBalanced},
		}},
	{key: "download.embed_lyrics", section: "lyrics_artwork", group: "Lyrics", kind: fieldSwitch, labelFn: locales.FieldEmbedLyricsLabel},
	{key: "download.lyrics_timing", section: "lyrics_artwork", group: "Lyrics", kind: fieldSelect, labelFn: locales.FieldLyricsTimingLabel,
		options: []option{{value: "line", labelFn: locales.FieldOptLineByLine}, {value: "word", labelFn: locales.FieldOptWordByWord}}},
	{key: "download.lyrics_extras", section: "lyrics_artwork", group: "Lyrics", kind: fieldSelect, labelFn: locales.FieldLyricsExtrasLabel,
		options: []option{
			{value: []string{}, labelFn: locales.StatusNone},
			{value: []string{"translation"}, labelFn: locales.FieldOptTranslation},
			{value: []string{"pronunciation"}, labelFn: locales.FieldOptRomanization},
			{value: []string{"translation", "pronunciation"}, labelFn: locales.FieldOptBothLyricsExtras},
		}},
	{key: "download.lyrics_files", section: "lyrics_artwork", group: "Lyrics", kind: fieldSet, labelFn: locales.FieldLyricsFilesLabel,
		options: []option{{value: "lrc", labelFn: locales.FieldLyricsLRC}, {value: "ttml", labelFn: locales.FieldLyricsTTML}}},
	{key: "download.lyrics_file_timing", section: "lyrics_artwork", group: "Lyrics", kind: fieldSelect, labelFn: locales.FieldLyricsTiming,
		options: []option{
			{value: "", labelFn: locales.FieldOptFollowLyrics},
			{value: "line", labelFn: locales.FieldOptLineByLine},
			{value: "word", labelFn: locales.FieldOptWordByWord},
		}},
	{key: "download.lyrics_file_extras", section: "lyrics_artwork", group: "Lyrics", kind: fieldSelect, labelFn: locales.FieldLyricsExtras,
		options: []option{
			{value: "", labelFn: locales.FieldOptFollowLyrics},
			{value: "none", labelFn: locales.StatusNone},
			{value: "translation", labelFn: locales.FieldOptTranslation},
			{value: "pronunciation", labelFn: locales.FieldOptRomanization},
			{value: "both", labelFn: locales.FieldOptBothLyricsExtras},
		}},

	{key: "catalog.album_track_url_mode", section: "jobs", group: "Behavior", kind: fieldSelect, labelFn: locales.FieldAlbumTrackModeLabel,
		options: []option{
			{value: "song", labelFn: locales.FieldOptTrackOnly},
			{value: "album", labelFn: locales.FieldOptWholeAlbum},
		}},
	{key: "download.radio_duration_seconds", section: "jobs", group: "Behavior", kind: fieldNumber, labelFn: locales.FieldRadioDuration,
		helpFn: locales.FieldRadioDefault, min: 0, max: 3600, unitFn: locales.FieldUnitSeconds},
	{key: "download.max_running_jobs", section: "jobs", group: "Parallel", kind: fieldNumber, labelFn: locales.FieldMaxJobsLabel,
		min: 1, max: 32},
	{key: "download.max_parallel_downloads", section: "jobs", group: "Parallel", kind: fieldNumber, labelFn: locales.FieldMaxParallelDownloadsLabel,
		min: 1, max: 64},
	{key: "catalog.max_parallel_requests", section: "jobs", group: "Parallel", kind: fieldNumber, labelFn: locales.FieldMaxParallelRequestsLabel,
		min: 1, max: 64},
	{key: "download.max_attempts", section: "jobs", group: "Failure", kind: fieldNumber, labelFn: locales.FieldMaxAttemptsLabel,
		min: 1, max: 10},
	{key: "download.give_up_after_runs", section: "jobs", group: "Failure", kind: fieldNumber, labelFn: locales.FieldGiveUpRunsLabel,
		helpFn: locales.FieldGiveUpRunsHelp, min: 0, max: 20, unitFn: locales.FieldUnitRuns},
	{key: mediaCDNAutoKey, section: "network", kind: fieldSwitch,
		labelFn: locales.FieldMediaCDNAutoLabel, helpFn: locales.FieldMediaCDNAutoHelp},
	{key: "download.media_cdn_ip", section: "network", kind: fieldText, labelFn: locales.FieldMediaCDNIPLabel,
		helpFn: locales.FieldMediaCDNIPHelp, placeholder: "17.253.85.134", probeTarget: "media_cdn_ip"},
	{key: "catalog.proxy", section: "network", kind: fieldText, labelFn: locales.FieldCatalogProxyLabel,
		helpFn: locales.FieldCatalogProxyHelp, placeholder: "socks5://127.0.0.1:40000", probeTarget: "catalog_proxy"},

	{key: "library_sync.enabled", section: "library_sync", group: "AutoDownload", kind: fieldSwitch, labelFn: locales.FieldLibrarySyncEnabledLabel,
		helpFn: locales.FieldLibrarySyncEnabledHelp},
	{key: "library_sync.interval_minutes", section: "library_sync", group: "AutoDownload", kind: fieldNumber, labelFn: locales.FieldLibrarySyncIntervalLabel,
		min: 1, max: 1440, unitFn: locales.FieldUnitMin},
	{key: "apple_library.sync_interval_minutes", section: "library_sync", group: "Library", kind: fieldNumber, labelFn: locales.FieldAppleSyncIntervalLabel,
		min: 0, max: 1440, unitFn: locales.FieldUnitMin},
	{key: "apple_library.full_sync_hours", section: "library_sync", group: "Library", kind: fieldNumber, labelFn: locales.FieldAppleFullSyncLabel,
		min: 0, max: 720, unitFn: locales.FieldUnitHour},

	{key: "logging.level", section: "logging", kind: fieldSelect, labelFn: locales.FieldLogLevelLabel,
		options: []option{
			{value: "debug", labelFn: locales.FieldLogLevelDebug},
			{value: "info", labelFn: locales.FieldLogLevelInfo},
			{value: "warn", labelFn: locales.FieldLogLevelWarn},
			{value: "error", labelFn: locales.FieldLogLevelError},
		}},
}

// fieldsOf are the section's fields, in order.
func fieldsOf(section string) []*configField {
	var out []*configField
	for i := range configFields {
		if configFields[i].section == section {
			out = append(out, &configFields[i])
		}
	}
	return out
}
