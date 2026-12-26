# Major Upgrade Guides & Migration Tools

> Type: runbook

How AMDL ships optional library/configuration migration tools as a **stepped
wizard** (plus **Settings → Migrations**), along with the required standard for
writing user-facing explanations so users understand what a migration does and
what side effects it brings before clicking start.

---

## 1. When to use the Upgrade Wizard vs. silent migration

Use a **silent automatic migration** when the change is instant, internal,
reversible or lossless, and has zero external side effects (for example, adding a
SQLite column or migrating an internal cache file).

Use the **Major Upgrade Wizard + Settings → Migrations** when **any** of the
following is true:

- The tool rewrites or moves user media files on disk (changing bytes, file size,
  or content hashes such as MD5/SHA256).
- The tool can take noticeable time or disk I/O on large libraries.
- The tool removes retired local configuration/binaries or requires the user to
  re-authenticate afterwards.
- The user should step through what changes first, **skip for now**, **run in
  the background**, or **re-run later in Settings**.

**Hard rule — zero interruption for clean libraries:** A launch-time upgrade
wizard must be **data-driven**. Fresh installs and libraries with `0` actionable
items must never see a launch prompt; the tool remains quietly visible in
**Settings → Migrations** as compliant.

---

## 2. Fixed end-to-end engineering workflow

Every new migration tool follows the same 5-layer checklist:

### Step 1 — Pure domain / media engine

Implement probing and transformation in its domain package (for example,
`internal/media/faststart_migrate.go`):

- **Fast header-only probe**: scanning must not read full media payloads.
- **Strict safety guards**: reject symlinks, unsupported/encrypted containers,
  and insufficient free disk space before writing.
- **Atomic replacement & idempotency**: write to a same-directory hidden staging
  file, verify invariants before `os.Rename`, support optional `mtime`
  preservation, and make re-running a no-op on already-migrated files.
- **Unit & `-race` tests**: cover happy path, idempotent re-run, and every
  rejection guard.

### Step 2 — Upgrade registry & zero-migration persistence (`internal/upgrade`)

- Register the tool with a stable kebab-case ID (e.g. `faststart-m4a-v1`, `alac-to-flac-v1`, `alac-remote-repair-v1`) in
  `internal/upgrade`.
  - **`faststart-m4a-v1`**: move a tail `moov` ahead of `mdat` and put available tag padding beside `ilst` within `moov/udta/meta` in one pass. Existing faststart files with reusable top-level padding can be upgraded separately from Settings → Migrations. This optional pass stages a full rewrite once, preserving file size and media offsets but changing checksums. Desktop keeps previous dismissals and shows a one-time release note rather than automatically opening the wizard for padding-only results. Old scans must be refreshed; `probe.metadata_padding` counts the padding-only subset of `actionable`.
  - **`alac-to-flac-v1`**: pure-Go lossless ALAC (`.m4a`) to FLAC (`.flac`) library converter with Vorbis Comment + picture tagging, embedded cover handling (`cover_mode`: `all_jpeg` [default], `oversized`, `none`) for FLAC's 16 MiB picture block limit, compression level `0..8` (`flac_compression_level`, default `5`), and atomic `amdl.db` path/codec synchronization before deleting the superseded `.m4a`. Strictly opt-in via **Settings → Migrations** or `amdl migrate run alac-to-flac-v1` (never auto-prompts on startup).
  - **`alac-remote-repair-v1`**: opt-in dual-mode (`db` damaged records or local `dir` scan) lossless ALAC escape-frame repair via the vendor-neutral HTTP v2 challenge-response protocol ([docs/alac-repair-protocol.md](alac-repair-protocol.md)). Sends only track ISRC, short alignment anchors, and a random `challenge_nonce` (never uploads audio), verifies four local zero-trust checks before atomic replacement, and updates `amdl.db` damage state when running in `db` scope. Strictly opt-in via **Settings → Migrations** or `amdl migrate run alac-remote-repair-v1` (never auto-prompts on startup).
