---
name: amdl
description: Download and manage Apple Music libraries with the amdl command line or the amdl MCP server - search the catalog, start and follow downloads, manage jobs, upload or transfer tracks across Apple Music Cloud Libraries, repair damaged ALAC files, run library migrations, author processing rules or hooks, check accounts and diagnose the local backend. Use when asked to find, download, upload, transfer, repair or check Apple Music albums, songs, playlists or artists with amdl, when authoring or checking processing rules, when an amdl command exits non-zero, or when setting amdl up for an agent.
---

# amdl

One amdl server, two ways in:

- **MCP tools** (`search_tools`, `call_read`, `call_write`, `call_destructive`) when this client has the amdl MCP server: use them in a conversation. `search_tools` discovers all 86 capabilities and their input schemas; invoke each capability through its safety tier (`call_read`, `call_write`, or `call_destructive`).
- **The `amdl` command** otherwise, and in shells, scripts and CI. `amdl cli search "<task>"` finds the command for a task; `amdl schema <command>` shows its flags, request and exit codes (`--view full` adds the body and output schemas).

## Download

Find music with search_catalog (or list_artist_albums for an artist hit), pass the hits' url values to start_download, then follow each job_id with wait_for_job, calling it again while it answers done=false.

If a result is still `pending`, check its `pending_id` with `get_library_pending`. When a link creates several jobs, follow every ID in `job_ids`.

On the command line:

1. `amdl search "<terms>" --types albums,songs`, then `amdl artists albums <artist_id>` for an artist hit; `amdl albums get <album_id>` lists an album's songs and `amdl playlists get <playlist_id>` a playlist's (the `tracks` key), each with a `url` that downloads it alone; `amdl lookup <url>` previews a pasted link.
2. `amdl download <url>...` starts jobs. A link already queued or running is rejected with `duplicate_active` and the `existing_job_id` to follow. A link whose every track is downloaded answers `already_downloaded` and queues nothing; `amdl library reset <kind> <id> --what audio` downloads it again, and `--codec` is ignored: `amdl library download <kind> <id> --codec <codec>` adds another quality as a second file. A bare song or artist link answers `pending` with a `pending_id` while it is read into records (`amdl library pending get <pending_id>` or `get_library_pending` tracks its deterministic status and `job_ids`; `amdl download <url> --wait` waits for resolution and the resulting job).
3. `amdl jobs wait <job_id> --timeout 30m` follows one; `amdl download <url> --wait` does both. Files land on the server's disk.

## Cloud library upload and cross-region transfer

Cloud library operations require an **exact `account_id`** from `list_accounts` (`amdl accounts`); unlike catalog/Apple library reads, cloud tools do not resolve region shorthand.

- **Upload**: `create_cloud_library_upload` (`amdl cloud upload --account-id <id> --paths <paths>` or `--library <json>`) uploads audio files from server paths or already-downloaded AMDL library records to Apple Music iCloud Music Library.
- **Cross-region transfer**: always preview first with `preview_cloud_library_transfer` (`amdl cloud transfer-preview <url> --account-id <id>`) to inspect catalog matches, duplicates and required uploads without writing; then start with `create_cloud_library_transfer` (`amdl cloud transfer <url> --account-id <id>`).
- **Track & edit**: follow upload/transfer jobs with `list_cloud_library_jobs` / `get_cloud_library_job` (`amdl cloud jobs`, `amdl cloud job <job_id>`), cancel or resume with `cancel_cloud_library_job` / `retry_cloud_library_job`, and inspect or edit uploaded metadata with `list_cloud_library_tracks` / `edit_cloud_library_tracks`.
- **Delete**: `delete_cloud_library_tracks` and `delete_cloud_library_job` (`amdl cloud delete`, `amdl cloud delete-job`) are destructive; ask the user before invoking `call_destructive` or adding `--yes`.

## ALAC repair, library migrations and hooks

- **Per-record remote lossless ALAC repair**: when `download.alac_repair_remote_enabled` is enabled, `repair_resource_alac` (`amdl library repair-alac <kind> <id>`, optional `--song-id`) repairs damaged ALAC `.m4a` tracks via the configured remote v2 challenge-response endpoint without uploading audio.
- **Library migrations**: check `list_migrations` (`amdl migrate list`) and run a read-only `scan_migration` (`amdl migrate scan <tool_id> --scope db --wait`) before starting `run_migration` (`amdl migrate run <tool_id> ...`) for `faststart-m4a-v1`, `alac-to-flac-v1`, or `alac-remote-repair-v1`. Because `run_migration` rewrites or converts files on disk, it runs under `call_destructive` in MCP — confirm with the user first.
- **Job hooks**: inspect and manage webhooks with `list_hooks`, `list_hook_presets`, `set_hook`, `test_hook`, `replay_hook`, `reload_hooks`, and `delete_hook` (`amdl hooks ...`). `exec` hooks (including bidirectional `protocol: jsonl_v1` scripts that stream progress and verified `file_updates`) are read-only through the HTTP API and MCP and are edited in `hooks.yaml` (or the standalone native Desktop editor).

