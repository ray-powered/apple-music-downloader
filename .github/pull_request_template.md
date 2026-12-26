<!-- Check only what applies or passed. Always keep "Untested / Skipped" below so reviewers can see what was not exercised. Remove only sections that do not apply (e.g. UI / Visual Evidence for non-UI PRs, Regression Coverage for non-bugfix PRs). -->

## Summary & Behavior Changes

<!-- One sentence on what this PR does and why, followed by concrete Before -> After behavior changes and any intentional non-goals. Link the issue (`Fixes #...`). -->

- **Before**:
- **After**:
- **Out of scope / unchanged**:

## Key Changes

| Area / File | What changed | Why |
| --- | --- | --- |
| `path/to/file` | Concise description | Reason |

## UI / Visual Evidence

<!-- Embed real-data before/after or key-state screenshots here in the PR body, including for backend-driven UI changes. For internal changes in UI paths, replace this section with the no-visual-change comment described in AGENTS.md. -->

- [ ] Real-data screenshots embedded below
- [ ] Motion and transitions verified
- [ ] Layout verified across locales
- [ ] Platform-specific behavior verified

## Contract & Risk Impact

<!-- Select all affected areas or None. Describe compatibility and migration steps where relevant. -->

- [ ] API / OpenAPI
- [ ] Configuration
- [ ] Database / migrations
- [ ] Media / metadata
- [ ] Output paths / filenames
- [ ] External mirrors
- [ ] Breaking changes
- [ ] None

**Impact details**:

## Verification & Review Focus

### Local Verification

- [ ] `make verify-changed`
- [ ] `make verify`
- [ ] GPU checks passed (automatic or `make verify-gpu`)
- [ ] Additional targeted tests passed

- **Additional checks**: <!-- Exact commands and results. For Apple Music catalog or metadata changes, include authoritative endpoints, fields and live samples checked. -->

### Regression Coverage

<!-- Bug fixes only. Name the affected user guarantee, why earlier checks missed it and the test assertion that failed before the fix. Identify any isolated fault used to reproduce it. -->

- [ ] Reproduced the failure before the fix
- [ ] Added or updated a regression test
- [ ] Confirmed the test passed after the fix

**Test case**:

### Platform Verification

<!-- For platform-specific changes, mark only platforms where the affected behavior was exercised at runtime. Cross-compilation alone does not count; note any unexercised relevant platforms in Untested / Skipped below. -->

- [ ] Linux
- [ ] Windows
- [ ] macOS
- [ ] Web / Wasm

### Untested / Skipped

<!-- Always keep this section. List any checks, platforms, or edge cases that were skipped, cross-compiled only, or could not be verified due to environment/device limits. Write "None" only if everything relevant ran end-to-end. -->

- **Skipped or failed checks**:
- **Unexercised platforms / environments**:

### Review Focus

<!-- Point reviewers to 1–3 files, invariants or edge cases. -->