- Persist per-tool state (`dismissed`, user options, latest probe, last run) in
  `amdl.db`'s existing `config_meta` key-value table so adding a tool never
  requires a DB schema migration.
- Enforce single-flight execution per tool, clean context cancellation, and
  graceful shutdown (`Manager.Close()`).

### Step 3 — Shared constants, HTTP API, OpenAPI & CLI

- Put shared tool IDs, option/state constants, and request/response DTOs in
  `internal/client/upgrades.go`. **WASM boundary rule:** `apps/desktop` and
  `internal/demo` must never import `internal/upgrade` (which pulls in SQLite
  via `internal/db`); share constants through `internal/client`.
- Expose/extend endpoints under `/api/v1/system/upgrades` in
  `internal/api/upgrades.go` and document every parameter/field in
  `internal/api/openapi.yaml`.
- Keep CLI commands (`amdl migrate ...`) and MCP tools (`list_migrations`,
  `run_migration`, `cancel_migration`, `dismiss_migration`) aligned in
  `internal/capability/capability.go`, and mirror the stepped wizard in Web
  Console (**Settings → Migrations**).
- Mirror the tool's probe/run/error/cancel lifecycle in
  `internal/demo/upgrades.go` so the desktop WASM demo exercises every real-user
  state without touching disk.

### Step 4 — Desktop UI: Unified Multi-Version Pipeline + Settings → Migrations

- **Dynamic version heading**: never hardcode version numbers like `"AMDL 2.4"`
  or `"AMDL 2.5"`; always use `currentUpgradeTitle()` (`buildinfo.Get().Version`).
- **Frame-1 post-update welcome routing**: minor bumps and prerelease-to-stable
  updates persist `PendingWelcomeVersion` before relaunch (and track
  `LastSeenVersion` on normal launches) so frame 1 lands directly on
  `ScreenSetup` without flashing `ScreenHome`, silently preloading upgrade tools
  in the background. Non-blocking pre-final stages expose a top-right **Skip
  guide** action, and moving a running Faststart pass to the background advances
  to the final **More in AMDL** highlights stage (**Background & continue**)
  instead of skipping it. Fresh installs stamp `LastSeenVersion` immediately and
  never see post-update welcome.
- **One unified linear pipeline across versions**: when a user jumps across
  multiple releases (for example v2.3 → v2.8 requiring Legacy Wrapper cleanup,
  Faststart M4A migration, and the 2.8 Welcome Guide), queue every pending stage into
  `OpenUpgradePipeline(...)` in priority order (`[Legacy Wrapper]` → `Faststart
  M4A` → `What's New` / 2.8 3-step Welcome Guide; opt-in tools like
  `alac-to-flac-v1` and `alac-remote-repair-v1` stay in **Settings → Migrations**
  rather than auto-expanding). Keep the space above the
  app icon pure and open; show a quiet stage eyebrow above the heading when
  multiple stages are queued (`Stage 1 of 2 · Retire Legacy Wrapper`) and render
  grouped progress dots centered in the bottom action bar (completed stages turn
  green; active step elongates in accent)—advancing linearly without resetting
  progress mid-upgrade.
- **Spacious, unboxed macOS layout**: render each stage inside `setupUpgradeWidth`
  (`580px`) using the shared primitives in
  `apps/desktop/internal/ui/setupupgrade/setup_upgrade_detail.go` (`upgradePipelineHeader`,
  `upgradeAiryArchCompare`, `upgradeAiryCompare`, `upgradeAiryFactList`,
  `upgradePipelineFooter`). Use semantic visuals—node-and-arrow flow diagrams
  for architecture changes and continuous macOS Storage-bar style tracks for
  byte/container layouts—place feature/impact items directly on the backdrop
  with generous spacing, and balance the bottom bar with quiet left `Back` /
  `Skip this step`, centered grouped dots, and a composed right-aligned primary
  button.
