# Configuration

> Type: reference

Runtime configuration and webhooks live in **SQLite (`amdl.db`)** as the single source of truth (`runtime_config`, `webhook_hooks`, and `config_meta` tables). A fresh install starts with zero YAML files required.

[`configs/config.example.yaml`](../configs/config.example.yaml) is built into the binary (`configs#Example`) as the living **reference documentation** — allowed enum values, units, defaults and template variables are written into its comments, key by key.

## Precedence and override layers

When resolving configuration at startup (and on `POST /api/v1/config/reload`), AMDL merges five layers from highest to lowest priority:

1. **CLI flags**: `--listen` (`server.listen`), `--db` (`database.path`).
2. **Environment variables**: `AMDL_<SECTION>_<KEY>` (for example `AMDL_CATALOG_PROXY`, `AMDL_SERVER_LISTEN`, `AMDL_DATABASE_PATH`, `AMDL_DOWNLOAD_DOWNLOADS_DIR`). Every active `AMDL_*` override is logged at startup (`info`), and unrecognized `AMDL_*` variables emit a startup warning.
3. **Optional partial `config.yaml`**: selected by `--config` or `AMDL_CONFIG` (default `configs/config.yaml`). Only keys **explicitly written** in the file override SQLite.
4. **SQLite `amdl.db` (`runtime_config`)**: updated by `PUT /api/v1/config` (Settings in the Web Console, Desktop app, CLI, and MCP).
5. **Built-in defaults**: every value documented in [`configs/config.example.yaml`](../configs/config.example.yaml).

Any key set by a higher layer (`file`, `env`, or `cli`) is **locked** against API edits: `GET /api/v1/config` reports it in `locked_keys` (map of dotted key → source), UI fields show a lock badge with the source, and `PUT /api/v1/config` rejects changes to its value with `422 config_key_not_mutable` (with `details.keys` and `details.locked_by`).

## Defaults

Any key absent from `amdl.db` and higher override layers takes the value `configs/config.example.yaml` sets, so defaults can evolve cleanly across versions. Tests in `internal/config` hold `Default()` equal to the example and every `Default:` note in its comments equal to `Default()`.

