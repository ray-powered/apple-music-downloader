# Contributing

Thanks for helping. This page is the contributor workflow.

## Branches

- `main` is the single integration branch and is protected by CI. Base your feature
  branch (or worktree) and pull request on `origin/main`.
- Keep up to date with `git fetch origin && git rebase origin/main` (or merge
  `origin/main` into your branch).
- Mark temporary or experimental pull requests with the `do-not-merge` label so CI
  blocks accidental merges until the label is removed.

## Commits

Non-merge commits follow [Conventional Commits](https://www.conventionalcommits.org/):
`type(scope): summary`, for example `fix(download): keep upgrades on their path layout`.
Write commit messages, code, comments and docs in English.

## Sign-off (DCO)

All commits must be signed off under the
[Developer Certificate of Origin](https://developercertificate.org/). By signing off,
you certify that you wrote the change or otherwise have the right to submit it under
this project's license.

Sign off every commit with the `-s` flag:

```sh
git commit -s -m "fix(api): reject empty url lists"
```

This appends a `Signed-off-by` trailer using your configured `git config user.name` /
`user.email`:

```
Signed-off-by: Your Name <you@example.com>
```

If you forgot to sign off the last commit, amend it:

```sh
git commit --amend -s --no-edit
```

For several commits on your branch:

```sh
git rebase --signoff origin/main
```

Pull requests are checked by the [DCO GitHub App](https://github.com/apps/dco) and
fail if any commit lacks a valid `Signed-off-by` trailer matching its author or
committer.

## Checks

Run the core CI checks locally before you push:

```sh
make check
```

It runs `make ci-checks` (format, build, vet, `i18n-check`, staticcheck, `tui-web`,
`govulncheck` and Node tests), Go tests and the race detector. Full CI runs
`make ci-go-checks` and `make node-test` in parallel. `make verify-changed` is the fast
change-scoped subset to run for routine edits before committing (`make verify` runs the full local
subset when upgrading dependencies or changing build/CI gates). CI runs the tests with a coverage summary (`make cover`) and the race
detector (`make race`) as parallel jobs, and the console's browser tests
(`make console-e2e`) as a job of their own. `make help` lists the narrower targets, and
`make dev` starts the API in simulate mode on `127.0.0.1:18080`, which needs no wrapper.

The [CI workflow](.github/workflows/ci.yml) (run directly on PRs and called by the
unified [Main workflow](.github/workflows/main.yml) on every `main` push) also checks release files, Docker and
upgrades on full runs. It selects Windows and browser tests by changed path
on PRs. Every `main` push runs browser tests; every full push also tests Windows,
and then automatically publishes the `main` Web Demo, deploys Pages when site files
changed, or runs `release.yml` on `release: v...` commits.
Unknown or capped file lists run everything.
Register Windows-only tests in [the native test plan](.github/scripts/windows-tests.mjs);
the same plan selects shared Go code for native testing.

- **CI health** (daily or manual on `main`) ranks Go tests recovered by a PR
  rerun or main's single targeted retry over 7 and 30 days. Check the scan counts
  before comparing reports. Recovery is not proof of a false alarm. Panics,
  data races and incomplete runs must not be retried as ordinary assertions.
  The same report compares each pair of race shards on green first attempts,
  separately for PRs and main. A persistent gap in one direction is a reason
  to check package timings before tuning `.github/scripts/race-packages.mjs`;
  job times include setup and package tests can overlap.
- **CI benchmark** (manual) compares `plain`, `cover`, `upgrade` or `console`
  at one commit. Compare start-to-first-completion, not just test time. Check
  matched keys for misses; the repeat uses the same VM, not another cache
  download. The split-vet experiment discards cross-target objects. Console
  pairs native Chromium and the Playwright container with and without the Go
  build cache. Experiments read existing caches without publishing new ones.
  The first `plain` and `cover` writers each UTC week start clean; PRs can
  still restore older archives until the new ones are available.

For a scoped `make verify-changed` run, a change to a listed backend or desktop
store input that reaches `apps/desktop/internal/ui` through the Go dependency
graph runs a small CPU-only selection in that package. Each named test must
pass, including its subtests. Keep `isUiBehaviorInput` and `UI_BEHAVIOR_TESTS`
in [verify-changed.mjs](.github/scripts/verify-changed.mjs) current when moving
packages or renaming these tests. Inspect the selection with
`node .github/scripts/verify-changed.mjs --files internal/jobs/records.go --dry-run`.
GPU inputs still run the full UI and golden suites.

When running the full UI suite, `make test`, `make cover`, and `make verify-changed` split
`apps/desktop/internal/ui` across four parallel processes using the same
balanced 4-way disjoint partition (two pure-CPU `TestGPUDiff*` shards plus two
GPU+CPU shards via `-run` / `-skip`, so Go's test result cache stays active and
only two processes touch the hardware GPU; compare with
`make test TEST_UI_SPLIT=0`, `make verify-changed TEST_UI_SPLIT=0`, or
`make cover COVER_EXEC=` for the single-process baseline). Use the merged
`build/cover/coverage.out` for coverage, not an individual process's percentage.
Targeted retries stay unsplit.

CPU and GPU tests are strictly separated with zero CPU software-raster fallback:
every visual/pixel probe (`apps/desktop/internal/ui`, `widgets`, `artwork`,
`golden`, `TestGPUMotion`, and `gpu-banding`) renders exclusively on a real
hardware GPU and fails loudly when no hardware GPU is available. Headless cloud
CI explicitly sets `AMDL_SKIP_GPU_TESTS=1` so cloud runners execute all CPU
logic, layout, geometry, routing, reactive, and race tests while skipping GPU
visual tests cleanly. Local `make test`, `make verify`, `make verify-gpu`, and
`make verify-changed` (on UI/motion/theme edits) require and run the hardware
GPU visual tests, recording a `ui-tree` verification stamp. The automatic GPU
step at the end of `make verify` (`--gpu-auto`) can safely reuse a prior
complete, non-degraded local hardware-GPU pass when the full input fingerprint
(relevant working-tree/untracked sources, transitive dependencies, gate/probe/
config files, resolved baseline commit, GPU/driver state, and tool environment)
and `ui-tree` stamp match; explicit `make verify-gpu` (`--gpu`) always runs the
full hardware GPU suite without cache reuse. If the base cannot build the
current probe, automatic checks report the head-only result without recording
a stamp. Forced verification and status publication require a complete
comparison. Check the base ref and probe compatibility before retrying.

On pull requests
touching desktop UI/motion/rendering/theme paths, `CI / GPU visual gate`
(required by `Build and test`) verifies a maintainer-signed `GPU Visual Gate`
commit status carrying the matching `ui-tree` fingerprint—published
automatically after push from a verified GPU workstation, or manually for
external contributor PRs via `gh pr checkout <PR> && make verify-gpu-publish`—and
`main.yml` carries the verified `GPU Visual Gate` status onto `main` commits
after merge.

## Tests

| Layer | Where | Notes |
| --- | --- | --- |
| Static | `make vet`, `make lint` (staticcheck), `tools/repocheck` | repocheck keeps Markdown links and path pointers honest |
| Unit | `*_test.go` next to the code | Table-driven; concurrency and timeouts on `testing/synctest`'s virtual clock, not real sleeps |
| Integration | real listeners (`httptest`), a real SQLite store; `internal/media/integration` | The slow ones skip under `go test -short` |
| Media compatibility | [`make media-interop`](docs/media-compatibility.md) | External tag editors and decoders on generated fixtures and optional copies of fresh downloads |
| End to end | `apps/amdl/testdata/script/*.txtar` | testscript drives the real `amdl` binary: CLI, MCP, `serve`, a download against the demo backend |
| Contract | `internal/api/openapitest` | Every API test response is checked against `internal/api/openapi.yaml` |
| Hardware GPU visual diff | `make gpu-diff` ([`gpu-visual-diff.mjs`](.github/scripts/gpu-visual-diff.mjs)) | Renders the full desktop/responsive scene matrix on the local hardware GPU for `BASE` vs working tree (pixels + 0.5 DIP control/text bounds + accessibility tree + narrow↔wide roundtrip self-parity) with zero checked-in goldens |
| Browser | `apps/console/e2e` | Playwright on the console's main paths, axe accessibility checks, a few screenshots |

A bug fix comes with a test that fails without the fix. Golden files live under each
package's `testdata/` and are rewritten with `go test ./<package> -update` after a
deliberate change; review the diff before committing. Exceptions: the output-path goldens
in `internal/media` have no `-update` and are edited by hand, since a changed path makes
libraries download again, and the desktop stills are rewritten with
`go test ./apps/desktop/internal/golden -update` (review the PNG diff).

The API in `internal/api/openapi.yaml`, config keys, the DB schema and output paths
are contracts.

### Behavior across components

Start with a user action and check its observable result. Include a successful
control and a case where only one important fact changes. For a rejected action,
also check that it left files, records and queued work untouched. Use the actual
route, store and planner where they meet. Keep external accounts and services
out of these tests.

For a regression, explain which guarantee broke, why the previous checks missed
it and which assertion failed before the fix. If the old revision cannot run the
test, reproduce the mistake in an isolated checkout or with a Go overlay. Check
that the test builds and fails on the intended behavior. Keep the fault out of CI.

| What to protect | Example |
| --- | --- |
| Overwrite permission and preview accuracy | [Change the song at the same file count](apps/desktop/internal/ui/download_regression_test.go). A smaller set may proceed with the selected quality. A new song or slot needs fresh confirmation. |
| Account isolation | [Reorder or remove accounts while a record upload is open](apps/console/jstest/console-dialogs-and-entries.test.mjs). [Retry and delete using colliding cloud IDs](internal/cloudupload/recovery_test.go). |
| Truthful job results | [Mix immediate and pending downloads](apps/amdl/internal/cli/wait_test.go). Check the exit code and the results of individual jobs. |
| Queue intent across restarts | [Reopen SQLite with interrupted work](internal/jobs/records_test.go). Check queue order, each slot's replacement flag and its quality priority. |
| Existing files on cancellation | [Cancel during sync](internal/media/output_finalize_cancel_test.go). Check bytes and staging files on both sides of the final rename. |
| Feed recovery | [Disconnect while a job outside the first page disappears](internal/client/client_test.go). Check the replayed deletion and totals. |
| Input and navigation | [Exercise Enter and pointer activation](apps/desktop/internal/ui/mv_browse_test.go). [Deliver an older lookup last](apps/desktop/internal/ui/navigation_mv_preview_test.go) and check the resource, account and return destination. |

### Test examples

| I need to test… | Start here | Pattern to reuse |
| --- | --- | --- |
| A concurrency limit | [TestSingleSongRunsFillDownloadWindow](internal/jobs/admission_test.go) | Park workers on a channel, count distinct entrants, then release them. |
| A timer racing a flush | [TestTUIBatcherFlushWaitsForInFlightTimerDelivery](apps/amdl/internal/tui/batcher_test.go) | `synctest.Test` + a barrier inside delivery. |
| Timeout and shutdown order | [TestShutdownStepsMovePastStuckSteps](internal/server/shutdown_test.go) | Block selected steps on cancellation; measure their exact virtual time. |
| A slow reply to an immediate request | [TestSetupLocalPollsImmediatelyOnClientConnect](apps/desktop/internal/ui/setup_test.go) | Wait for the reply with `th.Until` while the UI clock stays before the next periodic poll. |
| A notice expiring after four seconds | [TestMyGoMigrationToastDismissesAtFourSecondsAndLoadingStateReacts](apps/desktop/internal/ui/mygo_migration_regression_test.go) | Check the last visible frame and the exact deadline. Include the frame that `Advance` renders. |
| A real download with a completion event | [TestInstallServeAndUninstall](internal/fontpack/manager_test.go) | `httptest` + `t.TempDir()` + the final `OnChange` snapshot. |
| A real install with only a status getter | [TestOnDemandInstallAndVersionMismatch](internal/wasmconsole/manager_test.go) | `testwait.Until` returns the terminal snapshot and reports stalled progress. |
| A backend update after an optimistic UI change | [TestTheKeyboardAndMenuMoveAQueuedJob](apps/desktop/internal/ui/queueorder_test.go) | Wait for persisted order, then lay out the next frame. |
| A canceled drag | [TestAQueueDragGivenUpMovesNothing](apps/desktop/internal/ui/queueorder_test.go) | Prove the preview reordered first. After Escape, check both the visible order and the backend. |
| A drag animation | [TestQueuedJobDragPreservesGrabAndLandsWithoutDoubleOffset](apps/desktop/internal/ui/queueorder_test.go) | `ui.NewTester` + `tt.Advance` + geometry at release. |
| A transition that could jump straight to its destination | [TestQueueParallelCompletionSlidesMonotonicallyWithoutCrossing](apps/desktop/internal/ui/queue_motion_test.go) | Check distinct intermediate positions, ordering and the final destination. |
| An interaction with a visual effect | [TestTabLeavesOneFocusRing](apps/desktop/internal/ui/search_keys_test.go) | Use `captureForPixelCheck` to keep focus checks running without a GPU. Call `skipHeadlessPixelProbe` inside the pixel subtest before reading the capture. |
| A one-frame flash | [TestCustomWallpaperPreservedAcrossAlbumGrowHeroFlightAndAlbumGlass](apps/desktop/internal/ui/custom_theme_test.go) | `testPixel` / `testRegion` in device pixels; compare against the full frame with `AMDL_VERIFY_UI_REGIONS=1`. |
| A whole GPU transition | [TestGPUMotion](apps/desktop/internal/app/gpu_motion_test.go) | Check the trigger, motion and landing in a scene-specific region; inject a bad frame to test the detector. |
| Broad UI visual/layout parity vs `origin/main` | [TestGPUVisualDiffProbe](apps/desktop/internal/ui/gpu_visual_diff_test.go) | Append one `gpuDiffSceneSpec` to cover a new screen/modal/roundtrip; run `make gpu-diff` (`STRICT_DESKTOP=1` to forbid desktop drift; `--list-scenes` / `--help` for filters, dual-theme, HiDPI, and locales). |
| A live browser feed | [a submitted job runs to done while Activity watches](apps/console/e2e/tests/download.spec.mjs) | Advance the demo with `world.step` and observe the same row. |

```sh
go test -race -shuffle=on -count=20 -run '^TestSingleSongRunsFillDownloadWindow$' ./internal/jobs
AMDL_VERIFY_UI_REGIONS=1 go test -count=1 ./apps/desktop/internal/ui
```

## Pull requests

Fill in [the template](.github/pull_request_template.md): what and why, contract
impact, how you verified it, and what you could not verify. Automated reviewers
follow [REVIEW.md](REVIEW.md); resolve every review thread before merging.

## Releases

Before a major upgrade, run the [media compatibility checklist](docs/media-compatibility.md)
and record the tool versions, results and any untested cases.

Maintainers cut releases from `main` by default via the unified **Main** pipeline (`.github/workflows/main.yml` -> `ci.yml` + `release.yml`), or manually via `workflow_dispatch` on `release.yml` as a fallback:

- **Default trigger**: push a maintainer commit to `main` whose first line is `release: vX.Y.Z` (or `release: vX.Y.Z-rc.N`), or merge a Release PR with that exact title (Squash or Merge commit). Optional trailers (`Release-Draft`, `Release-Base`, `Release-Docker`, `Release-Full-Matrix`, `Release-Gates`) are accepted in the commit body or PR description. Stable auto-releases require a non-empty `.github/release-notes/<version>.md`; RC auto-releases forbid one. Keep prep-only commits prefixed with `docs(release): ...`.
- **Stable releases (`vX.Y.Z`)**: reuse a completed full `main` push CI run
  on the exact release SHA, or call the full CI workflow alongside packaging
  (also after light-only changes or with `run_gates=true`). Recheck that SHA
  before publication. Failed, cancelled, unknown or still-pending push CI
  blocks publication. `run_gates=false` does not bypass this rule. Cross-build CLI and desktop packages from `github.sha`,
  verify every staged binary and signed update manifest on a draft release
  before publishing atomically, and publish the multi-arch image to GHCR.
- **Prereleases / RCs (`vX.Y.Z-rc.N`)**: push `release: vX.Y.Z-rc.N` directly to `main` (or merge a matching PR) with no
  prep PR required (no need to bump `internal/api/openapi.yaml` unless the API
  changed). By default RCs use the same CI policy and publish a versioned
  Docker image without moving `latest`. Set `Release-Docker: false` (or `publish_docker=false` on manual dispatch) to skip it.
  Only an explicit `Release-Gates: false` / `run_gates=false` allows an RC with light, pending or absent
  push CI; known failures still block it.

Release candidates default to the generated changelog. Leave `notes` unset:
it replaces the log, not just its introduction. For stable releases and
explicitly curated RCs, write bilingual notes (English and Simplified Chinese) at
`.github/release-notes/<version>.md` (see `.github/release-notes/README.md`).
`.github/scripts/render-release-notes.mjs` uses that file when it is non-empty,
falls back to an optional `notes` workflow input or
`.github/scripts/generate-changelog.js` otherwise, and appends the bilingual
packages & install footer. Generated
entries deduplicate contributors as `@username` when the account is known
(`Codex <codex@openai.com>` / `<noreply@openai.com>` as `@codex`, any
`Claude … <noreply@anthropic.com>` co-author as `@claude`).
