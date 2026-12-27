# Automation

> Type: reference

Two features act without you asking each time: **job hooks** react to jobs you created,
and **library sync** creates jobs of its own. Both are off by default.

## Job hooks

[`configs/hooks.example.yaml`](../configs/hooks.example.yaml) — its comments are the reference; this is the
summary. **Webhook entries and the master `enabled` switch live in SQLite (`amdl.db`)**, managed through
the hooks API ([api.md](api.md#config-and-hooks)) and the Hooks settings of the web console and desktop app;
changes take effect on the next job event with no YAML file required.

**Command (`exec`) entries stay file-only in `hooks.yaml`** (`--hooks` / `AMDL_HOOKS_CONFIG`, default
`configs/hooks.yaml`), read at startup and reloadable on demand via `POST /api/v1/hooks/reload` (`amdl hooks reload`)
without restarting — the API never creates, modifies, deletes, tests, or replays `exec` entries (though the master `enabled` switch in SQLite
controls whether both webhooks and `exec` hooks fire). A missing `hooks.yaml` is not an error at startup; an explicit reload
returns `422` if the file is missing, invalid, or collides with a webhook name, leaving the previously loaded `exec` entries active. If a legacy
`hooks.yaml` also holds webhook entries or an `enabled` flag after migration, AMDL logs a startup warning
and ignores them (SQLite is authoritative); if an `exec` entry in `hooks.yaml` shares a name with a webhook
in SQLite, the `exec` entry wins and the duplicate webhook is skipped with an error log.

The one top-level key is `enabled` (default `false`), the master switch: when off, no entry
runs regardless of its own flag. Webhook and `exec` hooks run in separate concurrency pools
(at most 2 webhooks and 2 `exec` commands at once, each with a bounded waiting queue so a
slow local script never starves lightweight webhooks). Each attempt defaults to 30 seconds
and can be overridden per entry with `timeout_seconds` (`1..120` for webhooks, `1..3600` for
`exec`). Multiple matching `exec` hooks run concurrently without ordering guarantees; chain
ordered steps in one script (see [hook-recipes.md](hook-recipes.md)).

Each entry in `entries` needs a unique `name`, a `type` (`webhook` or `exec`), and at least
one event from `job_queued`, `job_finished`, `job_failed`, `job_cancelled`,
`account_auth_failed`, `library_sync_failed`, or `disk_check_issues`. `job_types`
filters download job events by `song`, `album`, `playlist`, `artist`, `station`; empty or
omitted matches all (system alert events are not filtered by `job_types`).
Set `skip_empty: true` to ignore `job_finished` runs that have zero completed items (every
track skipped); library refresh presets default `skip_empty` to `true`, while notify, custom,
and `exec` entries default to `false`. Library refresh presets (`plex`, `jellyfin`, `emby`,
`navidrome`) also support `debounce_seconds` (`0..120`, default `15` on newly created presets,
`0` = immediate) to coalesce bursts of `job_finished` events into a single library scan
(flushed once on shutdown).
A job is one run of a record, so its type is the record's kind, `album` or `playlist`, or
`station`; `song` also matches the runs of an album whose tracks were added one by one,
and `artist` the runs an artist link started.
Every entry whose `enabled`, `events` and `job_types` all match runs, within its pool limit.

- `job_queued` fires right after creation, before any track is resolved — the payload has
  no `items`, and `total_items` is 0. Every download of a record is a new job, so it fires
  for a retry, an automatic retry (`job.trigger` `retry`) and a reset too, and an artist
  link fires it once per album. It **cannot** share an entry with a terminal download event;
  put creation and terminal hooks in separate entries, which may point at the same URL or
  command.
- `job_finished` means zero failed items; `job_failed` means at least one failed item or an
  aborted job, with `job.will_retry` true when every failed track waits for an automatic
  retry (`download.give_up_after_runs`). Hooks built from a notification preset (ntfy,
  Bark, Telegram, Discord, Slack, Gotify) skip those, so a phone hears about a failure once it
  is given up; a hook written by hand gets every one and can filter on `will_retry`.
  `job_cancelled` means cancelled through the API, or a record paused. A job that was running
  when the backend stopped fires none of them then: it resumes on the next start and fires
  its terminal hook when it finishes.
- **System operational events** (`account_auth_failed`, `library_sync_failed`,
  `disk_check_issues`) are opt-in and can be combined freely with download events. They fire
  with `payload.system` populated (edge-triggered on healthy-to-failed transitions for account
  auth / library sync, and when a disk check finds missing files or aborts).

**Webhook entries** send a request to `url`, which must be an absolute `http` or `https`
URL (an invalid one fails startup and names the entry), with optional `headers`. Header values
may also use Go `text/template` expressions over the payload (newlines in rendered header values
are rejected). `method` is `POST` (the default), `PUT` or `GET`; a `GET` has no body. The body
is the JSON payload below, unless `body` sets one: a Go `text/template` rendered over the payload
as its JSON reads (`.event`, `.job.title`, `.items`, `.system`), where `json` writes a value as a
JSON literal. Setting `secret` (disallowed on `GET`) signs the exact rendered body bytes with
HMAC-SHA256 and sends `X-AMDL-Signature-256: sha256=<hex>`.
Use the final destination URL for both signed and unsigned webhooks. AMDL does not follow HTTP redirects.
The `Content-Type` is `application/json` unless `headers` names another. For example, a
Telegram message:

```yaml
body: '{"chat_id": "123456", "text": {{json (printf "%s · %v of %v tracks" (or .job.title .job.input) .job.completed_items .job.total_items)}}}'
```

`preset` names the service a webhook was built for through the hooks API
(`GET /api/v1/hooks/presets` lists them); clients show it, and the request stays in the
other keys. `max_attempts` counts the first try (max 10), and retries wait one second between attempts.

**Exec entries** run `command` through `sh -c` on Unix or `cmd.exe /d /s /c` on Windows with the
JSON payload on stdin, optionally in `workdir`. On timeout or shutdown, Unix sends `SIGTERM` to the
command's process group first and waits briefly before escalating to `SIGKILL`, while Windows
terminates the entire process tree atomically via a Job Object (`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`).
See [hook-recipes.md](hook-recipes.md) for verified MusicBrainz `RELEASETYPE`, `beets`, and `rclone`
scripts. The command inherits the backend's environment (`PATH`, `HOME`, `TZ`, …)
**without** any `AMDL_*` variable (matched case-insensitively on Windows): those are the backend's
own settings, and one left over from an older install may hold a secret. Pass what a script needs
explicitly. These variables are set instead:

```text
AMDL_EVENT            job_queued | job_finished | job_failed | job_cancelled
AMDL_JOB_ID           job ID
AMDL_JOB_TYPE         song | album | playlist | artist | station
AMDL_JOB_STATUS       queued | completed | failed | cancelled
AMDL_JOB_INPUT        original Apple Music URL
AMDL_STOREFRONT       storefront code, e.g. "us", "cn"
AMDL_TOTAL_ITEMS      total track count
AMDL_COMPLETED_ITEMS  tracks this job wrote
AMDL_SKIPPED_ITEMS    tracks already at their path, or not offered in the asked quality
AMDL_FAILED_ITEMS     failed tracks
AMDL_CANCELLED_ITEMS  tracks cancelled before they finished
AMDL_OUTPUT_PATHS     newline-separated absolute output paths
AMDL_OUTPUT_DIRS      newline-separated unique, sorted absolute directories of completed items
AMDL_JOB_TRIGGER      manual | library_sync | artist | retry | reset | import_1x
AMDL_JOB_WILL_RETRY   true when a failed job's tracks all wait for an automatic retry
AMDL_RESOURCE_KIND    album | playlist, empty for a station
AMDL_RESOURCE_ID      the record's catalog id, empty for a station
AMDL_ALBUM_UPC        album UPC barcode when known, empty otherwise
```

A failing exec hook records the last 4 KiB of its stderr in its `hook_failed` event.
Native Desktop can edit commands in Settings → Hooks when it owns the local backend and
can write the file. Saving atomically replaces the YAML and reloads it immediately.
The console, browser and clients connected to a shared or remote service remain read-only.

### Command output

By default AMDL ignores stdout. Set `protocol: jsonl_v1` on an exec entry to send
UTF-8 JSON lines on stdout. Flush progress as you go. Send diagnostic logs to stderr.

```jsonl
{"type":"progress","current":1,"total":4,"message":"Checking track 1"}
{"type":"result","summary":"1 repaired","notices":[{"level":"info","item_id":"item_2","message":"Skipped"}],"file_updates":[{"item_id":"item_1","alac_damage":"clear"}]}
```

Blank lines are ignored. Each line is limited to 64 KiB and stdout to 256 KiB.
The optional result must be last. Invalid output, timeout, cancellation and nonzero exit
discard the result. The script itself owns any changes it made on disk.

Progress lives only in memory. The summary goes into `hook_succeeded`. Up to 64 notices
(`info` or `warn`, optional `item_id`) become `hook_notice` events. Messages and the summary
are trimmed to 512 UTF-8 bytes. Avoid secrets in any of these fields.

Each of up to 512 file updates must identify a completed item in the same job. The current
path is used unless an absolute `path` is supplied. AMDL probes the regular file even when
`reprobe` is false, because audio specs supplied by a script are never authoritative.
An optional `lyrics_status` can be `fetched`, `none`, `failed` or `disabled`. Clearing damage
requires a valid FLAC probe or verified ALAC layout and clean packet terminators.
Each accepted update commits the file, item, rollup and `hook_file_updated` snapshot
together. Rejected updates produce warnings and leave the previous records intact.

### Hook input

The JSON payload — the webhook body unless `body` replaces it, and written to an
exec hook's stdin — looks like this. The `job` counters are the API's (see
[api.md](api.md#query-cancel-retry-move-delete)); `title` and `artist_name` are present once the
link has resolved (never for `job_queued`), `error` only when the job has one, `started_at`
and `finished_at` only once set, and `output_path` is absolute. `resource` is the job's
record as it stands when the hook fires, absent for a station:

```json
{
  "event": "job_finished",
  "timestamp": "2026-07-04T10:30:00Z",
  "job": {
    "id": "job_abc123",
    "input": "https://music.apple.com/us/album/...",
    "type": "album",
    "storefront": "us",
    "title": "Album Name",
    "artist_name": "Artist Name",
    "status": "completed",
    "total_items": 12,
    "completed_items": 11,
    "skipped_items": 1,
    "failed_items": 0,
    "cancelled_items": 0,
    "trigger": "manual",
    "will_retry": false,
    "started_at": "2026-07-04T10:28:41Z",
    "finished_at": "2026-07-04T10:30:00Z"
  },
  "resource": {
    "kind": "album",
    "id": "1463409338",
    "name": "Album Name",
    "artist_name": "Artist Name",
    "artist_id": "12345",
    "release_date": "2026-04-12",
    "genre": "Electronic",
    "upc": "00602557123456",
    "artwork_url": "https://is1-ssl.mzstatic.com/...",
    "state": "complete",
    "tracks_done": 12,
    "tracks_wanted": 12
  },
  "output_dirs": [
    "/app/data/downloads/library/Artist Name/Album Name"
  ],
  "items": [
    {
      "id": "item_1",
      "adam_id": "1463409340",
      "isrc": "USRC17607839",
      "disc_number": 1,
      "track_number": 1,
      "duration_ms": 215000,
      "title": "Song 1",
      "artist": "Artist Name",
      "album": "Album Name",
      "status": "completed",
      "codec": "alac",
      "bit_depth": 24,
      "sample_rate": 96000,
      "file_size": 45123456,
      "lyrics_status": "fetched",
      "slot": "main",
      "output_path": "/app/data/downloads/library/Artist Name/Album Name/01. Song 1.m4a"
    }
  ]
}
```

Hook execution surfaces as `hook_started`, `hook_succeeded` and `hook_failed` events.
Every enabled entry whose `events` and `job_types` match runs for every job; a submission
cannot choose among them. On shutdown, hooks get a short drain: retries stop at once,
and an attempt still running when the drain ends is cancelled and recorded as
`hook_failed`.

### Debugging, payload export, and replay

To develop webhook templates or test local `exec` scripts without re-downloading an album:

- **Export a terminal job's reconstructed payload**: `amdl hooks payload <job_id>` (`GET /api/v1/downloads/{job_id}/hook-payload`)
  reconstructs the terminal JSON payload (`job_finished`, `job_failed`, or `job_cancelled`) from persisted job, item, and
  catalog records. Because it is reconstructed on demand rather than stored as a frozen historical snapshot, `resource` rollups
  reflect current database state and `timestamp` is the current UTC time. You can pipe it directly into a local `exec` script
  (`amdl hooks payload job_01abc | python3 scripts/hooks/replaygain-rsgain.py`).
- **Replay a webhook hook**: `amdl hooks replay <name> --job-id <job_id>` (`POST /api/v1/hooks/{name}/replay`) sends a saved
  webhook once with that reconstructed payload (even if disabled, with no retries and no recorded audit events). Command (`exec`)
  hooks are never triggered over HTTP and return `409 hook_read_only`.
- **Reload `hooks.yaml` without restarting**: after editing `exec` hooks on disk, run `amdl hooks reload` (`POST /api/v1/hooks/reload`)
  to re-read the server's configured `--hooks` path atomically. Any missing file, syntax error, validation failure, or name
  collision with a SQLite webhook returns `422` and keeps the previous `exec` entries active.

## Library sync

The watcher polls the Apple Music library of each account whose `library_sync` switch is on
(`PATCH /api/v1/accounts/{id}`; a new account starts off) and submits the **album** behind any
newly added song as an ordinary download job. Favourite one track on your phone, and the
album lands on your NAS without a manual submission.

```yaml
library_sync:
  enabled: false          # master switch; the only feature that creates jobs on its own
  interval_minutes: 15    # 1..1440
```

Both keys are runtime-mutable through `PUT /api/v1/config`, or a manual file edit applied
with `POST /api/v1/config/reload` — the polling loop reads them at the start of every
pass, so turning it off really stops the polling rather than just discarding results, and
shortening the interval takes effect immediately instead of after the current wait.

It depends on the account's media-user-token, from Apple ID sign-in or a manual token
([configuration.md](configuration.md#the-media-user-token)). A personal library is readable
only with a subscription token, and the web-player token alone will not do. Without one the
watcher idles and warns once instead of erroring every pass.

New albums are added through `jobs.Manager.AddAlbums` as album records, not through the
backend's own HTTP API, so their runs are ordinary runs — same picker, same hooks. An album
you removed from amdl is not added back. Each account keeps its own anchor, and an album
it adds is pinned to that account's storefront. Catalog reads use the scraped web-player token, like every other catalog read.

### Why the watermark is a position, not a timestamp

Apple does not expose when a library song was added. `library-songs` has no `dateAdded`
attribute, and neither `extend=` nor `fields[library-songs]` produces one. `library-albums`
does have `dateAdded`, but it is the moment the album's *first* song entered the library
and does not move when you add more songs to it — an album added in 2024 and topped up
today still reads 2024. `sort=-dateModified` is rejected outright with a 400.

One thing is reliable: the **order** returned by `sort=-dateAdded`.

So the watcher records the ids of the newest batch of songs as an anchor, and on each pass
walks back through the pages until it sees the oldest anchored song again. Anything above
that boundary and absent from the anchor is new. The comparison uses library IDs and
server order, so local clock drift has no effect.

The watcher uses the bounded song scan from `ampapi/library`. Adjacent pages share one
song. If a page moves past that song, repeats another ID or has missing data, the pass
fails before submitting jobs or replacing the anchor. The next pass starts from the
previous anchor. This catches offset shifts during a scan, though the listing can still
change between requests.

Enabling it for the first time only drops the anchor and submits **nothing** — everything
already in the library at that moment counts as existing. Backfilling an entire library was
never the point.

Three details worth stating outright:

- Each pass deliberately reads a little past the anchor so an ordinary addition resolves in
  a single request. Those extra entries are by definition *older* than every anchored one;
  they are absent from the anchor only because the anchor holds a fixed count. Treating
  "not in the anchor" as "new" on its own would resubmit those same old albums every pass —
  the boundary is the anchored oldest song's **position**.
- If that oldest anchored song has disappeared from the library, there is no comparable
  boundary left. The watcher re-anchors and submits nothing, rather than queueing every
  album it just scanned.
- When a new album's library-to-catalog lookup fails, the anchor stays where it was so the
  next pass tries that album again; the albums that did resolve are added again too,
  which their records absorb: an active run stays, and a complete record queues nothing. A
  lookup that fails with a client error (a 4xx other than 408 and 429) three passes in a
  row is skipped with a warning, so one album Apple refuses cannot hold the anchor back
  forever. An album with no catalog counterpart (404) is skipped at once.

### Cost

A steady-state pass is usually **one** Apple request — one page covers the anchor window —
plus one request per **new** album to translate a library id (`l.xxx`) into a catalog link,
which is what can actually be downloaded. At a 15-minute interval with nothing new, that is
roughly 100 requests a day.

### Status and reset

`GET /api/v1/library-sync` returns the enabled flag, interval, anchor entry count and the
last pass's result. It answers while disabled too, so a client never has to guess.

`POST /api/v1/library-sync/reset` clears the anchor. The next pass re-anchors to the
library **as it stands then** and submits **nothing**. This is "stop treating my current
library as new", not "fetch it all again" — use it when the watcher's idea of what you
already have has drifted from reality. To re-download one album, `POST /api/v1/downloads`
it directly.