Unknown keys in `config.yaml` fail startup with an error naming each one; keys removed in 2.0 are listed in [Upgrading to 2.0](upgrading-to-2.0.md#config-and-environment). Retired keys from earlier 2.x releases (`wrapper.data_dir`, `wrapper.login_timeout_seconds`, `tools.ffmpeg`, `catalog.media_user_token`, `download.force_overwrite`, `download.integrity_mode`) are dropped automatically at startup with a warning (`internal/config#RetiredKeys`); legacy `"aac-lc"` in `download.quality_priority` is migrated to `"aac"` on load. Other removed keys such as `download.max_parallel_tracks` (replaced by the process-wide pools in [download-pipeline.md](download-pipeline.md#concurrency)) still fail startup.

If you override `download.downloads_dir` or `download.temp_dir`, specify a nonblank path.
Remove the override to use the value from the next configuration layer.

## Runtime, restart and startup-only keys

`PUT /api/v1/config` (the console's and the desktop app's Settings) writes only changed, unlocked keys into `amdl.db` and **never writes `config.yaml`**. It validates the effective merged configuration (and the underlying SQLite configuration alone, so removing a temporary override later cannot break startup). `internal/config#classOf` sorts the keys:

| | |
| --- | --- |
| **Runtime** | `logging.level`, `logging.access_log`, `wrapper.enabled`, `wrapper.address`, `wrapper.token`, `wrapper.timeout_seconds`, `wrapper.max_requests_per_second`, `catalog.default_storefront`, `catalog.album_track_url_mode`, `catalog.motion_artwork_enabled`, `catalog.proxy`, every `download.*` key except the two pools below, the whole `simulate` section, and the whole `library_sync` and `apple_library` sections. A change applies at once, to new requests and newly started jobs. |
| **Restart** | `catalog.language`, `catalog.token_cache_ttl_hours`, `logging.console`, `logging.buffer_size`, and the pool sizes `download.max_running_jobs`, `download.max_parallel_downloads`, `catalog.max_parallel_requests`. `PUT` saves the value in `amdl.db`; it applies when the backend starts again, since components built at startup hold the old one. |
| **Startup only** | `server.listen` (a wrong value cuts the console off) and `database.path` (which locates `amdl.db` itself). `PUT` refuses them with `422 config_key_not_mutable`; set them via `--listen` / `--db`, `AMDL_SERVER_LISTEN` / `AMDL_DATABASE_PATH`, or `config.yaml` and restart. |

`GET /api/v1/config` returns runtime keys as they run, restart keys as saved, `locked_keys` for any overridden keys, and `pending_restart`, which names the keys whose saved value differs from the running one (a hand edit of a startup-only key in `config.yaml` included). `POST /api/v1/system/restart` (the console's save bar, `amdl system restart`) stops every component the way a shutdown does and starts again in the same process, on the same address, which applies them; the process start time stays, so `uptime_seconds` in `GET /api/v1/system` does not reset. No supervisor is needed: `amdl serve`, the container and the desktop app all restart in place. The desktop app restarts the backend it runs by itself after such a save.

Hand edits to an optional `config.yaml` reach the running service like this:

| Trigger | Effect |
| --- | --- |
| `GET /api/v1/config` | Combines SQLite values with `config.yaml`, `AMDL_*` env, and CLI overrides; reports `locked_keys` and `pending_restart`. |
| `POST /api/v1/config/reload` (the console's "Reload") | Re-reads `config.yaml` (if present), applies its runtime keys, and refreshes `locked_keys`. Removing a key from `config.yaml` falls back to its value in `amdl.db`. If the file is unreadable or invalid, the previous snapshot stays live and the response reports the error as `reload_error`. |
| `PUT /api/v1/config` | Re-checks the override layers under lock first, rejects changes to locked keys (`422 config_key_not_mutable`), and writes only changed unlocked keys into `amdl.db`. An invalid override file fails the `PUT` and changes nothing. |
| Restart | Applies restart and startup-only keys. A reload or `PUT` never makes a restart key live before restart. |

## Environment variables and first values

File paths and any config key can be overridden via environment variables:

| Variable | Sets |
| --- | --- |
| `AMDL_CONFIG` | Path of the optional `config.yaml` override file (default `configs/config.yaml`) |
| `AMDL_HOOKS_CONFIG` | Path of the optional `hooks.yaml` file for `exec` hooks (default `configs/hooks.yaml`) |
| `AMDL_<SECTION>_<KEY>` | Overrides and locks the corresponding dotted key (`<section>.<key>`), e.g. `AMDL_SERVER_LISTEN`, `AMDL_DATABASE_PATH`, `AMDL_CATALOG_PROXY`, `AMDL_DOWNLOAD_DOWNLOADS_DIR` |

Unrecognized `AMDL_*` variables are ignored with a startup warning naming each one.

For automated or container installs that want first-run seed values without locking keys, pass `amdl serve --init key=value` (repeatable):

- Editable keys (runtime / restart) are seeded into `amdl.db` **once** when a new database is first initialized (`config_initialized` marker in `config_meta`). Once initialized, later starts ignore `--init` for editable keys so user edits in Settings are never overwritten.
- Startup-only keys (`server.listen`, `database.path`) cannot be stored inside `amdl.db`; pass `--listen` / `--db` (or `AMDL_SERVER_LISTEN` / `AMDL_DATABASE_PATH`, or `config.yaml`) on each start. A non-loopback `--init server.listen` (such as `:18080` in Docker) also acts as a fallback when no higher layer sets `server.listen` (and overrides a loopback `server.listen` in a legacy `config.yaml`).

## Upgrading from YAML-only installs and rollback

When upgrading from an earlier release that kept settings in `configs/config.yaml` and webhooks in `configs/hooks.yaml`:

1. Before running schema migration v13, SQLite writes a pre-migration backup (`amdl.db.v12.bak`, mode `0600`) beside `amdl.db`.
2. On first start with the migrated database (only when opening the installation's own `database.path`, never when `--db` points at an alternate DB), a legacy generated `config.yaml` is imported into `runtime_config` once, archived to `config.yaml.migrated`, and slimmed down to only non-default startup keys (`server.listen`, `database.path`) — or deleted when those match defaults. Hand-crafted partial override files (without a legacy generated header) are **never** imported or modified.
3. Webhook entries and the master `enabled` flag from `hooks.yaml` are imported into `webhook_hooks` and `config_meta`. If `hooks.yaml` contains no `exec` entries, it is renamed to `hooks.yaml.migrated`; if it contains `exec` entries, `hooks.yaml` is kept untouched on disk so command hooks continue to run (and any remaining webhook entries or `enabled` flag inside it are ignored with a startup warning).
4. On read-only mounts (`EROFS` / `EACCES` / `EBUSY`), migration still imports into `amdl.db` and logs a warning instead of failing startup.

> **Important**: Because runtime settings and webhooks now live inside `amdl.db`, switching `database.path` or deleting `amdl.db` resets settings and webhooks alongside download history.
>
> **Rollback**: Older AMDL binaries refuse to open a v13 database. To roll back, stop AMDL, restore `amdl.db` from the pre-migration backup (`amdl.db.v12.bak`), and rename `config.yaml.migrated` / `hooks.yaml.migrated` back to `config.yaml` / `hooks.yaml`.

<a id="wrapper"></a>

## Native Apple Music engine, accounts, and optional remote decryption backend

AMDL embeds [amcore-hiro-go](https://github.com/SyngUp/amcore-hiro-go) directly in-process
(`internal/wrapper#Open`), so no external wrapper daemon is required. An optional
remote decryption backend (`wrapper.enabled`, `wrapper.address`, `wrapper.token`, `wrapper.timeout_seconds`, `wrapper.max_requests_per_second`)
remains supported (Hiro Manager with extended capabilities, legacy `wrapper-lite`, multi-region relays,
or `native-lite`) as a runtime-mutable fallback with local-first storefront routing — leave
`wrapper.address` empty to use the built-in engine exclusively. Retired keys from earlier 2.x releases
(`wrapper.data_dir`, `wrapper.login_timeout_seconds`) are dropped with a startup warning.

- **Account state & key cache**: In `amdl serve` / Docker, signed-in Apple Music accounts
  are persisted in `accounts/` next to `database.path` (default `data/db/accounts/`, mode
  `0700`/`0600`), and the disk FairPlay key cache is stored in `keys/` next to
  `database.path` (`data/db/keys/`). In local/desktop/service mode (`internal/local#Dirs`),
  accounts live under `AMDL/accounts/` beside `AMDL/server/`.
- **Multi-account support**: The in-process engine holds up to 10 signed-in accounts
  simultaneously across storefronts. Sign in via the Console/Desktop **Account** page or
  `amdl wrapper login` (2FA supported directly). The backend keeps one row per account,
  with its `library_sync` and `apple_library` switches, in SQLite
  ([Accounts](api.md#accounts)); the schedule keys of `library_sync` and `apple_library`
  are shared by all accounts.
- **Simulate mode**: `simulate.enabled` skips the signed-in account check so jobs can be
  submitted without signing in.
- What the native engine supplies at runtime is documented in
  [Architecture](architecture.md#21-native-apple-music-engine-and-decryption).

### The media-user-token

Station downloads, private playlist covers, lyrics, library sync, and the Apple library
cache (with the `in_apple_library` mark on search hits) need the Apple Music
`media-user-token` of a subscribed account. Each account has its own: library sync and the
Apple library use the token of the account they run for, and any other request uses the
token of the active account that serves the request's storefront (the one with the lowest
position when several do), else the default account's.

`amcore-hiro-go` exchanges each signed-in account's `media-user-token` natively in-process
via Apple's signed-actions `/apiToken` → `createMusicToken` flow and persists it in that
account's `session.json` (mode `0600`). `internal/usertoken#Provider` reads tokens directly
in memory on demand, refreshing automatically near expiry or whenever Apple rejects a
token (`401`/`403`) — with zero external HTTP polling or separate token service to
configure.

If you want to supply a manual `media-user-token` for an account (as a fallback or
override), set it via `PUT /api/v1/accounts/{account_id}/media-user-token`
([Accounts](api.md#a-media-user-token-given-by-hand)). Manual overrides are kept in
`usertoken/` next to the database file (mode `0600`), are never logged, and are never
returned in any API response.

`catalog.default_storefront` applies only while no account is signed in (or while
`simulate.enabled` is true). Search, browse, record reads and links without a region then
use it. Once an account exists, the default account's region wins, and
`GET /api/v1/system` reports the effective value.

## Catalog tokens and the Hi-Res manifest

Every catalog read goes to `amp-api.music.apple.com` with a bearer token the backend
scrapes from `music.apple.com`; `catalog.token_cache_ttl_hours` sets how long it is
trusted. The backend holds no Apple developer key and never signs a token.

`catalog.language` (default `""`, follow storefront) overrides the language Apple answers in:
the genre tag, the album, song and artist names that go into tags and output paths, and lyrics
translations. When empty, catalog requests omit `l` so each storefront answers in its own
default language, and lyrics translations use the account storefront's default
language. Set an explicit language tag (such as `en-US`, `zh-Hans_CN`, or `ja-JP`) before the
first download if you want a fixed language across storefronts; changing it later renames what
new downloads write, so the "already downloaded" check misses files saved under the old names.

The Enhanced HLS master playlist normally comes from the catalog response
(`extendedAssetUrls.enhancedHls`). The web player's playlist can leave out a Hi-Res track's
higher ALAC renditions (88.2, 96 or 192 kHz) that Apple's device manifest lists, while
leaving 48 kHz in place. So a track with the `hi-res-lossless` audio trait fetches its
device manifest in-process via `amcore-hiro-go`'s native `subPlaybackDispatch` (`M3U8`)
when `download.alac_max_sample_rate` is above 48000 or is 0 or less (no ceiling) and the
codec is ALAC (as well as for `he` or tracks lacking a catalog `enhancedHls`). From 1 to
48000, and for non-Hi-Res ALAC, Atmos and standard AAC, the catalog playlist is reused
directly without a `subPlaybackDispatch` call (falling back to the native device manifest
only if needed). Native manifest lookups are deduplicated in flight and cached in memory
with LRU eviction; `download.alac_max_sample_rate` and `download.alac_max_bit_depth` then
pick from whichever playlist was read.

`catalog.motion_artwork_enabled` (default `true`) controls the lookup of Apple's animated
album covers. In the desktop app and the Wasm console, the switch is in **General →
Appearance**. When on, one extra `amp-api` request per album runs out of band on a context
detached from the job — it can never block or fail a download, and the fields arrive a
moment later via the `motion_artwork_resolved` event. Turn it off if nothing you use
renders animated covers and you would rather not generate undocumented-endpoint traffic.
Saving animated cover files to disk (`download.motion_cover_files`, default `[]`, values
`square` / `tall`; `download.motion_cover_quality`, default `"hevc"`, values `hevc` / `h264` /
`balanced`) is independent of this key: when non-empty, downloads look up `editorialVideo`
for albums, library single songs, and Apple curated playlists even if UI animated-cover
lookups are off. In **Lyrics & artwork**, turning off embedded artwork or deselecting both
video shapes hides the corresponding options and keeps their saved values.

`catalog.proxy` (default empty) routes Apple Music control-plane HTTP requests —
`music.apple.com` web-token scraping, `amp-api.music.apple.com` metadata/search/lyrics/library
sync, cover artwork, and the in-process native engine's `play/buy/init.itunes.apple.com`
requests (account login/2FA, `subPlaybackDispatch`, FairPlay `/music/fps` key delivery, and
token exchange) — through an `http://`, `https://`, `socks5://`, or `socks5h://` proxy (Go
resolves hostnames on the proxy side for both `socks5` and `socks5h`). It is primarily meant
for cloud/VPS hosts whose datacenter IPs hit `503` or rate limits on Apple control-plane
endpoints (for example `socks5://127.0.0.1:40000` with a local Cloudflare WARP proxy, or
`socks5://warp:1080` with the Compose WARP sidecar; see
[Deployment](deployment.md#catalog-proxy-cloudflare-warp)). Media CDN audio transfers (`download.media_cdn_ip`) are never routed through `catalog.proxy`; `download.media_cdn_ip` accepts a single IP or a comma-separated pool (up to 16 IPv4/IPv6 edge addresses) that rotates across concurrent connections and participates in bad-edge deprioritization and tail-hedge failover.
When empty, the backend keeps Go's standard `HTTP_PROXY`/`HTTPS_PROXY` environment behavior
(direct connections when unset). It is a runtime key: changing it evicts idle control-plane
connections and applies to the next request without a restart. Use **Test** for `catalog.proxy` or **Test latency** for
`download.media_cdn_ip` in Settings to probe the input without saving it
(`POST /api/v1/config/test-network`, HTTP/1.1 `HEAD` + TLS SNI for each CDN IP). If the URL carries a password, `GET /api/v1/config` redacts the password to `...`,
and a `PUT` sending that redacted URL back keeps the saved credentials.

### Media CDN auto-pick

Enable **Auto-select media CDN** in **Settings → Network** in the desktop app
or its WebAssembly version. In the classic Console, use **Settings → Jobs →
Network**. The backend chooses a route for new audio transfers. The runtime setting
`download.media_cdn_auto` defaults to `false`. In the Console, click **Save**
to start. The backend also tests once at startup if the switch is on. A
full test can use **hundreds of MiB**. Simulation suspends automatic tests.

Downloads start immediately. The first transfer uses the saved
`download.media_cdn_ip` (blank for system DNS) until a better route passes
verification. Each transfer keeps its own IP pool for all ranges and retries.
The chosen route appears under the switch and stays in memory. Turning the
switch off restores the saved route for the next transfer. Editing the saved
pool resets the choice and starts a new comparison. Automatic selection
applies to audio playlists and track data. Radio and artwork keep their
existing routing.

An audio transfer or a manual benchmark interrupts the background test.
The worker waits for at least three quiet seconds before trying again.
Two interruptions within a minute extend the pause to 30 seconds. A result
lasts up to 15 minutes. A network change invalidates it immediately on
detection. After five minutes without downloads the worker stops scheduling
active checks until another transfer needs one. A failed or inconclusive
test leaves the route unchanged and backs off for two minutes.

For a busy link, the backend measures overlapping transfers together and
compares solo and parallel downloads separately. Three consecutive batches
below 45% of the previous three batches' median speed, or repeated transfer
problems, request a new comparison against the current live route. Two
consecutive transport failures drop an automatic override so the next song
can try the saved route. Cancellations and local disk errors do not count
as network failures.

Automatic selection also protects a fast working route. If the last batch
was at least 10% faster than the challenger's best rate across all five
trials, the backend keeps the current route. This applies only to a complete
batch with at least four concurrent tracks, 16 MiB and one second of
transfer time, without retries, failed hedges or signs of a slowdown.
It never promotes a route on the strength of a single download.

### Remote lossless ALAC repair

When `download.check_integrity` is enabled, AMDL can optionally contact a user-configured
HTTP or HTTPS endpoint implementing the vendor-neutral
[v2 ALAC repair protocol](alac-repair-protocol.md) to restore Apple Music server-side
ALAC escape-frame tail damage bit-accurately:

- `download.alac_repair_remote_enabled` (default `false`): enables remote lossless repair.
  In Settings (**Quality → File verification**), select **Remote lossless repair** under
  **ALAC frame repair** to reveal the endpoint URL, optional token, and local fallback.
- `download.alac_repair_remote_url` (default `"https://repair.amdl.dev"`): `http://` or
  `https://` base URL of the v2 repair service (supports public hosts, `localhost`, LAN,
  Tailscale, and proxy/TUN setups; embedded credentials, query/fragment components, and
  HTTP redirects are rejected). Use **Test** in Settings
  (`POST /api/v1/config/test-network` with `target: "alac_repair_remote"`) to probe
  `GET /v2/health` without saving.
- `download.alac_repair_remote_token` (default `""`): optional Bearer token; omitted from
  portable config exports and redacted in diagnostic exports.
- `download.alac_repair_remote_timeout_seconds` (default `30`, range `5..300`): per-request
  HTTP timeout (set in `config.yaml` or via API).
- `download.alac_repair_remote_mark` (default `"repaired"`, or `"clear"`): controls how
  verified repaired tracks are recorded — `"repaired"` clears `AlacBroken`, writes
  `AlacRepaired` (`ALACREPAIRED` on FLAC), and records `remote_repaired: true` in SQLite
  so the UI displays a calm repaired badge; `"clear"` removes both file tags and database
  damage records completely.
- `download.alac_escape_repair` (`"end_only"`, `"conceal"`, or `"none"`): continues to act
  as the local fallback whenever the remote service is unavailable or returns no verified
  match.

When both remote lossless ALAC repair and `download.lossless_format: "flac"` are active,
ALAC tracks stage a temporary `.m4a` first so damaged frames can be verified and restored
before transcoding to `.flac`. Existing libraries can be repaired in batch via
`alac-remote-repair-v1` (**Settings → Migrations**, supporting both `amdl.db` damaged
records and arbitrary folder scans) or per album/playlist when remote repair is enabled.


**Benchmark** runs a separate manual test with the input field as its
starting point. Applying a result edits the manual fallback. A manual test
never installs an automatic choice.

#### How routes are compared

Both modes test real audio transfers from the backend's network. The optimizer gives
the original IPs and local DNS answers priority when collecting up to 48
candidates. It measures up to 12 edges with a chart track and up to six with a
second track. Only an explicit cache miss contributes to the second speed
column. A miss describes the reporting cache and does not prove that the
request reached the origin.

System DNS, the original input and the candidate routes each get three
segmented trials on the same chart track. The starting route rotates between
rounds. The second track helps form candidates but stays out of the race
because overlapping routes can warm the same cache. The optimizer skips chart
tracks known to be below the downloader's 16 MiB segmentation threshold.

Each trial targets 1–12 MiB based on link speed. An asterisk marks a trial
that reached its three-second limit. If at least 1 MiB arrived, its rate uses
the bytes received over the entire elapsed time, including connection setup.
Smaller partial transfers and errors count as zero. A partial trial cannot
win a paired round against a completed transfer.

A candidate needs three usable trials, at least a 10% gain in median speed
and in two paired rounds, and less total time for equal amounts of data.
A fixed route must beat both the original input and DNS. Among qualifying
routes, the lowest total time wins the first stage.

Before suggesting a change, the optimizer compares the winner with the original
route and DNS on four different recordings (two chart tracks and two catalog
tracks). Each route downloads all four in parallel, sharing the downloader's
normal limits. Each trial measures the time until all four reach the same
target of 1–4 MiB per track. The second round reverses the route order. A
switch requires a gain of at least 10% against each distinct control in
**both** rounds. Missing tracks, errors and four-second trial timeouts
leave the result inconclusive. **Other routes** still offers manual choices.

#### Manual results

Results expire after 15 minutes. The open panel checks the backend's network
every 15 seconds after completion and again before applying a choice. A
change of outgoing address on the default routes or the path to a measured
edge invalidates the result. The edge stays fixed for this check so DNS
rotation alone cannot trigger a retest. The visible panel retries once
after a network change, waiting for a route if connectivity drops. Further
changes or expiry prompt a manual retest. Reopening the panel checks the previous
result and retests if needed. A change behind the same router may be
invisible, so retest if performance changes.

Testing leaves saved settings unchanged. Applying **System DNS** clears the
IP field. When that change wins, the backend rechecks DNS before offering
the result. If it cannot confirm any of the validated subnets, it withdraws
the suggestion and prompts a manual retest. Other results survive normal
DNS rotation.

With seven routes, the nominal maximum per run is 348 MiB for
the initial samples and first stage plus up to 96 MiB for the four-track
check (444 MiB total). A retry is a separate run. Retries, in-flight data
and protocol overhead can add traffic. Temporary download checkpoints are
removed after each trial.

## Simulate mode

`simulate.enabled` runs the pipeline without downloading or decrypting anything: no
output file, and the signed-in account check is skipped so jobs can be submitted without
signing into Apple Music. Catalog metadata and Enhanced HLS media selection still run for
real. Selection follows `quality_priority`; if no manifest or account is available,
AAC and HE-AAC can use [simulated audio parameters](download-pipeline.md#simulate-mode).
Every API response, status, progress breakdown and SSE event matches a real job. Transfer
speed is randomised between `min_speed_kbps` and `max_speed_kbps`; raise both for a Hi-Res
album to finish in seconds. A simulated run records its slots as downloaded like a real
one, across restarts, but writes no file, so a disk check (`POST /api/v1/library/check`)
finds them missing.

Without a signed-in account a Hi-Res track keeps the catalog playlist, which may lack its
88.2 kHz and higher ALAC renditions.