## Processing rules

For processing rules, fetch the guide at guide_url from list_rule_catalog. Include positive and negative tests, then call check_rule with the rule or bundle JSON text. Inspect chain and per-rule differences until verified is true. Use preview_rules_library to check the impact on library tracks. Only with user approval, append enabled rules with import_rules or create one named rule with set_rule and create_only=true, then read back list_rules.

- Use MCP `call_read` for discovery, checks and previews. Provide inline JSON text as `document`. Use `call_write` only for the approved save.
- Read the bundled Markdown with `amdl rules guide` offline. For server-specific information, get `amdl rules catalog` for the schema, guide URL and presets. Run `amdl rules check --document @rule.json` locally. Use `-` for stdin or pass JSON directly. Exit 0 with `verified:false` means the document is valid but has no tests. Exit 1 with `rule_test_failed` includes expected and actual values on stdout. Exit 2 indicates invalid input.
- Use `amdl rules preview --isolated --draft-rule '<rule JSON>'` to preview a rule with the server's path and tag settings. A draft has `id` and `enabled` in place of the portable document's `version`. Omit `--isolated` to check interactions with saved rules.
- Inspect catalog samples with `amdl rules samples` or `list_rule_samples`. Run `amdl rules preview-library` with optional `--album-id`, `--limit`, `--draft-rule` and `--isolated`. Without a draft all sampled tracks count as matched.
- Export saved documents with `amdl rules export` or `export_rules`. Review `results` and `rules[].results` for a bundle. After approval, `amdl rules import --document @bundle.json` appends enabled rules with fresh IDs. Repeating it creates copies.
- After approval, `amdl rules set credits --document @rule.json --create-only` imports without overwriting an existing ID. Read it back with `amdl rules list`.

## Output

- Except for the Markdown guide, the CLI prints JSON to stdout. An HTTP 204 response produces `{"ok":true}`. `--fields a,b` keeps those keys (`search` and `lookup` hits carry an artwork color palette; `--fields id,name,url` cuts it).
- stderr has progress notes and, on failure, `{"error":{"code","message","hint","details"}}`. The exit status is the class of failure; `error.code` is the exact cause, `error.hint` the next command.

## Before you change anything

- `--dry-run` prints the request and sends nothing.
- Destructive commands include `jobs cancel`, `config set` and `migrate run`, as well as deletes, logout and resets. Non-interactive runs exit with code 10 without `--yes`. Ask the user before you add `--yes`.
- Do not route around a refusal. Exit 10, exit 6 and an Apple Music account that is not signed in are the user's to resolve.

## Exit codes

| Code | Meaning | What to do |
| --- | --- | --- |
| 0 | Done | |
| 1 | Internal error or failed rule test | Check `results[].differences` for `rule_test_failed`, otherwise report `error.message` |
| 2 | Bad input | Fix the arguments: `amdl schema <command>` |
| 3 | Not found | Check the id |
| 4 | Conflict, such as a login already pending | Wait, or finish what is pending |
| 5 | Server or Apple Music session unavailable | `amdl doctor`, then follow its hints |
| 6 | Apple refused the sign-in | Tell the user; see below |
| 7 | The job failed or was cancelled | `amdl jobs get <job_id>` shows each track's error; follow `error.hint`: `amdl jobs retry <job_id>`, or `amdl library resume <kind> <id>` when the record was paused. A link the catalog does not have fails again on a retry |
| 8 | The wait timed out; the job goes on | Wait again |
| 10 | Needs confirmation | Ask the user; add `--yes` only if they agree |
| 130 | Interrupted | |

## Apple ID and sign-in

Apple Music provisioning, sign-in, and FairPlay decryption run natively in pure Go inside the `amdl` backend (`amcore-hiro-go`), with zero external wrapper or QEMU required.

Signing in to Apple is done by a person, never by an agent: do not ask for, type, read or store an Apple ID password or two-step code.

When get_status (or `amdl doctor`) says no Apple Music account is signed in, tell the user to run `amdl wrapper login` in their own terminal, which asks for the password and any two-step code without echoing them, or to sign in directly in the web console's Account page or the Desktop app.

With several Apple IDs signed in, `amdl accounts` (tool `list_accounts`) lists them; the Apple library commands and tools take `--account` (an id, an Apple ID or a region) and use the default account without it.

On a machine with no server running yet, run `amdl service install` to install and start the local background service, then sign in with `amdl wrapper login` (or in the web console / Desktop app).

## Setup and diagnosis

- `amdl doctor` checks the server and its Apple Music session status; every failure carries a hint, and a `simulate` entry says the server writes no files.
- The server is `--server`, else `AMDL_URL`, else the current context (`amdl context list`), else this machine's backend.
- `amdl cli setup` prints the MCP configuration for Claude Code, Codex and other clients, and this skill.
