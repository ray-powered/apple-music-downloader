# API

> Type: reference

Examples assume the service listens on `http://localhost:18080`.

- OpenAPI 3.1 spec: [`internal/api/openapi.yaml`](../internal/api/openapi.yaml) in this
  repository; the server does not serve it
- Web console: <http://localhost:18080/console/>; `/` redirects there

The spec is the source of truth for every request and response shape; its `info.version`
is the contract version, while the URL prefix stays `/api/v1`. The web console is the
maintained client and changes together with the API; other clients, the iOS app and
amdl-web included, are not kept in sync. The API sends no CORS headers, so the console,
served from the same origin, is its only browser client; scripts and `curl` call it
directly.

## Errors

Every non-2xx JSON response has one shape:

```json
{"error": {"code": "job_not_found", "message": "job job_… not found"}}
```

Switch on `code`, a stable value of the `ErrorCode` enum in the spec (Go: the constants in
`internal/api/errors.go`). `message` is for humans and may change. `details` is present
only for some codes: on `POST /downloads` it holds the batch body, on a rejected config
write it lists the offending keys, on a failed `POST /lookup` it holds the parsed link.

| Status | Codes |
| --- | --- |
| 400 | `invalid_request` (query or body validation, a malformed stream cursor), `invalid_json` (the body is not well-formed JSON), `invalid_scope` (a reset or check names no valid scope) |
| 401 | `authentication_failed`, `session_expired`, `reauth_required` |
| 404 | `route_not_found`, `job_not_found`, `login_not_found`, `account_not_found`, `catalog_not_found`, `hook_not_found`, `resource_not_found` (no record or pending add) |
| 405 | `method_not_allowed`, with an `Allow` header |
| 409 | `job_active`, `job_not_retryable`, `job_not_cancellable`, `job_not_queued`, `duplicate_active`, `already_logged_in`, `login_pending`, `account_limit_reached`, `device_limit_reached`, `hook_read_only`, `apple_library_sync_running`, `run_active`, `main_not_done`, `quality_present`, `check_running`, `manual_token_forbidden`, `no_source_account` |
| 413 | `request_too_large` (JSON bodies are capped at 1 MiB, except rule check and import which allow 2 MiB plus 1 KiB for escaping and framing) |
| 422 | `invalid_overrides`, `config_key_not_mutable`, `invalid_config`, `invalid_hook`, `invalid_hooks_file`, `no_urls_accepted` |
| 429 | `upstream_rate_limited` (Apple returned 429; forwards `Retry-After`) |
| 500 | `internal_error`, `store_error` (the job store failed; retrying may succeed) |
| 501 | `login_unsupported` |
| 502 | `upstream_error` |
| 503 | `queue_full`, `wrapper_unavailable`, `wrapper_unauthorized` (legacy compatibility code), `feature_unavailable`, `apple_library_unavailable`, `downloads_dir_unavailable` |
| 504 | `upstream_timeout` |

An unknown path under `/api/` answers `404 route_not_found`; a path that exists with other
methods answers `405 method_not_allowed`. `feature_unavailable` comes from
`GET /logs` and `GET /logs/stream`, when `logging.buffer_size` is `0` and no log history
is kept. A job lookup answers `404 job_not_found` only
when the job does not exist; a store failure is `500 store_error`, so a client never drops
a job because of a transient error.

The one exception is `GET /api/v1/health`, whose `503` body is
`{"status":"degraded","database_error":"…"}`.

## Streams

Every stream is Server-Sent Events: the per-job events, the overview feed and the log
tail. They share these rules:

- **Resume cursor.** Send the `Last-Event-ID` header or `?cursor=<id>`; when both are set
  the header wins, because `EventSource` sends it on every automatic reconnect while the
  URL still carries the first cursor. A cursor that is not a non-negative integer is
  `400 invalid_request`. The stream replays everything after the cursor, then goes live.
- **Seeding.** `GET /downloads` and `GET /downloads/{id}` return `event_cursor`, read
  before the snapshot, so resuming from it never skips an event. Never open the overview
  feed without a cursor: that replays the whole retained milestone history. Event ids
  only grow in one database, and a cursor past the newest event is accepted and stays
  silent until new ids pass it; a backend whose `event_cursor` is below a client's
  cursor runs on another database, so a reconnecting client compares the two and
  starts over from a snapshot (`internal/client#Client.FollowFeed`; the console does the
  same through `verifyCursor` in `apps/console/static/js/lib/stream.js`).
- **Keepalive.** Every stream sends a `: keepalive` comment every 15 seconds and the
  `X-Accel-Buffering: no` header, so proxies neither buffer nor time out an idle stream.

Events are named (`event: <type>`), so a browser client uses `addEventListener` with the
name; `onmessage` does not fire for them.

## System

```bash
curl http://localhost:18080/api/v1/health
```

Returns `{"status":"ok"}`, or `503` with `{"status":"degraded","database_error":"…"}`
when the SQLite store cannot be reached. This is what the container health check uses.

```bash
curl http://localhost:18080/api/v1/system
```

Returns what is running and what it has to work with:

- `version`, `commit`, `build_date`: stamped at build time (`make build`, the Docker
  image). A plain `go build` reports `version` `dev` and takes the commit and its time
  from git, if it was built inside a checkout; `go run` leaves both empty.
- `go_version`, `os`, `arch`, `started_at`, `uptime_seconds`.
- `simulate` (`simulate.enabled`), `motion_artwork_enabled`,
  `default_storefront`, the effective value: the default account's region, else the
  `catalog.default_storefront` key (used while no account is known). The API refuses a
  link without a storefront in its path (`invalid_url`); a client that accepts such links, like the
  web console, completes them with this value. Search, artist albums and the album page default to it.
