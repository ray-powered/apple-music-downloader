package settings

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"gopkg.in/yaml.v3"

	"amdl/internal/api"
)

func TestSettingsFieldsCoverRuntimeConfig(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	type schema struct {
		Properties map[string]schema `yaml:"properties"`
	}
	var doc struct {
		Components struct {
			Schemas map[string]schema `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(api.OpenAPI, &doc); err != nil {
		t.Fatal(err)
	}
	api := map[string]bool{}
	for section, body := range doc.Components.Schemas["RuntimeConfig"].Properties {
		for name := range body.Properties {
			api[section+"."+name] = true
		}
	}
	if len(api) < 30 {
		t.Fatalf("RuntimeConfig has only %d keys; the schema walk is broken", len(api))
	}
	sections := map[string]bool{}
	for _, group := range SettingsNav {
		for _, p := range group.Pages {
			sections[p.Id] = true
		}
	}
	shown := map[string]bool{}
	for _, f := range ConfigFields {
		if !api[f.Key] {
			t.Errorf("Settings edits %s, which GET /api/v1/config does not return", f.Key)
		}
		if !sections[f.section] {
			t.Errorf("%s is in section %q, which the navigation does not list", f.Key, f.section)
		}
		shown[f.Key] = true
	}
	// Former settings managed by processing rules keep a legacy read key.
	shown["download.artist_separator"] = true
	// Managed via the 4-option ALAC frame repair mode dropdown in integritySettings.
	shown["download.alac_repair_remote_enabled"] = true
	// Internal/developer tuning keys remain configurable in
	// config.yaml / CLI / API but are intentionally hidden from the UI.
	for _, hidden := range []string{
		"wrapper.timeout_seconds",
		"catalog.token_cache_ttl_hours",
		"download.alac_repair_remote_timeout_seconds",
		"download.flac_compression_level",
		"download.progress_event_interval_ms",
		"logging.access_log",
		"logging.console",
		"logging.buffer_size",
		"simulate.enabled",
		"simulate.min_speed_kbps",
		"simulate.max_speed_kbps",
	} {
		shown[hidden] = true
	}
	for key := range api {
		if !shown[key] {
			t.Errorf("Settings has no field for the runtime key %s", key)
		}
	}
}

func TestLoginErrorPartsCleansRedundantPrefixes(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		code       string
		reason     string
		wantDetail string
	}{
		{
			name:       "wrapped store rejection strips boilerplate prefixes",
			code:       "authentication_failed",
			reason:     "authentication failed: amcore: authentication failed: auth: store authentication rejected: failure -5000, errorCode -22406",
			wantDetail: "auth: store authentication rejected: failure -5000, errorCode -22406",
		},
		{
			name:       "bare sentinel produces no redundant detail",
			code:       "authentication_failed",
			reason:     "authentication failed: amcore: authentication failed",
			wantDetail: "",
		},
		{
			name:       "tls or network failure preserved under authentication_failed",
			code:       "authentication_failed",
			reason:     "authentication failed: amcore: authentication failed: auth: load bag: dial tcp: no such host",
			wantDetail: "auth: load bag: dial tcp: no such host",
		},
		{
			name:       "wrapper_unavailable hides generic sentinel and keeps dial detail",
			code:       "wrapper_unavailable",
			reason:     "dial tcp 127.0.0.1:20020: connect: connection refused",
			wantDetail: "dial tcp 127.0.0.1:20020: connect: connection refused",
		},
		{
			name:       "wrapper_unavailable generic sentinel has empty detail",
			code:       "wrapper_unavailable",
			reason:     "native Apple Music engine unavailable",
			wantDetail: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			summary, detail := loginErrorParts(tc.code, tc.reason)
			if summary == "" {
				t.Fatalf("loginErrorParts(%q, %q) returned empty summary", tc.code, tc.reason)
			}
			if detail != tc.wantDetail {
				t.Errorf("loginErrorParts(%q, %q) detail = %q, want %q", tc.code, tc.reason, detail, tc.wantDetail)
			}
		})
	}
}

func TestTemplatePreviewTagAndCollectionIDs(t *testing.T) {
	t.Parallel()
	if got := templatePreview("download.library_path_format", "library/{AlbumArtist}/{AlbumName} {Tag}/{SongNumber:02d}. {SongName} {Tag}", "alac"); got != "library/Frank Ocean/Blonde [M] [E]/01. Nikes [M] [E].m4a" {
		t.Fatalf("library {Tag} preview = %q", got)
	}
	if got := templatePreview("download.playlist_path_format", "playlists/{PlaylistName} ({PlaylistId})/{SongNumber:02d}. {SongName}", "alac"); got != "playlists/Summer Mix (pl.u-sample)/01. Nikes.m4a" {
		t.Fatalf("playlist {PlaylistId} preview = %q", got)
	}
	if got := templatePreview("download.station_path_format", "stations/{StationName} ({StationId})/{SongNumber:02d}. {SongName}", "alac"); got != "stations/Frank Ocean Radio (ra.sample)/01. Nikes.m4a" {
		t.Fatalf("station {StationId} preview = %q", got)
	}
	if got := templatePreview("download.library_path_format", "{UrlArtistName}/{AlbumName}/{SongNumber:02d}. {SongName}", "alac"); got != "{UrlArtistName}/Blonde/01. Nikes.m4a" {
		t.Fatalf("retired {UrlArtistName} preview = %q", got)
	}
}