- **Smart re-entry**: opening a failed/cancelled tool jumps straight to the
  final Confirm & Retry step while keeping `Back` available to re-read earlier
  steps; running or finished tools go straight to the focused progress / done
  stage.
- **Background continuation**: running migrations must offer "Continue in
  background" with a borderless sidebar status card (`sidebar_upgrade.go`).
- **4-language i18n**: add every user-facing string in all 4 desktop locales
  (`en`, `zh-Hans`, `zh-Hant`, `ja`) and verify with `go tool mygo i18n check`.

### Step 5 — Verification

Run full repository verification before opening or merging a PR:

- `make verify` (Linux/Windows/Darwin/WASM `go vet`, `mygo vet`, `mygo i18n check`,
  `staticcheck`, full `go test ./...`, `tools/repocheck`, JS/site tests).
- `go test -race -count=1 ./internal/media ./internal/upgrade ./internal/api ./internal/demo ./apps/desktop/internal/store`.
- Interactive WASM preview (`make desktop-web` + `?upgrade=<scenario>` query
  hooks; default URL without `?upgrade=` must continue opening on Queue).

---

## 3. Fixed 3-step progressive disclosure & copywriting standard

Instead of dumping a long FAQ page or hiding explanations in footnote links,
every migration guides the user forward **one calm decision per screen** with
`Next` / `Previous` navigation:

| Step | Purpose | Content budget & copy rules |
| --- | --- | --- |
| **Step 1 — What & Why** | Show what the upgrade is and how many files are affected at a glance | 1-sentence plain overview + compact status row (`312 / 1420 · 18.4 GiB`, or live scan bar) + optional 2-row proportional Before/After visual bar (`ftyp / moov with tag space / mdat` or architecture change) + 1-line benefit caption. Primary CTA: **Next** (never blocked by background header scan). |
| **Step 2 — Effects & Safety** | Transparently disclose real trade-offs before asking the user to run anything | **At most 4 hairline rows**, 1 bold title + 1–2 line body each, using semantic dots (`ok`, `warn`, `accent`). Must explicitly cover: **audio/data fidelity** (lossless vs. re-encode), **file size & hash/checksum change** (impact on Syncthing / rclone / NAS backups), **`mtime` / metadata behavior**, and **peak temporary space + automatic skips + cancel/resume safety**. Primary bar: **Previous** + **Next**. |
| **Step 3 — Configure & Start** | Confirm options and commit | Live summary row + direct first-class controls (e.g. scan scope segmented control, `preserve_mtime` toggle) without burying them in a hidden drawer. Primary bar: **Previous** + **Start migration (N files)** (or **Open AMDL** when compliant). |
| **Active / Done stage** | Execution & handoff | Step dots hide automatically; shows smooth progress bar + **Continue in background** (with quiet **Cancel migration** footnote) → completion summary + **Open AMDL**. |

*(Lightweight one-time config cleanups without user options—such as retiring the
v2.3 external Wrapper—collapse cleanly to a 2-step wizard: **Step 1: Architecture
change & what stays intact** → **Step 2: Confirm detected items & clear**.)*

### Visual & copy red lines

- **Zero vertical scroll**: if a step overflows a `640px`-tall window, tighten the
  copy or split into a clearer step—never turn an upgrade step into a scrolling
  essay.
- **Consistent geometry**: keep button height (`42px`), card width (`488px`),
  and total step height closely matched across steps so clicking **Next** feels
  composed and jitter-free.
- **No duplicate copy**: never repeat the hero subtitle inside the card body or
  footnote; every region carries one distinct job.
- **Honest side effects, zero scaremongering**: use calm factual wording and a
  single amber dot (`warn`) for side effects like checksum changes or one-time
  re-login—never stack red warning banners on optional safe tools.