- `jobs`: `workers` (the startup ceiling `download.max_running_jobs`, not the
  [adaptive admission window](download-pipeline.md#concurrency)), `active`, `queue_depth` of
  `queue_capacity` (a full queue rejects submissions with `queue_full`), and
  `recovery_backlog`, the jobs resumed at startup that still wait for a worker (they do
  not take queue slots and run in queue order like any other job).
- `pools`: the startup sizes of the download, decrypt and wrapper-request pools.
- `storage`: the absolute `path`, `free_bytes` and `total_bytes` of the file systems
  holding `download.downloads_dir` and `download.temp_dir`, or an `error` when a directory
  cannot be inspected (it does not exist yet, or the platform is not Linux, macOS,
  Windows, or FreeBSD).
- `startup`: the configuration this process read when it started, as it runs (a restart
  key saved since then shows here after the next start):
  `config_path` (the absolute path of the config file the file-only keys are edited in, `""`
  when the config is kept in memory only), `listen` (`server.listen`), `database_path`
  (`database.path`, absolute), `log_buffer_size`
  (`logging.buffer_size`), `catalog_language` (`catalog.language`, `""` when following each storefront) and
  `max_parallel_requests` (`catalog.max_parallel_requests`, or 1 when it is 0 or less).
- `pending_restart`: the config keys saved with a value the next start applies, as in
  the config answers below; `[]` when nothing waits.

```bash
curl -X POST http://localhost:18080/api/v1/system/restart
```

Answers `202` with `{"restarting": true}`, then stops every component the way a shutdown
does and starts again in the same process, on the same address, reloading configuration
from `amdl.db` and any optional `config.yaml` / `AMDL_*` overrides: the
keys in `pending_restart` apply. Running jobs are interrupted and resume after the
start, as after any restart. The process keeps its start time, so `started_at` and
`uptime_seconds` of `GET /api/v1/system` do not reset. The API does not answer for the few seconds this takes;
poll `GET /api/v1/health`. `amdl serve`, the container and the desktop app restart in
place; a program that embeds the backend without starting it again answers `503
feature_unavailable`.

No secret is returned.

```bash
curl 'http://localhost:18080/api/v1/stats?days=7'
```

Download activity. `days` is 1-90 (default 14); anything else is `400 invalid_request`.

- `totals`: every retained job (`jobs`), its tracks by final status (`tracks_completed`,
  `tracks_skipped` for files already on disk, `tracks_failed`), the bytes written by
  completed tracks and their total playback time (`duration_ms`). A lyrics reset writes no
  track: its items count neither here nor in `codecs`.
- `daily`: exactly `days` entries, one per UTC date, oldest first, ending today. Each has
  `tracks_completed`, `bytes_written`, `jobs_completed` and `jobs_failed`; a quiet day has
  zeros. A track counts on the day it completed, a job on each day it finished or failed
  (a failed job that is retried and completes counts on both).
- `codecs`: completed tracks of every retained job by `codec`, `bit_depth` and
  `sample_rate`, most first.
- `hooks`: per hook name, `succeeded` and `failed` runs inside the window, and
  `last_failed_at` when one failed.

Deleting a job removes it from every figure. Results are cached for 30 seconds per `days`
value; `generated_at` says when a result was computed.

### Logs

```bash
curl 'http://localhost:18080/api/v1/logs?level=error&limit=100'
curl 'http://localhost:18080/api/v1/logs?level=error&cursor=1234'
```

The first query returns the newest `limit` entries; pass the response's `next_cursor` as
`?cursor=` to page forward. `truncated` says that entries after the cursor were already
evicted from the buffer.

```bash
curl -N 'http://localhost:18080/api/v1/logs/stream?job_id=job_01JZ0000000000000000000000'
```

Each entry is an event named `log` whose `id` is the log sequence. With a cursor the
stream replays every matching entry still buffered; without one, the newest `limit`
(default 500). A client that reads too slowly is disconnected and reconnects from its last
id.

Every HTTP response carries an `X-Request-ID` the server generates; an incoming header of
that name is ignored. `GET /api/v1/logs?request_id=<id>` aggregates that request's access log with the
synchronous job operations it triggered.

In-memory retention is `logging.buffer_size`; at `0` no history is kept and both
`GET /logs` and `GET /logs/stream` answer `503 feature_unavailable`; read stdout
(`logging.console`) instead. The backend writes no log file. `logging.level` and
`logging.access_log` are runtime-mutable; `logging.console` and the buffer size need a
restart.

## Wrapper

The `/api/v1/wrapper/*` route namespace is kept for client compatibility and is backed
directly in-process by AMDL's native Apple Music engine
([amcore-hiro-go](https://github.com/SyngUp/amcore-hiro-go)) — no external wrapper
service is required.

```bash
curl http://localhost:18080/api/v1/wrapper/status
```

Returns `ready`, `logged_in`, `regions`, `login_supported`, `token_set`, and an optional
`remote` status object when a remote decryption backend (`wrapper.address`) is
configured (including `capabilities` when advertised by extended backends such as Hiro
Manager, omitted for legacy `wrapper-lite`). `ready` and `login_supported` are `true`
whenever the in-process native engine is initialized; `logged_in` is `true` when at least
one Apple Music account is signed in (or an active remote decryption backend is ready);
`regions` lists each served storefront once (local accounts are under
[Accounts](#accounts)); `token_set` is `true` when `wrapper.token` is configured.

No response carries a `media-user-token`. The native engine mints and caches each signed-in
account's token in-process (`session.json`, [configuration.md](configuration.md#the-media-user-token));
stations, lyrics, private playlist covers, library sync and the Apple library use it
automatically.

```bash
curl -X POST http://localhost:18080/api/v1/wrapper/login \
  -H 'Content-Type: application/json' \
  -d '{"username":"apple-id@example.com","password":"password"}'
```

The username is trimmed; the password is sent to Apple exactly as given, because spaces
can be part of it, and is never written to disk. With AMDL's native in-process account
manager (`amcore-hiro-go`), login and two-step verification run directly inside the
backend process without launching any external guest or helper daemon. If the response
returns `202` with `"status":"needs_2fa"`, submit the six-digit code using the `login_id`
from that response. Cancelling the HTTP request cancels the in-flight Apple login
immediately. A code that is not six digits is `400 invalid_request` and leaves the
pending login available. A wrong code ends the login; start again from the password.

```bash
curl -X POST http://localhost:18080/api/v1/wrapper/login/{login_id}/2fa \
  -H 'Content-Type: application/json' \
  -d '{"two_step_code":"123456"}'
```

```bash
curl -X POST http://localhost:18080/api/v1/wrapper/logout \
  -H 'Content-Type: application/json' \
  -d '{"username":"apple-id@example.com"}'
```

The body names the account by `username` or by `account_id` (an [account](#accounts)'s id),
exactly one of them. The answer is `status` `logged_out` with the field you sent. Local
logout removes only the selected account from the native engine; amdl keeps the account's
SQLite row, which becomes `missing` (`DELETE /accounts/{account_id}` removes it too).

Login / logout errors: `401 authentication_failed`, `401 session_expired`, `401
reauth_required`, `409 already_logged_in`, `409 account_limit_reached` (at most 10
accounts, logins in flight included), `409 device_limit_reached` (Apple's 10-device slot
limit reached — remove an unused slot via `DELETE /accounts/{account_id}/devices/{guid}`),
`409 login_pending` (a login for the account, or this session's two-step code, is already
in progress), `404 login_not_found` (the two-step session expired), `404
account_not_found`, `502 upstream_error`, `503 wrapper_unavailable`, `504
upstream_timeout`.

## Accounts

amdl serves up to 10 signed-in Apple Music accounts managed in-process by `amcore-hiro-go`.
Each account has its own storefront, provisioning state, and natively minted
`media-user-token`.

```bash
curl http://localhost:18080/api/v1/accounts
```

```json
{"accounts":[{"id":"6f1c…","name":"a@icloud.com","region":"us","position":0,"default":true,
  "library_sync":true,"apple_library":true,"state":"active",
  "added_at":"2026-11-02T08:30:00Z","seen_at":"2026-11-03T01:10:00Z","needs_login":false}]}
```

The list is sorted by `position`; position 0 is the default account, which reads records
with no pinned storefront and links whose storefront no account serves. `name` is the
Apple ID; `region` is the storefront (`""` while unknown). `state` is `active` or
`missing` (logged out of the engine; its row and switches stay). `needs_login` is `true`
when Apple rejects the account's Store session (`session_expired`), so downloads for its
region fail, naming the account, until it signs in again. Login, 2FA, and logout trigger
synchronous account discovery (`syncAccountsNow`), so changes appear immediately in
`GET /api/v1/accounts`. A new account starts with `library_sync` and `apple_library` off;
the one that adopts the library state of a database from before accounts takes
`library_sync` from `library_sync.enabled` and `apple_library` on.

```bash
curl -X PATCH http://localhost:18080/api/v1/accounts/6f1c… \
  -d '{"library_sync":true,"apple_library":true,"position":0}'
```

Any of `library_sync`, `apple_library` and `position` (an integer from 0), at least one.
`position: 0` makes the account the default. The answer is the updated account;
`404 account_not_found`.

### Subscription status and remote device slots

The in-process native engine also exposes live Apple Music subscription checks and
management of Apple's 10-device slot limit per account:

```bash
curl http://localhost:18080/api/v1/accounts/6f1c…/subscription
curl http://localhost:18080/api/v1/accounts/6f1c…/devices
curl -X DELETE http://localhost:18080/api/v1/accounts/6f1c…/devices/{guid}
```

- `GET /accounts/{account_id}/subscription` queries the account's Apple Music
  subscription state.
- `GET /accounts/{account_id}/devices` lists all remote device slots currently bound to
  the account (`10` max).
- `DELETE /accounts/{account_id}/devices/{guid}` unbinds a remote device slot by GUID
  (useful when signing in hits `409 device_limit_reached`), answering
  `{"removed": "<guid>"}`.

### A media-user-token given by hand

The native engine normally mints and refreshes each signed-in account's `media-user-token`
automatically. If you want amdl to use a different token (or supply one while no account
is signed in), give it yourself:

```bash
curl -X PUT http://localhost:18080/api/v1/accounts/wrapper/media-user-token \
  -d '{"token":"<media-user-token>","mode":"fallback"}'
```

`mode` `fallback` (the default) uses it only when the native engine has none for the
account; `override` uses it ahead of the native engine's. The implicit id `wrapper` is
always accepted, so a token can be given before any account is signed in and also serves
any account without one of its own. amdl keeps it in `usertoken/` next to the database
(mode `0600`), never in `config.yaml`, never refreshes it and never returns it.

`GET /accounts` and account switch updates report `media_user_token` only when its
source is already known. An omitted field means the source still needs a lookup.
Use `GET /accounts/{account_id}/media-user-token` for a selected account. Its
`source` is `wrapper`, `manual` or `none` (no usable token). For a supplied token,
`manual` gives its `account` (this one or `wrapper`), `mode`, `set_at` and `rejected`
(Apple refused it). A disabled account cannot use a supplied token. Replace or
clear a refused manual token to change its status.

`DELETE /accounts/{account_id}/media-user-token` clears the manual token and returns to
the native engine's token alone.

```bash
curl -X DELETE http://localhost:18080/api/v1/accounts/6f1c…
```

Logs the account out of the native engine and drops its row, its library-sync anchor, its
Apple library cache and its stored token; files, records and runs stay. The answer is
`{"deleted":"<id>","logged_out":true|false}`. `404 account_not_found`; engine errors `502`
and `503`. Records pinned to the deleted account's storefront read in it while another
account serves it, else they fail with `decryptor_unavailable`.

A link is pinned to its storefront when an account serves that storefront, and read in the
default account's storefront when none does. A record carries that as `pinned_storefront`
(absent: the default account's), a pending add as `storefront`, and a record added by
library sync is pinned to the syncing account's storefront. A record its storefront does
not have (`catalog_state` `not_in_storefront`) moves: a run that does not find it there
reads it in the other logged-in accounts' storefronts and pins it to the first that has
it, and an add of a link whose storefront an account serves pins it there. Add an account with
`POST /wrapper/login` ([Wrapper](#wrapper)).

## Library

amdl keeps a record of each album and catalog playlist it downloads: its tracks, and per
track one row per quality slot. Records, never the disk, say what is downloaded: search,
lookup and the album page read them, a run downloads only the slots its record does not
have, and a file deleted outside amdl stays downloaded until a [disk check](#disk-check)
marks it missing. Each download of a record is a run, which the API calls a job: the
`/downloads` routes list runs, and a job names its record in `resource {kind, id}`.

| Route | What it does |
| --- | --- |
| `GET /library/albums`, `GET /library/playlists` | List records: `state` (`none`, `partial`, `complete`), `flag` (`failed`, `given_up`, `missing`, `waiting`, `paused`, `unresolved`), `source`, `q`, `sort` (`added`, `name`, `artist`, `release`, `activity`), `limit` (max 500), `offset` |
| `GET /library/albums/{id}`, `GET /library/playlists/{id}` | One record with `sources`, `in_apple_library`, `last_checked_at` and `tracks`, each with its `files` |
| `GET /library/summary` | Records per state and flag, pending adds, the last check |
| `POST /library/add` | `POST /downloads` plus `codecs` and `now` (`include` works on both) |
| `POST /library/{kind}/{id}/download` | Queue the record's run now; `{codec}` adds another quality, `{now: true}` puts the run first |
| `POST /library/{kind}/{id}/reset` | Download files, lyrics or covers again |
| `POST /library/{kind}/{id}/repair-alac` | Losslessly repair damaged ALAC tracks in this album or playlist via the configured remote v2 endpoint (`409 run_active` while active, `503 feature_unavailable` when disabled) |
| `POST /library/reset` | Reset every record a filter selects |
| `POST /library/{kind}/{id}/pause`, `/resume` | Stop and continue a record |
| `DELETE /library/{kind}/{id}` | Remove a record and its runs; its files stay |
| `GET /library/pending`, `DELETE /library/pending/{id}`, `POST /library/pending/{id}/retry` | Adds waiting for a catalog read |
| `POST /library/check`, `GET /library/check` | Check the stored files on disk |

`{kind}` is `albums` or `playlists`; another value is `404 resource_not_found`.

```bash
curl 'http://localhost:18080/api/v1/library/albums?flag=given_up,missing&sort=name'
curl http://localhost:18080/api/v1/library/albums/1463409338
```

A record's rollup is stored with it: `tracks_wanted` (wanted tracks its storefront
lists, less those whose main slot no codec offers), `tracks_done` (of those, the ones whose main slot is done), `tracks_failed`,
`tracks_given_up`, `tracks_missing`, and `state`, `complete` when every wanted track is
done. The `failed` flag, as a filter and in the summary's counts, also takes a record whose
`catalog_state` is not `ok` (Apple does not list it in its storefront, or it is gone): what was
asked for is not downloaded, and a download or reset of the record reads it again. `withheld_count` counts tracks of the release its storefront does not list;
they are not counted and not retried. `activity_at` is when one of the record's runs
last changed (its finish, else its last update), or `added_at` while it has none;
`sort=activity` lists the newest first. A track's `files` are its slots: `main`, the first
quality, owns the plain file name, and another quality is a codec slot whose file name
carries a suffix such as ` [EC3 768Kbps]`. Each slot has `audio_state` (`pending`,
`running`, `done`, `failed`, `given_up`, `unavailable`, `missing`), `lyrics_state`, what
landed (`codec`, `quality_label`, `bit_depth`, `sample_rate`, `bitrate`, `file_size`), the
absolute `path`, `failures`, `next_attempt_at`, `last_error` and `last_job_id`.

**Retries.** Inside a run, `download.max_attempts` bounds the tries of each operation.
Each codec gets one initial fetch, and all codecs on the same track share the remaining
fetch retries. Decrypt attempts count separately for each codec. A run that ends a slot failed counts a failure and the scheduler queues a new run (trigger
`retry`) 30 minutes later, then each wait four times the last; after
`download.give_up_after_runs` (default 3) the slot is `given_up` until a reset. An error
that cannot pass gives up at once. A track its storefront stops listing, and a
codec the track does not offer, is `unavailable` and never retried.

**Download, pause, delete.** `POST /library/{kind}/{id}/download` resumes the record,
sets its failed, given-up and missing slots pending as a retry does, and answers `202
{status: "queued", job}`, or `200 {status: "already_downloaded"}`, or `200 {status:
"waiting"}` when no run takes the record now (a full queue, a record gone from the catalog). With `codec`, each track whose
main slot is done gets that quality as another slot (`409 main_not_done` when none has its
first quality, `409 quality_present` when the first quality is that codec or a file of
unknown quality, such as one amdl adopted at the track's path without reading its codec). Pause cancels
the record's run, keeps its resume checkpoints and stops the scheduler from queuing it;
resume queues its run again. Both answer the record, which names a queued or running run
in `active_job_id`. Delete answers `204`; a record with a queued
or running run is `409 run_active`. The library monitor does not add a deleted album back;
adding it by hand does, and its first run takes a file still at a track's path as that
track's download instead of downloading it again (with `download.overwrite_existing`, it
downloads the track and replaces the file).

**Reset** downloads a record again, as 1.x's `force_overwrite` did for a submit;
`download.overwrite_existing` only decides what a download does with a file it finds at
its path:

```bash
curl -X POST http://localhost:18080/api/v1/library/albums/1463409338/reset -d '{"what":"audio","states":["missing"]}'
curl -X POST http://localhost:18080/api/v1/library/reset -d '{"what":"audio","filter":{"flag":["missing"]}}'
```

`what` is `all` (every slot, failures, the paused flag and the covers), `audio` (the
selected slots, by `slot`, `songs` and `states`; `codecs` with `slot: "main"` sets the main
slots' codec order), `lyrics` (the lyrics of done slots, written into the file and its
sidecars) or `covers`. A done file is downloaded again to its stored path and replaced only
once the new copy is complete. The answer is `{slots, job}`; a record with an active run is
`409 run_active` (pause it first). `POST /library/reset` resets every record its `filter`
(`state`, `flag`, `source`, `q`; at least one) selects, skips those with an active run, and
answers `{reset, skipped_active}`; an audio reset by the `failed`, `given_up` or `missing`
flag re-arms only the slots in that state, so the second line above downloads every
missing file again.

For a single record, a client that previews an `audio` or `all` reset can send
`"replace_slots":["101:main","102:alac"]` to limit replacement to the confirmed
song IDs and quality slots. Keep the reset filters in the request. An empty array
authorizes no replacements. Omitting the field retains the legacy reset behavior.
Both reset endpoints reject `"replace_slots":null` with `400 invalid_request`.
If the selection now includes an existing file outside that list, the server returns
`409 overwrite_changed` before changing the record. Refresh the preview and ask for
confirmation again. If an older server rejects the field, do not retry without it.

**Pending adds.** A song link without its album (unless an album record already lists the
song), an artist link and a library playlist's songs need a catalog read before they
become records. `POST /downloads` answers them
`pending` with a `pending_id`. Poll `GET /library/pending/{pending_id}` while `status`
is `resolving` or `queued_for_picker`. For `job_created`, follow each ID in `job_ids`.
The other outcomes are `completed`, `failed` and `removed`. Failed adds remain in
`GET /library/pending` with `last_error` until retried or deleted.

### Disk check

```bash
curl -X POST http://localhost:18080/api/v1/library/check
curl -X POST http://localhost:18080/api/v1/library/check -d '{"kind":"albums","id":"1463409338"}'
curl http://localhost:18080/api/v1/library/check
```

Stats the stored path of every done slot (audio files, not sidecars or covers) of the
library or of one record, in the background, and marks the missing ones `missing`. It
never marks a found file, moves a file or queues a download; reset with `states:
["missing"]` to download them again. Two guards: `download.downloads_dir` must exist (`503
downloads_dir_unavailable`), and when more than half the checked files are missing the
check marks nothing and ends with `aborted_reason: "too_many_missing"` unless the body sets
`force: true`, so an unmounted share does not mark a whole library missing. One check runs
at a time (`409 check_running`). `POST` answers `202 {check}`; `GET` answers the running or
last `{check}` (`{id, trigger, scope, started_at, finished_at?, checked, missing,
aborted_reason?}`, `null` before the first; a finished check of a record removed since is
skipped), and the overview feed sends `check_updated` as it moves on.

## Downloads

### Create

```bash
curl -X POST http://localhost:18080/api/v1/downloads \
  -H 'Content-Type: application/json' \
  -d '{"urls":["https://music.apple.com/us/album/example/123456789?i=987654321"],
       "overrides":{"quality_priority":["alac","aac"]}}'
```

`urls` is a list; each entry may itself hold several URLs separated by whitespace, commas
or semicolons, up to 100 in all. `include` picks an artist link's Apple Music shelf (`all`,
the default, `albums`, `singles`, `live`, `compilations`, `appears_on`, or `raw`; see below)
and is ignored for every other link type. Each
URL is reported back in `results[]` with a `status`
and, unless it was accepted, an `error` object `{code, message, details?}`:

| `status` | `error.code` |
| --- | --- |
| `accepted` | — (`resource` names the record; `job` is its queued run, absent when the record waits for a retry, the queue is full, or a running run of the record downloads the rest first) |
| `pending` | — (use `pending_id` to [track resolution](#library) before a job exists) |
| `already_downloaded` | — (`resource` names the record; every wanted track is done, nothing was queued) |
| `invalid` | `invalid_url`, `unsupported_input`, `decryptor_unavailable` (`details`: `storefront`, `supported_storefronts` when no signed-in account or remote wrapper serves the storefront the run reads in), `invalid_configuration` |
| `duplicate_in_request` | `duplicate_in_request` |
| `duplicate_active` | `duplicate_active` (`existing_job_id` names the running job; the link asked for nothing it does not already take) |
| `queue_full` | `queue_full` |
| `error` | `store_error`, `internal_error` — the server failed; the same submit may succeed when retried |

The response is `202` with `{accepted, rejected, results}` when at least one URL was
taken (`accepted`, `pending` and `already_downloaded` all count). When none was, it is an
error whose `details` is that same body: `500 store_error` if any URL failed in the job
store (`500 internal_error` if the only server failure was an unexpected validator error),
else `422 no_urls_accepted`.

An album link, an album-track link, a song link whose song an album record already lists
and a catalog playlist (`pl.`) add or extend a [record](#library), set the failed,
given-up and missing slots of what the link names pending, and queue its run when the
record needs one. A record with an active run answers `duplicate_active` with that run's
id, unless the link wants tracks the record did not: the whole album after one of its
songs, say. That is `accepted`, with the run as `job` while it is still queued (it takes
the new tracks), else without a `job`: the scheduler queues a run for them once the
running one ends. Every download is a new job. A record is
read in its pinned storefront (`pinned_storefront`): the link's when an account serves it,
else the default account's, so a `jp` link downloads the `jp` track list with a `jp`
account and the default account's list without one. An active account (or configured remote
wrapper) must serve the pinned storefront, else the link is `decryptor_unavailable` naming both. A station link is a one-off run read in
its own storefront. An artist link adds the releases `include` picks from Apple Music's
native artist views: `all` (the default, the deduplicated union of the four primary shelves
`full-albums`, `singles`, `live-albums`, and `compilation-albums`, excluding `appears-on-albums`),
`albums` (`full-albums`), `singles` (`singles`), `live` (`live-albums`), `compilations`
(`compilation-albums`), `appears_on` (`appears-on-albums`), or `raw` (API/CLI/MCP only —
Apple's unfiltered `/artists/{id}/albums` relationship, alternate editions and guest credits
included).

For album links carrying `?i=<song_id>`, `catalog.album_track_url_mode` decides the task
type: `song` (default) treats it as a single-song job using the `i` parameter, `album`
ignores `i` and downloads the whole album.

### Job overrides

`overrides` overlays the quality keys of the runtime `download` config for the records and
runs the submission adds. Omitted fields keep the global value; a value that fails validation
is `422 invalid_overrides`.

| Field | Notes |
| --- | --- |
| `quality_priority`, `codec_alternative` | Codec order and whether to fall back to the next codec |
| `alac_max_sample_rate`, `alac_max_bit_depth` | ALAC limits |
| `lossless_format`, `flac_compression_level` | Lossless output container (`alac` or `flac`) and FLAC compression level (`0..8`) |

Everything else comes from the runtime config for every job: directories, path templates,
lyrics, covers, `max_attempts`, `check_integrity`, and the media-user-token
(from the signed-in account or manual token). Every enabled hook (webhooks stored in
`amdl.db` and any `exec` hooks in `hooks.yaml`) whose `events` and
`job_types` match runs for every job. Any other field, at the top level (`force`,
`media_user_token`) or inside `overrides` (`force_overwrite`, `hooks`, `downloads_dir`,
`media_user_token`, ...), is `400 invalid_request` naming the unknown field. To download
again, [reset](#library) the record.

The overrides are stored on the record, the latest add's winning until one of its tracks
is done, and copied into each of its runs, so they apply on a retry and after a restart.
An add of a record with done tracks keeps its overrides: another quality of those tracks
is `POST /library/{kind}/{id}/download` with `codec`.
A job row written before the other fields were removed is read with them ignored, and its
terminal write drops them.

### Radio stations

Station links (`https://music.apple.com/us/station/.../ra.xxxx`) are supported when they
resolve to a track list — personalised and curated stations. They need an Apple Music
subscription token (`media-user-token`), which the in-process native engine mints
automatically for any signed-in account (or from a manual token override).

```bash
curl -X POST http://localhost:18080/api/v1/downloads \
  -H 'Content-Type: application/json' \
  -d '{"urls":["https://music.apple.com/us/station/example/ra.978194965"]}'
```

Live stations such as Apple Music 1 have no static track list; they record a time-bounded
`.m4a` clip controlled by `download.radio_duration_seconds` (default 30 s, range 1–3600 s).
Personalised and curated station tracks come from Apple's rolling "next tracks" list, so one download
captures whatever is offered at that moment rather than a fixed catalogue. Output goes to
its own directory per `download.station_path_format`, outside the library that songs,
albums and artists share (`download.library_path_format`).

A token also unlocks private-playlist artwork: the public catalog has no cover for a
private playlist, so with a token the backend reads it from the library copy as the user.
Without one the playlist still downloads, just without its cover.

### Query, cancel, retry, move, delete

```bash
curl http://localhost:18080/api/v1/downloads/{job_id}
```

Returns `{job, items, hooks, event_cursor}`. A record's run has one item per planned slot,
with its `slot`. A finished item (`completed` or `skipped_existing`) carries `output_path`, the absolute path of its file on the machine
that runs the backend, fixed when the track was written; the console's Files section
shows the folder it sits in. An item
that is not finished omits it, and the item events on the stream follow the same rule.

```bash
curl 'http://localhost:18080/api/v1/downloads?limit=20&offset=0&status=failed,cancelled&type=album&q=beta&sort=updated_at&order=desc'
```

Parameters: `limit` (default 50, max 200), `offset`, `status`, `type`, `resource_kind`
(`album`, `playlist`, or `none` for the runs of no record: stations, a library playlist
without a catalog id and the 1.x history) and `resource_id` (one record's runs), `trigger`, `current=true`
(leaves out a run once its record, or a station's link, has a newer run, and a run of a
complete record with no failed, given-up or missing slot), `q` (substring of
the title, artist name or input), `sort` (`created_at` | `updated_at` | `queue_order`), `order`
(`asc` | `desc`); other parameters are ignored. `sort=queue_order` lists the queued jobs in
run order (with `order=asc`, the next to start first) ahead of every other job; combine it
with `status=queued` to page through the queue. Jobs that tie on the sort field, such as a batch submitted in one request,
list in submission order whichever `order` is asked for, so a batch reads in paste order.
Multi-value parameters accept repeated keys or comma-separated values. The response adds `status_counts` (for the same
filter), `total`, `limit`, `offset` and the global `event_cursor`.

Every job carries `total_items` (tracks the input resolved to) and four disjoint item
counters, always present: `completed_items` (written by this job), `skipped_items`
(already at the slot's path, or `unavailable`: not offered), `failed_items` and
`cancelled_items`. `resource` names the record a run downloads for (absent for a station),
`trigger` what started it (`manual`, `library_sync`, `artist`, `retry`, `reset`,
`import_1x`) and `priority` its class (`0` download now, `1` manual, `2` the library
monitor's): queued runs start by class, then `queue_order`. They are derived from the job's
items on every read, so a running job's counters match its `items`. `progress` (0 to 1, to
three decimals) is the job's overall progress, the mean of its tracks' stage-weighted
progress as the console's album bar shows it (`internal/progress#Overall`): below 1 while
a track has not finished, 1 once the job completed. It is derived on every read too, and
event payloads leave it out. `started_at` is set
when a worker first starts the current run and kept across restarts; a retry starts a
new run and clears it. `finished_at` is set when the job reaches a terminal status and
cleared by a retry. Both are RFC 3339 and absent until set.
A queued job carries `queue_order`, its place in the run order: when a worker frees up it
starts the queued job with the lowest value, so a client sorts the queue ascending by it.
The values are sparse and only their order means anything; running and finished jobs omit
the field.

```bash
curl -X POST http://localhost:18080/api/v1/downloads/{job_id}/cancel
```

```bash
curl -X POST http://localhost:18080/api/v1/downloads/{job_id}/retry
```

Only `failed` and `cancelled` jobs can be retried: otherwise `409 job_not_retryable`, as for
a job whose stored download overrides cannot be read (remove it and add its link again).
Only a `queued` or `running` job can be cancelled: a `completed` or `failed` one is
`409 job_not_cancellable`, and a `cancelled` one answers `200` again. Cancel on a record's
run pauses the record (clients label it Pause); a station's run is cancelled.
A retry is a new job: for a record's run it resumes the record, re-arms its failed,
given-up and missing slots and answers `202 {status: "queued", job}`, `200 {status:
"already_downloaded"}` when every wanted track is done, or `200 {status: "waiting"}` when
slots are left that no run takes now (a full queue, which the scheduler fills later, or a
record gone from the catalog).
A run of no record is retried as an add of its link: an album, song or catalog playlist
link (the 1.x history among them) becomes a record or joins its record, answering as a record's
run does, and a station queues the same link again; a full queue is `503 queue_full`. A record
or link that already has a queued or running job is `409 duplicate_active`.

```bash
curl -X POST http://localhost:18080/api/v1/downloads/{job_id}/move -d '{"before":"<job_id>"}'
```

Changes which queued job starts next. The body sets exactly one of `before` or `after`
(another queued job's id) and `to` (`first` or `last`); anything else is
`400 invalid_request`. The answer is `200 {job}`, the job with its new `queue_order`. A job
that is not queued, or an anchor that is not, is `409 job_not_queued` (the message names
it). A new job, a retried or resubmitted one and a moved one change only their own `queue_order`, so the
overview feed's `download_upserted` for the moved job is all a client needs to re-sort;
when no value is left between the new neighbors, the server renumbers the queue and
records a `job_moved` for every job whose value changed. After a restart, the jobs that
were running go ahead of the queued ones, which keep their order.

```bash
curl -X DELETE http://localhost:18080/api/v1/downloads/{job_id}
```

Deletes a terminal job's history and answers `200 {status: "deleted", deleted: "job"}`.
Its record and files stay. A job that is queued, running, finalizing or running a hook is
`409 job_active`. With `?record=true` a record's run deletes its record instead, with the
record's other runs, as `DELETE /library/{kind}/{id}` does (files stay; `409 run_active`
while a run of it is queued or running), and answers `{status: "deleted", deleted:
"record", resource}`; a station's run is deleted alone. The desktop app, the console, the
CLI and the MCP server delete a run that way.

## Events

```bash
curl -N 'http://localhost:18080/api/v1/downloads/{job_id}/events?cursor=<event_cursor>'
curl -N 'http://localhost:18080/api/v1/downloads/events?cursor=<event_cursor>'
```

The per-job stream replays the job's events after the cursor, then streams new ones; each
SSE event is named after the event type and its `id` is the event id. It ends once the
job is terminal and every hook has finished. A client that already has everything gets
`204 No Content`, which makes `EventSource` stop reconnecting. A browser reports any
non-200 answer as a generic `error`, so a client whose stream closed refetches
`GET /downloads/{job_id}` to tell "finished" from "broken".

`GET /api/v1/downloads/events` is the cross-job overview feed: it pushes only the
milestones that change how a job appears in the list, so a client can render the whole
downloads page without subscribing to each job. Messages are named `download_upserted`
(data: `{type, job, event_id, status_counts}`, the job's current snapshot),
`download_deleted` (`{type, job_id, event_id, status_counts}`), `resource_updated`
(`{type, resource_kind, resource_id, resource, event_id, status_counts}`, the record as
`GET /library/albums` lists it, sent right after the `download_upserted` of a record's run
and after a `record_changed`), `resource_deleted` (`{type, resource_kind, resource_id,
event_id, status_counts}`, after a `record_changed` of a record that is gone) and
`check_updated` (`{type, check, event_id, status_counts}`, a disk check that
started, moved on or ended; no event, so it carries the `event_id` already reached), and
`state_invalidated` (`{type, invalidation: {domain, rev}, event_id, status_counts}`, a
control-plane invalidation beacon for `cloud_library`, `accounts`, `config`, `wrapper`, `library_sync`,
`hooks`, `stats`, `logs`, `system`, or `upgrades`; no persisted event, so it carries the
`event_id` already reached and clients refresh only the affected endpoint(s) they display,
invalidating cached control-plane state on reconnect);
`status_counts` is global.
`event_id` is also the SSE id and only moves forward; a resent message is idempotent.
A move in the queue is a milestone too: queued jobs sort by `queue_order`, so a client
re-sorts on the upsert.
Progress has no milestone, so every 2 seconds (`internal/api#feedProgressInterval`) the
feed also sends `download_upserted` for each running job whose `progress` moved since it
last sent it, with the `event_id` already reached. The feed never ends on its own. It is the only stream that delivers a motion artwork resolved
after a job finished.

Each event is `{id, job_id, item_id?, type, phase?, message?, payload?, created_at}`
(the `Event` schema), and `payload` is a JSON object. Job lifecycle events carry the same
public snapshot fields as the REST `Job`; item events carry the same fields as the REST
`JobItem`, plus event-only fields such as `download_attempts` and `will_retry`. So after
one initial `GET`, a client can merge subsequent events directly — no re-fetch is needed
on `item_completed`, `item_failed`, `item_skipped` or job-terminal events.

Event types (the `EventType` enum in the spec; Go constants in `internal/domain`):

| | |
| --- | --- |
| Job lifecycle | `job_queued`, `job_started`, `job_recovered`, `job_moved` (new `queue_order`), `job_finished`, `job_failed`, `job_cancelled`, `job_deleted` |
| Resolution | `resolved_input`, `motion_artwork_resolved` |
| Item progress | `item_progress` (its `phase` is the item status), `item_completed`, `item_failed`, `item_skipped`, `item_unavailable` (the slot is not offered), `lyrics_refreshed` (a lyrics reset wrote the lyrics) |
| Codec and retries | `codec_selected`, `codec_fallback`, `codec_failed`, `operation_retry`, `operation_exhausted`, `operation_recovered`, `alac_repaired`, `integrity_overruled`, `load_balanced` |
| Hooks | `hook_started`, `hook_succeeded`, `hook_notice`, `hook_file_updated`, `hook_failed` |
| Records | `record_changed`: a record changed outside its runs (paused, resumed, reset, added to, asked for again, deleted, files found missing); its `job_id` is empty, its payload is `{resource_kind, resource_id}`, and a record keeps only its latest one |
| Other | `standalone_cover_failed` |
| Not emitted since 2.0 | `job_retried`, `item_overwrite`: a retry is a new job; they stay so 1.x history decodes |

A `load_balanced` summary appears only when multiple local accounts served requests
or a cross-region request succeeded. It includes `primary_requests`, `cross_region_requests`,
`cross_region_refusals` and `cache_hits`. Each of `cache_hits.m3u8`, `cache_hits.webplayback`
and `cache_hits.key` contains `memory` and `disk` counts. Cache hits alone produce no activity event.

A retry inside a codec attempt is an `operation_*` event whose `phase` is the codec.
`job_deleted` and `motion_artwork_resolved` have no payload. Only the list-level
milestones reach the overview feed: the job lifecycle types, `resolved_input`,
`motion_artwork_resolved`, `item_completed`, `item_skipped`, `item_unavailable`,
`lyrics_refreshed`, `item_failed` and `record_changed`.
`item_progress` events are kept while a job runs and deleted when it finishes; the
item rows keep their final state. When an active stage exceeds its slow-step
threshold or retries a slow CDN edge, the `JobItem` snapshot (in both
`item_progress` SSE payloads and `GET /api/v1/downloads/{id}`) carries a
transient `wait_notice` object (`{code, stage, since, detail}`) so clients can
surface the wait cause and live elapsed time beside the status without extra
polling or database writes. It is cleared automatically once the stage advances
or the item finishes.

`download.progress_event_interval_ms` (default 500, range 0–10000) is the minimum gap
between two `item_progress` events for the same item in the same state. It throttles only
the download and decrypt meters (and `progress.download_bytes`, which moves with the download
meter); status changes, stage marks and one-shot events always
publish immediately. A value held back by the interval is flushed just before whatever
event supersedes it, so the last percentage before a state change is never lost and a
client resuming from a cursor sees the same sequence as a live one. It is read once when
a job starts.

## Link lookup

```bash
curl -X POST http://localhost:18080/api/v1/lookup \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://music.apple.com/us/album/igor/1463409338"}'
```

```json
{"input":"https://music.apple.com/us/album/igor/1463409338","type":"album","storefront":"us",
 "id":"1463409338","title":"IGOR","artist_name":"Tyler, The Creator",
 "artist_url":"https://music.apple.com/us/artist/tyler-the-creator/420368335",
 "artwork_url":"https://is1-ssl.mzstatic.com/image/thumb/…/886447710180.jpg/{w}x{h}bb.jpg",
 "artwork_bg_color":"f1a8bf","artwork_text_color1":"171615","artwork_text_color2":"272021",
 "artwork_text_color3":"423337","artwork_text_color4":"4f3b41","release_date":"2019-05-17",
 "genre":"Hip-Hop/Rap","track_count":12,"content_rating":"explicit","apple_digital_master":true,
 "audio_traits":["lossless","lossy-stereo"],
 "resource":{"kind":"album","id":"1463409338","state":"partial","tracks_done":9,"tracks_wanted":12,
   "withheld_count":0,"wanted_all":true,"paused":false}}
```

Previews one link without creating a job, so a client can show the cover, title and artist
as soon as a link is pasted. The link is parsed exactly as a submission parses it: `type`
and `id` are what the job would be, and the `?i=` of an album link follows
`catalog.album_track_url_mode` (reported as `track_id` either way). The metadata fields
have the names and meaning of the job fields; `track_count` is the number of songs a
download would contain (absent for artists and stations, whose track lists are not read),
a song or album carries Apple's `audio_traits` as search hits do, and a station adds
`needs_media_user_token`. Each type costs light catalog reads only (an
album or playlist pages through its track list): never the animated-cover or Enhanced
HLS reads, never a station's next-tracks feed, at most 15 seconds in all.

A song, album or playlist is read in the default account's storefront, as a download with
no pin is, so its `track_count` is what that download gets and a link the storefront lacks is `404
catalog_not_found`; `storefront` stays the link's. A station is read in its own storefront.
An album, playlist or song amdl keeps a record of carries `resource` (a [record
mark](#record-marks)).

The body is `{url}` only. A private playlist's cover is read with the signed-in account's
media-user-token; the token is never echoed.

| Case | Answer |
| --- | --- |
| `url` missing, unknown body field | `400 invalid_request` |
| Not an Apple Music link the backend parses | `400 invalid_request` |
| A music video or a live radio station | `400 invalid_request`, `details.link` |
| Apple has no resource with the link's id (its 404) | `404 catalog_not_found`, `details.link` |
| The catalog read fails otherwise | `502 upstream_error`, `details.link` |
| No answer within 15 seconds | `504 upstream_timeout`, `details.link` |

`details.link` carries `input`, `type`, `storefront`, `id` and `track_id` of the parsed
link, so the client can still show what was pasted.

## Catalog search

```bash
curl 'http://localhost:18080/api/v1/search?term=Taylor+Swift&storefront=us&limit=2'
```

```json
{"term":"Taylor Swift","storefront":"us",
 "songs":{"items":[{"id":"6814997425","type":"song","name":"Patient Zero",
   "url":"https://music.apple.com/us/song/patient-zero/6814997425",
   "artwork_url":"https://is1-ssl.mzstatic.com/image/thumb/…/{w}x{h}bb.jpg","artwork_bg_color":"2b080c",
   "artist_name":"Taylor Swift","album_name":"The Life of a Showgirl: The Encore",
   "release_date":"2026-09-24","genre":"Pop","duration_ms":225868,"apple_digital_master":true,
   "audio_traits":["atmos","lossless","lossy-stereo","spatial"]}, …],"next_offset":2},
 "albums":{"items":[{"id":"6814997249","type":"album","name":"The Life of a Showgirl: The Encore",
   "url":"https://music.apple.com/us/album/the-life-of-a-showgirl-the-encore/6814997249",
   "artist_name":"Taylor Swift","release_date":"2026-09-24","track_count":16,
   "content_rating":"explicit",
   "resource":{"kind":"album","id":"6814997249","state":"complete","tracks_done":16,
     "tracks_wanted":16,"withheld_count":0,"wanted_all":true,"paused":false}, …}, …],"next_offset":2},
 "playlists":{"items":[{"id":"pl.2553030a768547e9ab3e91230de8439f","type":"playlist",
   "name":"Lo-fi beats to study, work, sleep and relax to",
   "url":"https://music.apple.com/us/playlist/lo-fi-beats-to-study-work-sleep-and-relax-to/pl.2553030a768547e9ab3e91230de8439f",
   "artist_name":"BeatTape", …}, …],"next_offset":2},
 "artists":{"items":[{"id":"159260351","type":"artist","name":"Taylor Swift",
   "url":"https://music.apple.com/us/artist/taylor-swift/159260351","genre":"Pop", …}]}}
```

Searches the Apple Music catalog for songs, albums, playlists, artists and music videos,
one page per group in Apple's relevance order. A song may include `lyric_snippet` when
the catalog supplies a matching excerpt. Search creates no download jobs.

| Parameter | Meaning |
| --- | --- |
| `term` | Required. Runs of white space count as one space; at most 200 characters. |
| `types` | A comma-separated or repeated subset of `songs`, `albums`, `playlists`, `artists` and `music-videos`. All five are included by default. The response key for videos is `music_videos`. |
| `storefront` | A two-letter storefront code, normally one a logged-in account serves (`GET /accounts` lists their `region`); each hit's `url` carries it. Default `default_storefront` from `GET /system`. |
| `limit`, `offset` | Hits per group, 1-50 (default 10), and where each group's page starts (default 0). |

For autocomplete, `GET /api/v1/search/suggestions?term=tyc&storefront=us` returns
`{term, storefront, suggestions}` with an array of strings in catalog order. It accepts
the same `term` and `storefront` as search. Its `limit` ranges from 1 to 10 and defaults to 6.

Each requested group is there, `items` empty when Apple has nothing, and carries
`next_offset` when Apple has more: pass it as `offset` with that group alone in `types` to
read the next page. Apple reports no totals.

A hit's `url` is ready to submit to `POST /downloads` and downloads exactly that item: a
song's is a `/song/` link, which `catalog.album_track_url_mode` cannot turn into the whole
album. The metadata fields have the names and meaning of the `POST /lookup` fields.
A playlist hit has `type` `playlist`, the curator as `artist_name` and no `track_count`:
the catalog states none. `audio_traits` is Apple's list for the song, album or playlist, such as `lossless`,
`hi-res-lossless`, `atmos` and `spatial`, when the catalog sends one.

A hit amdl keeps a record of carries `resource`, a [record mark](#record-marks): an album's
or playlist's own record, a song's album record with `song_state`. When the store cannot be
read the hits come back unmarked rather than failing the search.

`in_apple_library` says whether the item is in the Apple Music library of the account that serves the search's storefront, else of the default
account ([Apple library](#apple-library)). The search asks Apple for its own mark on songs, albums
and playlists with the media-user-token, at no extra request; where Apple leaves it out,
and always for artists, the local Apple library cache answers once that kind has
completed a full sync. The field is absent when neither can tell. A token Apple refuses
never fails the search: it is asked again without the token. `GET /artists/{id}/albums`
marks its artist and albums from the cache.

### Artist albums

```bash
curl 'http://localhost:18080/api/v1/artists/159260351/albums?storefront=us&limit=25'
```

Returns `storefront`, the `artist` as a search hit, and `albums`, one page of the artist's
albums in the order an artist download takes them, as album hits with `next_offset`,
each with its `resource` as in a search. `limit` is 1-100 (default 25). The
artist and the page are read at once, so every page carries the artist.

For shelf previews, `sections` lists available categories. The default `include=all`
covers albums, singles, live releases and compilations. Use `release_groups` to count
a custom selection without duplicates. Add each group's `count` once if any of its
`shelves` are selected. `track_count` is optional.

| Case | Answer |
| --- | --- |
| No `term`, a bad `types`, `storefront`, `limit` or `offset`, an artist id that is not digits | `400 invalid_request` |
| Apple answers 404 (an unknown artist id) | `404 catalog_not_found` |
| The catalog read fails otherwise (an unknown storefront included) | `502 upstream_error` |
| No answer within 10 seconds | `504 upstream_timeout` |

### Album

```bash
curl 'http://localhost:18080/api/v1/albums/1783644603?storefront=cn'
```

```json
{"storefront":"cn","id":"1783644603","url":"https://music.apple.com/cn/album/1783644603",
 "title":"迷跡波","artist_name":"MyGO!!!!!","artist_url":"https://music.apple.com/cn/artist/mygo/1653702916",
 "artwork_url":"https://is1-ssl.mzstatic.com/image/thumb/…/198704278525_Cover.jpg/{w}x{h}bb.jpg",
 "artwork_bg_color":"4e808e","artwork_text_color1":"030607","artwork_text_color2":"131313",
 "artwork_text_color3":"121e22","artwork_text_color4":"1e282b","release_date":"2023-11-01",
 "genre":"动画","track_count":13,"disc_count":1,"apple_digital_master":true,
 "audio_traits":["hi-res-lossless","lossless","lossy-stereo"],
 "resource":{"kind":"album","id":"1783644603","state":"partial","tracks_done":1,"tracks_wanted":13,
   "withheld_count":0,"wanted_all":true,"paused":false},
 "tracks":[{"id":"1783644604","url":"https://music.apple.com/cn/song/%E8%BF%B7%E6%98%9F%E5%8F%AB/1783644604",
   "disc_number":1,"track_number":1,"name":"迷星叫","artist_name":"MyGO!!!!!","duration_ms":211373,
   "apple_digital_master":true,"audio_traits":["hi-res-lossless","lossless","lossy-stereo"],
   "has_lyrics":true,"state":"done"}, …]}
```

Returns the album's metadata and `tracks`, its songs in disc and track order: the songs an
album download takes, music videos excluded. The metadata fields have the names and meaning
of the `POST /lookup` fields (`track_count` is the length of `tracks`, `disc_count` the
highest `disc_number`), and `url` downloads the whole album when submitted to
`POST /downloads`. A song has `id`, `url` (a `/song/` link that downloads that song alone),
`disc_number` (1 when the catalog sends none), `track_number`, `name` and, when the catalog
has them, `artist_name`, `duration_ms`, `content_rating`, `apple_digital_master`,
`audio_traits` and `has_lyrics`. The whole list comes in one answer; there is no paging.
`storefront` is a two-letter code, default `default_storefront` from `GET /system`.

With `catalog.motion_artwork_enabled` on, the album's animated cover is read alongside it:
`motion_artwork_url`, `motion_artwork_tall_url` and the square cover's palette
(`motion_artwork_bg_color`, `motion_artwork_text_color1` to `4`) have the names and meaning
of the job fields. The read is optional: the fields are absent when the album has no animated
cover, the read fails, or it does not answer within 1.5 seconds of the album's own read, and
the album answers either way.

`resource` is the album's record and each song's `state` its main slot's `audio_state`
there; both are absent when amdl has no record of the album.

### Playlist

```bash
curl 'http://localhost:18080/api/v1/playlists/pl.f4d106fed2bd41149aaacabb233eb5eb?storefront=cn'
```

Returns a catalog playlist in the shape of the album answer: `title`, `artist_name` (the
curator), `artwork_url` and its palette, `track_count`, `audio_traits`, `resource` and
`tracks`, its songs in the playlist's own order, each on `disc_number` 1 with `track_number`
its place in the list from 1. The album-only fields are absent. `url` downloads the whole
playlist when submitted to `POST /downloads`, a song's `url` that song alone, and each
song's `state` is its main slot's `audio_state` in the playlist's record. The whole list
comes in one answer, within 15 seconds.

| Case | Answer |
| --- | --- |
| An id that is not a catalog playlist id (`pl.…`), a bad `storefront` | `400 invalid_request` |
| Apple answers 404 (an unknown playlist id, or one the storefront does not have) | `404 catalog_not_found` |
| The catalog read fails otherwise | `502 upstream_error` |
| No answer within 15 seconds | `504 upstream_timeout` |

### Record marks

`resource` on a search hit, a lookup and the album page is `{kind, id, state, tracks_done,
tracks_wanted, withheld_count, wanted_all, active_job_id?, paused, song_state?}`, read from
the [records](#library) and never from the disk: a file moved away still counts until a disk
check marks it missing. A song is marked with the album record that holds it and its main
slot's state as `song_state`. An object amdl has no record of has no `resource`.
`wanted_all` is false for an album record of songs added one by one: its `state` and counts
cover those songs, so a `complete` one holds the whole album only when `tracks_done`
reaches the album's track count less `withheld_count`. The console, the desktop app and the
TUI show it as partly downloaded otherwise, and their Download adds the whole album, which
queues a run for the tracks it lacks.

| Case | Answer |
| --- | --- |
| An album id that is not digits, a bad `storefront` | `400 invalid_request` |
| Apple answers 404 (an unknown album id, or one the storefront does not have) | `404 catalog_not_found` |
| The catalog read fails otherwise | `502 upstream_error` |
| No answer within 15 seconds | `504 upstream_timeout` |

## Quality probe

```bash
curl -X POST http://localhost:18080/api/v1/quality \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://music.apple.com/cn/album/1580904295"}'
```

Reports the available codecs and audio quality for a song, album, playlist, artist
or station URL without creating a job. It reuses the download
path's region validation, collection resolution, metadata refresh, retries, concurrency
scheduling, HLS source selection and codec/ALAC filtering rules. Enhanced HLS
supplies streaming codecs (`alac`, `ec3`, `ac3`, `aac`, `he`, etc.), while
`aac-classic` uses a separate Classic asset lookup when Enhanced HLS is absent. Apple's 404 for
the link's id or a track's is `404 catalog_not_found`; any other failure of the lookup,
including a URL it cannot parse, is `502 upstream_error`.

The probe checks the catalog and device masters for split AAC and HE-AAC
offerings, sharing one device lookup and reading each distinct master at most
once per track occurrence per attempt. Retries follow `download.max_attempts`. It does
not read individual media playlists, verify media segments or enter encrypted media
transfer. Region validation requires a signed-in account serving the URL's storefront.

All link types return per-track `tracks`; a song returns one element, collections keep
Apple Music's original order and duplicate track occurrences. Stations use the account's
`media-user-token`.

## Processing rules

[Processing rules](processing-rules.md) control new output paths and text
tags. A JSON document can describe one rule or an ordered bundle. Rule IDs, order and
activation live on the server. See the [agent guide](processing-rules-ai.md)
for an executable example and the [schema](processing-rules.schema.json).

| Method and path under `/api/v1` | Effect |
| --- | --- |
| `GET /rules/catalog` | Return available actions, fields, [editable presets](processing-rules.md), `schema`, GitHub `guide_url` and a short prompt (`ai_guide`) containing that URL. Only the prompt follows `Accept-Language` (English by default, also `zh-Hans`, `zh-Hant` and `ja`). |
| `GET /rules` | List the saved rules in execution order. |
| `POST /rules/check` | Send the rule or bundle as a string in `document`, optionally fenced as JSON. Invalid input returns 422. Valid input returns 200 even if tests fail. |
| `POST /rules/import` | Send the same body to append enabled rules with new IDs. Returns only the added `rules`. Validation or test failures return 422 `invalid_rule`. Each successful repeat appends another copy. |
| `GET /rules/export` | Return `{"version":1,"rules":[...]}` in execution order, including disabled rules. IDs and activation are omitted. |
| `GET /rules/samples` | List `samples` with `label`, `album_id`, `song_id` and a nested `sample`. Accepts optional `album_id` and `limit` query parameters. |
| `POST /rules/preview/library` | Send an object containing any of `draft_rule`, `isolated`, `album_id` and `limit` to preview the selected tracks with current settings. |
| `POST /rules/preview` | Preview a `draft_rule` and sample metadata using current settings. Set `isolated` to true to exclude saved rules. |
| `PUT /rules/{id}` | Save a `document` or patch individual fields. `create_only: true` rejects an existing ID with 409. Invalid rules and failed tests return 422 without changing the stored rule. |
| `PUT /rules/order` | Supply all rule IDs in order as `ids`. |
| `DELETE /rules/{id}` | Delete one saved rule. |

For `kind: "rule"`, the check report includes `document`, `verified` and
`results`. For `kind: "bundle"`, it includes the normalized `bundle`, chain
`results` and individual reports in `rules`. The overall `verified` flag
requires at least one test and no failures. Input limits are 128 KiB per
rule and 1 MiB per bundle of 1–32 rules. The IDs `catalog`, `check`, `order`,
`preview`, `import`, `export` and `samples` are reserved regardless of case.

Both library operations select 20 tracks by default, capped at 50, ordered
by recent album update and track sequence. They use catalog records and
primary audio properties from SQLite without reading tags from files.
The preview returns `total`, `matched`, `changed` and `items`. Each item
carries the sample identifiers, label and a `preview`. A match means the
draft conditions passed. All tracks count when no draft or conditions are
supplied. A change means the path or at least one tag changed across the
whole evaluated pipeline. Set `isolated` to exclude saved rules.

## Config and hooks

```bash
curl http://localhost:18080/api/v1/config
curl -X POST http://localhost:18080/api/v1/config/reload
curl -X POST http://localhost:18080/api/v1/config/test-network \
  -H 'Content-Type: application/json' \
  -d '{"target":"catalog_proxy","value":"socks5://127.0.0.1:40000"}'
```

`POST /api/v1/config/test-network` probes a candidate `catalog_proxy` URL (`HEAD` to
`amp-api.music.apple.com`), `media_cdn_ip` address/pool (one or more comma-separated IPs
probed concurrently via TLS + HTTP/1.1 `HEAD` with `aod.itunes.apple.com` SNI and `Host`),
`remote_wrapper` URL, or `alac_repair_remote` URL (`GET /v2/health` against a configured
`http://` or `https://` endpoint implementing [alac-repair-protocol.md](alac-repair-protocol.md), with
optional `token`) without saving it, answering `200` with
`{succeeded, latency_ms, detail?, error?}` (or `422 invalid_config` when the candidate fails
validation). An empty `value` tests the default direct/environment route or system DNS.

To enable background selection, send
`{"download":{"media_cdn_auto":true}}` to `PUT /api/v1/config`.
The backend runs independently of the client. A new audio transfer
preempts a background test. Only a verified route change affects new
transfers. To restore the saved `media_cdn_ip`, set the switch to `false`.

While enabled, config responses include `media_cdn_status` alongside
`config`. Its `effective_value` is the IP list for the next transfer
(empty for system DNS). Optional `measured_at` records when this choice
was verified. The `state` is `pending`, `testing`, `ready`, `standby`
(waiting for use), `offline`, `unavailable` (inconclusive or failed) or
`simulated`. Changes invalidate the `config` domain on the overview feed.
The backend never writes this choice into `config.download.media_cdn_ip`.

`POST /api/v1/config/media-cdn/optimize` starts a manual download benchmark and
returns `202` with the current snapshot. A second POST during a run joins that run.
Omit `current_value` to benchmark the saved IPs, or pass a draft such as
`{"current_value":"192.0.2.1, 192.0.2.2"}`. An explicit empty string selects system
DNS even when IPs are saved. Invalid drafts return `422 invalid_config`. Poll
`GET /api/v1/config/media-cdn/optimize` for progress, or use
`POST /api/v1/config/media-cdn/optimize/cancel` to stop. None of these calls save
settings. These endpoints use a separate snapshot and take priority over
background tests. Draft IPs never become automatic choices.

During `comparing_pools` and `validating`, `done` and `total` count trials across
all routes in the current phase. Completed `presets` show up to three routes,
keeping the original input and DNS visible. Optional `alternatives` lists other
measured routes by descending median speed. Each measured route reports three
chronological `samples_mbps`,
their median `pool_mbps` in MiB/s (including connection setup), and matching
`sample_timeouts` flags. A timed-out sample with at least 1 MiB received
retains its measured rate. Smaller partial samples and errors count as zero.
Controls with fewer than two usable trials keep their samples and omit the
median. The `dns` route has an empty `value` and `ips` array. The snapshot's
`current_value` identifies the original input and is omitted for DNS.

Only a proposed change triggers `validating`. Each participating route reports
its completed four-track trials in `validation_mbps` (aggregate MiB/s, in
round order). The snapshot includes the recording names in `validation_tracks`
and the per-track target in `validation_bytes` when available. A switch requires
`validation: passed`. A `rejected` result retains the original route. An
`unavailable` result leaves all choices unendorsed. The note `keep` means the
original route was retained. The notes `rtt_only` and `inconclusive` mean no
switch could be recommended.

Read the snapshot again before applying a result. Check for `completed` with
the same `measured_at` and an unchanged input. After 15 minutes or a detected
backend network change, GET returns `stale` with empty choices and a note of
`expired`, `network_changed` or `offline`. A suggestion to remove pinned IPs also
becomes `stale` with `dns_changed` if the backend cannot confirm any validated
DNS subnet. This warrants a manual retest. After `offline`, wait for GET to
report `network_changed` before restarting. A fresh POST starts a new run.
To apply a choice, send its `value` as `download.media_cdn_ip` to the regular
config PUT. See [configuration.md](configuration.md#media-cdn-auto-pick)
for the comparison rules and traffic budget.

`GET /api/v1/config` returns every key except the startup-only `server.listen` and
`database.path`, and has no side effects: runtime keys as they run,
restart keys as saved, `locked_keys` (a map from dotted key to override source: `"file"`, `"env"`, or `"cli"`),
and `pending_restart`, the keys whose saved value differs from the running one (a hand edit of a startup-only key in `config.yaml` included).
Next to `config`, `persisted` says whether a `PUT` is written to SQLite (`amdl.db`). `POST /api/v1/config/reload` re-reads the optional `config.yaml` override file (if present),
applies its runtime keys (falling back to `amdl.db` for keys removed from the file), refreshes `locked_keys`, and answers like `GET`. When the file is unreadable or
invalid, the previous config stays active and the answer is still `200`, with
`reload_error` saying why.

`PUT /api/v1/config` updates only changed, unlocked keys in `amdl.db` and never writes `config.yaml`.
Runtime keys apply at once; restart keys are saved in `amdl.db`, listed in the answer's `pending_restart`, and apply on the next start
(`POST /api/v1/system/restart`). It validates both the effective merged configuration and the underlying SQLite configuration, so removing a temporary override later cannot break startup.
Errors: `422 config_key_not_mutable` (a startup-only key: `server.listen` or `database.path`, or an attempt to change a key locked by `config.yaml`, `AMDL_*` env, or CLI flags), listing the dotted key names in `details.keys` (and `details.locked_by` for override-locked keys);
`422 invalid_config` (the result fails validation, or an override file on disk no longer validates); `400 invalid_request` for an unknown key. See [configuration.md](configuration.md).

`GET /api/v1/hooks` returns the master switch plus each entry's name, enabled state, type,
events and job types. A webhook adds its `method`, `max_attempts`, `origin` (scheme and host)
and `header_names`; its path, query, header values and body, and a command or working
directory, are never returned. An opted-in command adds `protocol: "jsonl_v1"`.
While these commands run, `active_runs` lists their hook name, job ID, start and update
timestamps, counters and message. Refresh this snapshot on `hooks` state invalidations.
See [command output](automation.md#command-output) for the result and notice format.

```bash
curl -X PUT http://localhost:18080/api/v1/hooks -d '{"enabled": true}'
curl http://localhost:18080/api/v1/hooks/presets
curl -X PUT http://localhost:18080/api/v1/hooks/ntfy -d '{"preset": "ntfy", "values": {"topic": "amdl-downloads"}}'
curl -X PUT http://localhost:18080/api/v1/hooks/jellyfin \
  -d '{"events": ["job_finished"], "url": "http://jellyfin.local:8096/Library/Refresh",
       "headers": {"Authorization": "MediaBrowser Token=\"KEY\""}}'
curl -X POST http://localhost:18080/api/v1/hooks/jellyfin/test
curl http://localhost:18080/api/v1/downloads/job_01abc/hook-payload
curl -X POST http://localhost:18080/api/v1/hooks/jellyfin/replay -d '{"job_id":"job_01abc"}'
curl -X POST http://localhost:18080/api/v1/hooks/reload
curl -X DELETE http://localhost:18080/api/v1/hooks/jellyfin
```

The write routes update SQLite (`amdl.db`) directly and apply to the next job event (never rewriting `hooks.yaml`). `PUT /api/v1/hooks` sets the master switch. `PUT
/api/v1/hooks/{name}` creates or changes a webhook entry with the keys of
[automation.md](automation.md#job-hooks); an omitted field keeps its value, so a client can
change a hook's events without sending its URL and tokens again. `GET /api/v1/hooks/presets`
lists the services a webhook can be built for — ntfy, Bark, Telegram, Discord, Slack and Gotify notifications, Plex,
Jellyfin, Emby and Navidrome library refreshes, a custom request — with the fields each asks for and
the events a new hook of it runs on. A write with `preset` and `values` has the backend
build `url`, `method`, `headers` and `body` from them, as each service documents, and
records the preset, which `GET` returns as the entry's `preset`; sending `preset` with any
of those four is `400`, and values that do not build (a required field left empty) are
`422 invalid_hook`. A write of a raw request clears the preset. `POST
/api/v1/hooks/{name}/test` sends it once with a sample payload (a finished album titled
"Test from amdl") and answers `200` with `succeeded` and, when it failed, `error`.
`GET /api/v1/downloads/{job_id}/hook-payload` reconstructs the terminal hook JSON payload for a completed,
failed, or cancelled job (`409 job_active` while queued/running); `POST /api/v1/hooks/{name}/replay`
(`{"job_id":"..."}`) sends a saved webhook once with that reconstructed payload and answers `200` with
`succeeded` / `error`. `POST /api/v1/hooks/reload` atomically re-reads `exec` entries from the server's
configured `hooks.yaml` path without restarting (`422` leaves previous `exec` entries active).
Command (`exec`) hooks live in `hooks.yaml` and are read-only via the API: writing, deleting, testing or replaying one is `409 hook_read_only`, and
a body with a `type` other than `webhook` is `400 invalid_request`. A result that would not
load is `422 invalid_hook`.

For a create-only `PUT /api/v1/hooks/{name}`, send `If-None-Match: *` to get
`409 hook_exists` if the name is already in use. To edit a webhook, send its last
known `revision` in `If-Match`. If the entry changed, reload it after `409 hook_conflict`
and review the changes before retrying. A deleted entry returns `404 hook_not_found`.

## Library sync

```bash
curl http://localhost:18080/api/v1/library-sync
```

Watcher status: `enabled` (the master switch `library_sync.enabled`), `interval_minutes`
and `accounts`, one entry per account, the default first: `account_id`, `name`, `region`,
`enabled` (the account's `library_sync` switch), the anchor entry count and the last
pass's result. An account polls while both switches are on and it is active. It answers
even while the feature is disabled, so a client never has to guess.

```bash
curl -X POST http://localhost:18080/api/v1/library-sync/reset -d '{"account":"6f1c…"}'
```

Clears one account's anchor (`account` is optional; absent is the default account;
`404 account_not_found`). The answer is `account`, `cleared` and the new `status`. The next pass re-anchors to the library **as it stands then** and
submits **nothing** — this is "forget history", not "replay history". To re-download an
album, `POST /api/v1/downloads` it. See [automation.md](automation.md).

## Cloud library

Use the exact `account_id` from `GET /api/v1/accounts`. These endpoints access the
account's live cloud library through its native session. They reject region and email
aliases. AMP writes require a native token and reject manual overrides.

| Under `/api/v1/cloud-library` | Operation |
| --- | --- |
| `GET /tracks?account_id=…` | List tracks and the current revision. Set `uploaded_only=true` to limit the results to uploads. |
| `PATCH /tracks` | Submit `account_id` and `edits`, each identifying a `cloud_id` and the fields to change. |
| `DELETE /tracks` | Submit `account_id`, numeric `cloud_ids` and a mode of `everywhere` or `honor_user_setting`. |
| `POST /uploads` | Queue server-side `paths` or a `library` selection with `kind`, `id` and optional `song_ids`. |
| `POST /uploads/file` | Stream one audio file up to 200 MiB with multipart fields `account_id` and `file`. |
| `POST /transfers/preview` | Send `account_id` and an Apple Music `url` for a read-only per-track plan. |
| `POST /transfers` | Start the transfer with the same request. The source storefront must have an active account. |
| `GET /jobs`, `GET /jobs/{job_id}` | List local cloud jobs or read one with its track outcomes. |
| `POST /jobs/{job_id}/cancel`, `POST /jobs/{job_id}/retry` | Cancel an active job or resume a failed or cancelled one. |
| `DELETE /jobs/{job_id}` | Remove a finished job and any staged files. The tracks remain on Apple Music. |

Multipart uploads also accept `strict_mp4_padding` and `allow_duplicate` as `true` or
`false`, a `metadata` JSON string up to 64 KiB (for example `{"title":"Track title"}`),
and an `artwork` JPEG or PNG file up to 32 MiB. Oversized metadata, audio or artwork
returns 413. Padding defaults to on for AAC in MP4 and off for other formats.

Uploads, transfers and retries return 202 with the job. Failed and cancelled multipart
uploads retain the staged audio and artwork for retries. Success or deleting the job
removes both files.

Transfers prefer playable catalog matches in the target region. By default, missing
tracks use `strict_aac` and `temp_only`. Use `local_copy: keep_local` to reuse or save a
local copy. Check the item's reason for a fallback to temporary storage. Direct
`lossless_alac` uploads are unofficial and may be incompatible with some clients.
Choose either `target_playlist_id` or `create_playlist_name` to append tracks in source
order. A retry checks existing playlist membership and reconciles unconfirmed uploads.

## Apple library

The backend keeps a local copy of the Apple Music library of each account whose
`apple_library` switch is on (Apple's "Library": albums, songs, playlists with their tracks,
artists) and serves these routes
from it alone, so browsing makes no Apple request. This is not the download library on
disk. A sync fills the copy (`internal/applelibrary`); it never creates or changes a
download job. It needs the media-user-token ([Wrapper](#wrapper)); without one, or while
Apple refuses it, nothing is synced and the routes serve what is already cached.

```bash
curl 'http://localhost:18080/api/v1/apple-library/albums?sort=added&limit=2'
```

```json
{"kind":"albums","total":342,"offset":0,"synced_at":"2026-11-02T08:30:00Z",
 "items":[{"id":"l.QUFYKuq","catalog_id":"6819973419",
   "url":"https://music.apple.com/cn/album/ghost-sequence-single/6819973419",
   "name":"Ghost Sequence - Single","artist_name":"East Of Eden",
   "artwork_url":"https://is1-ssl.mzstatic.com/…/{w}x{h}bb.jpg","track_count":1,
   "release_date":"2026-10-17","genre":"Rock","date_added":"2026-10-26T15:20:21Z"}, …]}
```

`GET /apple-library/{kind}` lists `albums`, `songs`, `playlists` or `artists` of one account:
`?account=<id>`, absent for the default account, `404 account_not_found` for an unknown one.

| Parameter | Meaning |
| --- | --- |
| `sort` | `added` (default; newest first), `name`, or `artist` (albums and songs). Artists sort by `name` only, their default: Apple gives them no add order. |
| `order` | `asc` or `desc`; default `desc` for `added`, `asc` otherwise. |
| `q` | Keeps items whose name, artist or album contains it (case-insensitive for ASCII letters). |
| `limit`, `offset` | 1-200 (default 50) and where the page starts. |

`id` is Apple's library id (`l.`, `i.`, `p.`, `r.`). `url` downloads the item when
submitted to `POST /downloads`; it and `catalog_id` are absent for an item with no
catalog counterpart (an uploaded or withdrawn song or album, an unshared own playlist,
Favorite Songs). Songs carry `album_name`, `duration_ms`, `track_number` and
`disc_number`; playlists `playlist_kind` (`favorites`, `own`, `editorial`, `replay`,
`shared`), `description` and `last_modified`; an album's `track_count` counts its songs
in the library. An own playlist's `artwork_url` is a direct, expiring link with no
`{w}x{h}`; the others are templates. Before the kind's first full sync, `items` is empty
and `synced_at` absent. `503 apple_library_unavailable` (`details.reason` `no_token` or
`token_refused`) comes only when nothing is cached and no usable token can fill the copy.

`GET /apple-library/playlists/{playlist_id}/tracks` (also with `?account=`) returns a playlist's tracks in order,
`{playlist_id, items: [{position, song_id, catalog_id, url, name, artist_name,
album_name, duration_ms, artwork_url}], total, read_at}`, `404 catalog_not_found` for a
playlist that is not cached. It is how a playlist without a catalog link is shown and its
songs downloaded one by one.

```bash
curl -X POST http://localhost:18080/api/v1/apple-library/sync -d '{"mode":"full","account":"6f1c…"}'
curl http://localhost:18080/api/v1/apple-library/status
```

`POST /apple-library/sync` starts a sync of one account (`account`, absent for the default
account) in the background and answers `202` with that account's entry of the status; its
`current.id` names the sync. `mode` is `full` (default) or `incremental`. A
sync under way answers `409 apple_library_sync_running` with `details.sync_id`; no token,
`503 apple_library_unavailable`. `GET /apple-library/status` answers the two schedule keys
(`sync_interval_minutes`, `full_sync_hours`) and `accounts`, one entry per account, the
default first. An entry has `account_id`, `name`, `region`, `default`, `enabled` (the
account's `apple_library` switch), `available` (and `reason` when false: `no_token`,
`token_refused`, or `disabled` for a switch that is off or an account that is no longer
active), `state` (`idle`, `running`, `failed`), `current` while a sync
runs (`{id, mode, trigger, started_at, kind, pages_read, requests}`), `last_sync`
(`{id, mode, trigger, started_at, finished_at, ok, error, requests, added, removed,
changed, capped}`), `last_full_sync_at`, `next_sync_at` and `counts` per kind.
When `token_pending` is true, the account is eligible (`available: true`) and the
status request left credential discovery to the first operation that needs it.
Cached items remain readable. A sync still needs a usable token and can return
`503 apple_library_unavailable`. Poll the status every couple of seconds while
`state` is `running` because sync has no SSE event.

How a sync keeps up without a change feed (Apple has none, and no per-song add time):

| Pass | Reads | Apple requests |
| --- | --- | --- |
| Incremental, every `apple_library.sync_interval_minutes` (default 30) | songs and albums newest-first until one already cached, the whole playlist list, the artist total, then the tracks of each playlist whose `last_modified` or Apple version changed | about 5 when nothing changed |
| Full, every `apple_library.full_sync_hours` (default 24), on `POST /sync` and while the copy is empty | every page of every kind (100 per request), the changed playlists' tracks and up to 20 track lists older than 7 days | 1 per 100 items: about 66 for 5,000 songs, 500 albums, 100 playlists and 1,000 artists, plus the track lists |

A kind whose Apple total disagrees with the copy after an incremental pass (something was
removed) is read in full, at most once an hour; otherwise removals show after the next
full sync. A full read removes rows only when every page was read and the total did not
move meanwhile, so a sync cut short removes nothing. Each pass is bounded (2 minutes
incremental, 15 full, page caps) and runs one at a time.

A list that reaches its page cap (30,000 songs, 10,000 albums, 10,000 artists, 1,000
playlists, 5,000 tracks of one playlist) is a partial result for that list only: the
rows read are cached, nothing is removed for it, the sync stays `ok` and finishes the other
lists, and `last_sync.capped` names the list (`songs`, or `playlist_tracks:{library id}`).
In search, a capped kind marks only the hits it has cached as `in_apple_library: true`; it
never claims `false`, since a hit may sit past the cap.

## Player

Remote desktop and the Wasm console use **POST `/api/v1/rpc/player`**. Send
one JSON object per call, for example
`{"method":"lyrics","params":{"song_id":"12345","lang":"ja"}}`. A successful
call returns HTTP 200 with the same `method` and its typed `result`. Failures use
the usual HTTP status and [error envelope](#errors), not a successful RPC
reply. An unavailable player returns `503 feature_unavailable`.

| Method | Parameters | Result |
| --- | --- | --- |
| `resolve` | `song_id`, optional `account`, `storefront`, `slot`, `level`, `policy`, `atmos`, `ahead`, `refresh` | Playback manifest and rendition metadata |
| `resolveVideo` | `video_id`, optional `account`, `storefront`, `quality`, `preview`, `enhanced`, `avc_only`, `aac_only`, `discover_only` | Direct CDN enhanced HLS (`hls.video`/`hls.audio`), Classic MP4, or preview playback plan (explicit `2160p` never falls back to Classic; do not cache or log) |
| `streams` | `song_id` | Array of playable renditions |
| `lyrics` | `song_id`, optional `lang`, `ahead` | Array of resolved lines, local sidecars first |
| `credits` | `song_id`, optional `storefront` | Artist and album links |
| `motion` | `song_id`, optional `storefront` | Motion artwork URL or an empty string |
| `recordActivity` | Opt-in history event (`start`, `end`, or `seek`) | `{}` |
| `revokeActivity` | `{}` | `{}` after canceling queued and in-flight reports |

`ahead: true` marks speculative work as background with no extra retries.
The [RPC contract](../internal/playerrpc) is shared by both clients and the
backend; [OpenAPI](../internal/api/openapi.yaml) documents the wire shapes.
The old per-operation routes are gone. There is no fallback transport or
audio relay, and the RPC is not exposed through the CLI or MCP.
