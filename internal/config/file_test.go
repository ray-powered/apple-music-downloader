package config

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"amdl/configs"
)

func writeFullConfig(t *testing.T, path string, cfg Config) {
	t.Helper()
	if err := saveConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
}

func TestEnsureFileBootstrapsFromCombinedExample(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")

	if _, err := EnsureFile(path, []byte("nope: 1\n")); err == nil {
		t.Fatal("expected an error when the example is invalid")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("an invalid example left a config behind: %v", err)
	}

	example := "# retained until the first API rewrite\n" +
		"server:\n  listen: \"127.0.0.1:19999\"\n" +
		"download:\n  cover_format: \"png\"\n"
	boot, err := EnsureFile(path, []byte(example))
	if err != nil || !boot.Created {
		t.Fatalf("bootstrap = (%+v, %v), want created", boot, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != example {
		t.Fatalf("bootstrapped config is not the example's exact contents:\n%s", raw)
	}
	if info, err := os.Stat(path); err != nil {
		t.Fatalf("stat config: %v", err)
	} else if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("config permissions = %v; want 0600", info.Mode().Perm())
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.Listen != "127.0.0.1:19999" || cfg.Download.CoverFormat != "png" {
		t.Fatalf("bootstrapped values lost: %+v", cfg)
	}

	// Once present, config.yaml is not replaced from the example.
	if err := os.WriteFile(path, []byte("server:\n  listen: \"127.0.0.1:20000\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	boot, err = EnsureFile(path, []byte(example))
	if err != nil || boot.Created {
		t.Fatalf("second bootstrap = (%+v, %v), want no-op", boot, err)
	}
	if cfg, err := Load(path); err != nil || cfg.Server.Listen != "127.0.0.1:20000" {
		t.Fatalf("existing config overwritten: %+v, %v", cfg.Server, err)
	}
}

// A 1.x runtime.yaml next to config.yaml is neither merged nor moved: its
// values never reach the config, and the file is left for the operator.
func TestEnsureFileIgnoresLegacyRuntimeFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")
	runtimePath := filepath.Join(dir, "runtime.yaml")
	runtimeRaw := []byte("download:\n  cover_format: \"png\"\n")
	if err := os.WriteFile(runtimePath, runtimeRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	if boot, err := EnsureFile(configPath, []byte("download:\n  cover_format: \"jpg\"\n")); err != nil || !boot.Created {
		t.Fatalf("bootstrap = (%+v, %v), want created", boot, err)
	}
	cfg, err := Load(configPath)
	if err != nil || cfg.Download.CoverFormat != "jpg" {
		t.Fatalf("config = %q, %v; want the example's jpg, not runtime.yaml's png", cfg.Download.CoverFormat, err)
	}
	if got, err := os.ReadFile(runtimePath); err != nil || !reflect.DeepEqual(got, runtimeRaw) {
		t.Fatalf("runtime.yaml = %q, %v; want it untouched", got, err)
	}
	if matches, _ := filepath.Glob(runtimePath + "*.bak*"); len(matches) != 0 {
		t.Fatalf("unexpected backups %v", matches)
	}
}

func TestSaveConfigRoundTripUsesOwnerOnlyPermissions(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := Default()
	cfg.Server.Listen = "127.0.0.1:19999"
	cfg.Download.CoverFormat = "png"
	cfg.Download.QualityPriority = []string{"aac"}
	if err := saveConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(raw), "# Managed by the amdl backend") {
		t.Fatalf("saved config missing header:\n%s", raw)
	}
	if info, err := os.Stat(path); err != nil {
		t.Fatalf("stat saved config: %v", err)
	} else if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("saved config permissions = %v; want 0600", info.Mode().Perm())
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Server.Listen != cfg.Server.Listen || loaded.Download.CoverFormat != "png" || !reflect.DeepEqual(loaded.Download.QualityPriority, []string{"aac"}) {
		t.Fatalf("round trip lost fields: %+v", loaded)
	}
	second := filepath.Join(t.TempDir(), "config.yaml")
	if err := saveConfig(second, loaded); err != nil {
		t.Fatal(err)
	}
	again, _ := os.ReadFile(second)
	if string(raw) != string(again) {
		t.Fatalf("save is not stable across a load round trip:\n%s\n---\n%s", raw, again)
	}
}

func TestSaveConfigUsesRandomAtomicTempFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	victim := filepath.Join(dir, "victim.txt")
	if err := os.WriteFile(victim, []byte("do not overwrite"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, path+".tmp"); err != nil {
		// Standard Windows users may lack symlink privileges. A hard
		// link still detects truncation through the predictable name.
		if runtime.GOOS != "windows" {
			t.Fatal(err)
		}
		if err := os.Link(victim, path+".tmp"); err != nil {
			t.Fatal(err)
		}
	}
	if err := saveConfig(path, Default()); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(victim); err != nil || string(raw) != "do not overwrite" {
		t.Fatalf("fixed temp link target changed: %q, %v", raw, err)
	}
}

// A save writes the runtime and restart fields; file-only fields keep their
// value on disk, and only runtime fields reach the running snapshot.
func TestStoreUpdateAndSaveKeepsFileOnlyFieldsOnDisk(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.yaml")
	disk := Default()
	disk.Server.Listen = "127.0.0.1:19000"
	writeFullConfig(t, path, disk)

	running := disk
	running.Server.Listen = "127.0.0.1:18080"
	store := NewFileStore(running, path)
	replace := func(Config) (Config, error) {
		updated := running
		updated.Server.Listen = "127.0.0.1:17000"
		updated.Download.EmbedLyrics = false
		return updated, nil
	}
	if _, err := store.UpdateAndSave(replace); err != nil {
		t.Fatal(err)
	}
	if got := store.Get(); got.Server.Listen != "127.0.0.1:18080" || got.Download.EmbedLyrics {
		t.Fatalf("snapshot = listen %q, embed_lyrics %v; want the running listen and the new runtime value", got.Server.Listen, got.Download.EmbedLyrics)
	}
	persisted, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if persisted.Server.Listen != "127.0.0.1:19000" {
		t.Fatalf("file-only field was overwritten on save: %q", persisted.Server.Listen)
	}
	if persisted.Download.EmbedLyrics {
		t.Fatal("runtime field was not persisted")
	}

	mem := NewStore(running)
	if mem.Persistent() {
		t.Fatal("in-memory store must not report persistent")
	}
	if _, err := mem.UpdateAndSave(replace); err != nil || mem.Get().Download.EmbedLyrics {
		t.Fatalf("in-memory UpdateAndSave = %v, %+v", err, mem.Get())
	}
}

func TestStoreReloadAppliesOnlyRuntimeFieldsAndKeepsLastGoodSnapshot(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.yaml")
	base := Default()
	base.Catalog.Language = "en-US"
	base.Download.MaxRunningJobs = maxRunningJobsLimit
	writeFullConfig(t, path, base)
	store := NewFileStore(base, path)

	edited := base
	edited.Catalog.Language = "ja-JP"
	edited.Download.MaxRunningJobs = 1
	edited.Download.CoverFormat = "png"
	edited.Catalog.AlbumTrackURLMode = "album"
	edited.Logging.Level = "debug"
	writeFullConfig(t, path, edited)
	if err := store.Reload(); err != nil {
		t.Fatal(err)
	}
	got := store.Get()
	if got.Download.CoverFormat != "png" || got.Catalog.AlbumTrackURLMode != "album" || got.Logging.Level != "debug" {
		t.Fatalf("runtime edits not reloaded: %+v", got)
	}
	if got.Catalog.Language != "en-US" || got.Download.MaxRunningJobs != maxRunningJobsLimit {
		t.Fatalf("startup edits became live: lang=%q max_running_jobs=%d", got.Catalog.Language, got.Download.MaxRunningJobs)
	}

	if err := os.WriteFile(path, []byte("download: ["), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.Reload(); err == nil {
		t.Fatal("expected reload error for broken config")
	}
	if after := store.Get(); after.Download.CoverFormat != "png" || after.Catalog.Language != "en-US" {
		t.Fatalf("failed reload changed snapshot: %+v", after)
	}
	if err := NewStore(Default()).Reload(); err != nil {
		t.Fatalf("in-memory reload = %v", err)
	}
}

func TestStoreReloadResetsDeletedRuntimeKeysButNotStartupFields(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.yaml")
	base := Default()
	base.Server.Listen = "127.0.0.1:19999"
	base.Download.CoverFormat = "png"
	writeFullConfig(t, path, base)
	store := NewFileStore(base, path)

	// A sparse file models a user deleting runtime keys. Load supplies their
	// defaults, while the restart and file-only fields remain the process-start snapshot.
	if err := os.WriteFile(path, []byte("server:\n  listen: \"127.0.0.1:20000\"\nlogging:\n  level: \"warn\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.Reload(); err != nil {
		t.Fatal(err)
	}
	got := store.Get()
	if got.Server.Listen != "127.0.0.1:19999" || got.Logging.Level != "warn" {
		t.Fatalf("reload field selection wrong: %+v", got)
	}
	if got.Download.CoverFormat != Default().Download.CoverFormat {
		t.Fatalf("deleted runtime key = %q, want default", got.Download.CoverFormat)
	}
}

// PUT re-reads the file before applying its patch: a hand edit made since the
// last reload survives (runtime fields become live, restart and file-only fields stay
// pending on disk) instead of being overwritten by the stale snapshot.
func TestStoreUpdateAndSaveKeepsHandEditsMadeSinceLastReload(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.yaml")
	base := Default()
	writeFullConfig(t, path, base)
	store := NewFileStore(base, path)

	diskEdit := base
	diskEdit.Server.Listen = "127.0.0.1:19999"
	diskEdit.Download.CoverFormat = "png"
	writeFullConfig(t, path, diskEdit)
	var seen Config
	updated, err := store.UpdateAndSave(func(current Config) (Config, error) {
		seen = current
		current.Download.EmbedCover = false
		return current, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen.Download.CoverFormat != "png" {
		t.Fatalf("mutate saw cover_format %q, want the hand-edited png", seen.Download.CoverFormat)
	}
	if updated.Download.CoverFormat != "png" || updated.Download.EmbedCover || store.Get().Download.CoverFormat != "png" {
		t.Fatalf("live config = %+v, want hand edit plus patch", store.Get().Download)
	}
	persisted, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if persisted.Download.CoverFormat != "png" || persisted.Download.EmbedCover {
		t.Fatalf("persisted runtime fields = %+v, want hand edit plus patch", persisted.Download)
	}
	if persisted.Server.Listen != "127.0.0.1:19999" {
		t.Fatalf("pending file-only edit lost: %q", persisted.Server.Listen)
	}
	if store.Get().Server.Listen != base.Server.Listen {
		t.Fatalf("pending file-only edit became live: %q", store.Get().Server.Listen)
	}
	// The answer carries the saved file-only value too, so PendingRestart
	// names it the way it does after Saved.
	if updated.Server.Listen != "127.0.0.1:19999" || !slices.Contains(store.PendingRestart(updated), "server.listen") {
		t.Fatalf("answer's listen = %q, pending %v; want the hand edit named", updated.Server.Listen, store.PendingRestart(updated))
	}
}

// An invalid hand edit makes PUT fail before mutate runs, leaving the file
// (so the operator can fix it) and the running snapshot as they were.
func TestStoreUpdateAndSaveRejectsInvalidFileWithoutChanges(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.yaml")
	store := NewFileStore(Default(), path)
	broken := []byte("download:\n  cover_format: webp\n")
	if err := os.WriteFile(path, broken, 0o600); err != nil {
		t.Fatal(err)
	}
	called := false
	_, err := store.UpdateAndSave(func(current Config) (Config, error) {
		called = true
		return current, nil
	})
	if err == nil || !strings.Contains(err.Error(), "cover_format") || called {
		t.Fatalf("UpdateAndSave = %v (mutate called: %v), want cover_format error before mutate", err, called)
	}
	if got, _ := os.ReadFile(path); !reflect.DeepEqual(got, broken) {
		t.Fatalf("file changed to:\n%s", got)
	}
	if got := store.Get().Download.CoverFormat; got != Default().Download.CoverFormat {
		t.Fatalf("snapshot cover_format = %q", got)
	}
}

func TestStoreUpdateAndSaveRecreatesMissingFile(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.yaml")
	store := NewFileStore(Default(), path)
	if _, err := store.UpdateAndSave(func(current Config) (Config, error) {
		current.Download.CoverFormat = "png"
		return current, nil
	}); err != nil {
		t.Fatal(err)
	}
	persisted, err := Load(path)
	if err != nil || persisted.Download.CoverFormat != "png" {
		t.Fatalf("recreated file = %q, %v", persisted.Download.CoverFormat, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := store.Reload(); err == nil {
		t.Fatal("Reload of a missing file must report an error")
	}
	if got := store.Get().Download.CoverFormat; got != "png" {
		t.Fatalf("failed reload changed snapshot: %q", got)
	}
}

func TestStoreConcurrentUpdatesMergeSerially(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeFullConfig(t, path, Default())
	store := NewFileStore(Default(), path)
	firstEntered := make(chan struct{})
	releaseFirst := make(chan struct{})
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, err := store.UpdateAndSave(func(current Config) (Config, error) {
			close(firstEntered)
			<-releaseFirst
			current.Download.CoverFormat = "png"
			return current, nil
		})
		errs <- err
	}()
	<-firstEntered
	go func() {
		defer wg.Done()
		_, err := store.UpdateAndSave(func(current Config) (Config, error) {
			current.Download.EmbedCover = false
			return current, nil
		})
		errs <- err
	}()
	close(releaseFirst)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	got := store.Get()
	if got.Download.CoverFormat != "png" || got.Download.EmbedCover {
		t.Fatalf("concurrent update lost in memory: %+v", got.Download)
	}
	persisted, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if persisted.Download.CoverFormat != "png" || persisted.Download.EmbedCover {
		t.Fatalf("concurrent update lost on disk: %+v", persisted.Download)
	}
}

func TestStoreUpdateErrorLeavesSnapshotAndFileUntouched(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeFullConfig(t, path, Default())
	before, _ := os.ReadFile(path)
	store := NewFileStore(Default(), path)
	wantErr := os.ErrInvalid
	if _, err := store.UpdateAndSave(func(current Config) (Config, error) {
		current.Download.CoverFormat = "png"
		return current, wantErr
	}); err != wantErr {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
	after, _ := os.ReadFile(path)
	if !reflect.DeepEqual(before, after) || store.Get().Download.CoverFormat != Default().Download.CoverFormat {
		t.Fatal("failed update changed snapshot or file")
	}
}

// examplePath is the committed example, which configs.Example embeds.
const examplePath = "../../configs/config.example.yaml"

// The embedded example is the shipped file and creates a config that loads.
func TestEnsureFileFromEmbeddedExample(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "configs", "config.yaml")
	if boot, err := EnsureFile(path, configs.Example); err != nil || !boot.Created {
		t.Fatalf("bootstrap = (%+v, %v), want created", boot, err)
	}
	onDisk, err := os.ReadFile(examplePath)
	if err != nil {
		t.Fatal(err)
	}
	if written, err := os.ReadFile(path); err != nil || string(written) != string(onDisk) {
		t.Fatalf("created config differs from %s (%v)", examplePath, err)
	}
	if _, err := Load(path); err != nil {
		t.Fatalf("Load(created config) = %v", err)
	}
}

func TestWriteFileAtomicCreatesPrivateTempAtomically(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dst := filepath.Join(dir, "config.yaml")

	var createCalls int
	err := writeFileAtomicWithCreate(dst, []byte("wrapper:\n  token: secret\n"), 0o600, func(d, pattern string) (*os.File, error) {
		createCalls++
		return os.CreateTemp(d, pattern)
	})
	if err != nil {
		t.Fatalf("writeFileAtomicWithCreate(0600): %v", err)
	}
	if createCalls != 1 {
		t.Fatalf("createCalls = %d, want 1 for private mode 0600", createCalls)
	}

	// Non-private mode must skip owner-only private temp creation.
	var publicCalls int
	if err := writeFileAtomicWithCreate(filepath.Join(dir, "public.txt"), []byte("ok"), 0o644, func(d, pattern string) (*os.File, error) {
		publicCalls++
		return os.CreateTemp(d, pattern)
	}); err != nil {
		t.Fatalf("writeFileAtomicWithCreate(0644): %v", err)
	}
	if publicCalls != 0 {
		t.Fatalf("publicCalls = %d, want 0 for mode 0644", publicCalls)
	}

	// Private temp creation failure must abort without touching target.
	wantErr := os.ErrPermission
	if err := writeFileAtomicWithCreate(dst, []byte("overwritten"), 0o600, func(string, string) (*os.File, error) {
		return nil, wantErr
	}); err != wantErr {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
	if raw, err := os.ReadFile(dst); err != nil || !strings.Contains(string(raw), "secret") {
		t.Fatalf("config changed on private temp creation failure: %q, %v", raw, err)
	}
}
