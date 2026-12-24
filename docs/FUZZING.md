# Fuzzing program

This document describes scbake's Go fuzzing targets and the conditional
phased-lean scheduled program selected by the GPM decision for issue #240. It is
the policy and operator reference for the nightly workflow, corpus cache,
failure handling, target contracts, and defect escalation.

**Status: merged workflow, conditional program.** The Phase 1 test-only targets
and the Phase 2 workflow skeleton (including its `schedule` and
`workflow_dispatch` triggers) are merged at `fd94173`. The program remains
conditional: the owner approvals and gates listed in
[Blocking gates](#blocking-gates) are unresolved open-owner items, failure-
artifact/triage automation stays disabled, and expansion is not authorized.
Do not treat this document or the merged workflow as proof that the live GitHub
Actions runtime, cache, cold-compile time, or permissions have been verified on
a hosted runner. These open items remain limitations/residuals of the current
program.

## Relationship to pull-request CI

Pull-request and push CI remain **seed-only**: ordinary `go test` runs the fuzz
targets' seed corpora on the existing Linux/macOS/Windows matrix, and no
`-fuzz` invocation runs on `pull_request` or `push`. The nightly workflow is the
only place that invokes `go test ... -fuzz`, and it triggers only on a UTC
schedule and `workflow_dispatch`.

No production code, no `#241`-cited targets, and no other defect workstreams are
changed by the fuzzing program.

## Target inventory

All targets have the owner `@Emin-ACIKGOZ` (see
[MAINTAINERS.md](../MAINTAINERS.md)). The workflow's completeness gate computes
every `func Fuzz...` in `*_test.go`, checks it with
`go test <pkg> -list '^Fuzz'`, and requires every discovered target to be
classified as exactly one of the scheduled or deferred allowlists below. Unknown,
missing, duplicate, or unclassified targets fail the job.

### Phase 1 targets (new, test-only)

| Target | File | Required invariant / oracle | Contract notes |
| :-- | :-- | :-- | :-- |
| `FuzzSafePath` | `internal/util/fileutil/safepath_fuzz_test.go` | Temp fixture base/outside roots; arbitrary target string. A successful result is absolute, clean, lexically at/inside the base, and symlink-resolved at/inside the resolved base. Traversal, foreign absolute paths, and escaping symlinks are rejected; negative controls and an oracle-mutation guard prove the checks can fail. | `baseDir` equality is allowed for `""` and `"."` per the current production contract; it is not asserted to be a strict child. Symlink fixtures are guarded for platforms where creation is unavailable. |
| `FuzzSanitize` | `internal/util/sanitize_fuzz_test.go` | Output is valid UTF-8 with no raw C0/DEL/C1 controls (including C1 `U+009B`) or documented bidi/line controls (`U+061C`, `U+200E`–`U+200F`, `U+2028`–`U+202E`, `U+2066`–`U+2069`); invalid UTF-8 bytes are escaped as `\xNN`; ordinary text (including zero-width joiner `U+200D`) is preserved; `Sanitize(Sanitize(s)) == Sanitize(s)`. | Does not widen to all Unicode `Cf`. `FuzzSanitizeModuleName` is intentionally excluded (see below). |
| `FuzzManifestSaveLoad` | `internal/manifest/roundtrip_fuzz_test.go` | Valid UTF-8/TOML-safe generated `Projects`, `Templates`, `Metadata`, and `ManagedFiles` survive `Save`/`Load`; success leaves only `scbake.toml` (no temp leftovers); failed saves (invalid UTF-8 and failed rename after temp creation) publish no partial manifest and remove the temp; unique temp root per iteration and cleanup of the fixture's package-global `manifestStates` entry. | Generated `scbake_version` is deterministically mapped into the accepted Load domain: empty (defaulted to `DefaultSbakeVersion`), each supported allowlist version, and each unprefixed spelling. Invalid or unlisted versions are still rejected by `Load` and covered by deterministic `version_test.go` tests; the committed `ver="0"` seed `testdata/fuzz/FuzzManifestSaveLoad/77c396f774dc5298` pins the oracle regression. Relative fields are generated so documented relative-path normalization is a no-op; negative controls pin failure cleanup. |
| `FuzzFindProjectRoot` | `internal/manifest/findroot_fuzz_test.go` | Arbitrary input is mapped lexically under bounded temp fixtures (never raw host-relative input). Result is absolute, clean, deterministic, honors manifest-in-start preference, `.git` boundary fallback, markerless ancestor rejection, and explicit `AllowAncestorSearch` opt-in. | Does not fuzz arbitrary host directories; markerless assertions skip only when the temp fixture is itself under a host project marker. |
| `FuzzTransactionJournalBytes` | `internal/filesystem/transaction/journal_fuzz_test.go` | Raw bytes bounded to 64 KiB written to a temp `journal.jsonl`. Parsed journals have v1/v2 version, header PID > 0, known create/backup ops, and v2 committed state tied to the regular marker. Negative controls reject invalid JSON/unsupported version/header PID <= 0/unknown op/terminated bad lines, honor v1 record commit vs v2 marker commit, and verify the torn-final-unterminated-invalid-JSON exception. | Matches the current contract for blank leading lines (skipped) and PID validation (only the header PID is validated; entry-level PID fields are not rejected). |
| `FuzzResolveCacheEntry` | `internal/templateregistry/resolver_fuzz_test.go` | Temp cache with explicit trusted `RegistryPolicy` fixture (pinned, configured source/version). A non-empty result is an existing regular non-directory file strictly inside `<cacheDir>/<registry>/<template>` lexically and after symlink resolution, with the expected registry/version and an identity of exactly 64 hexadecimal characters (`[0-9a-fA-F]`). Negative controls cover malformed length-64 non-hex identities, unconfigured/nil policies, missing/invalid pins, tampered trees, missing manifests, symlink escape, and a separate unit test that public `ResolveCacheEntry` fails closed for a non-default cache root with isolated HOME/XDG/config env. | Never reads host config or the default cache in the fuzz loop; uses `ResolveCacheEntryWithPoliciesAndProvenance` for explicit policies. |

Every new target also has a negative-control/mutation test so a broken oracle
fails in ordinary `go test` runs.

### Initial scheduled tier (13 targets at 30s each)

The Phase 2 initial tier is:

- Phase 1 targets: `FuzzSafePath`, `FuzzSanitize`, `FuzzManifestSaveLoad`,
  `FuzzFindProjectRoot`, `FuzzTransactionJournalBytes`,
  `FuzzResolveCacheEntry`;
- Existing targets: `FuzzTransactionCommitState`,
  `FuzzRecoverJournalCreateHash` (`internal/filesystem/transaction`),
  `FuzzHashContentEOL`, `FuzzSafeArchiveEntryName`, `FuzzInsertXMLElement`,
  `FuzzGitignoreIgnoresInternalState` (`pkg/tasks`), and
  `FuzzDetect_RoundTrip` (`internal/drift`).

### Deferred targets (documented allowlist)

These discovered targets are excluded from the initial tier and recorded in the
workflow allowlist so the completeness gate remains fail-closed:

- `internal/merge FuzzMergeIdentity`
- `internal/schema FuzzSchemaVariableValidation`
- `internal/util/fileutil FuzzExtractTarGz`
- `pkg/tasks FuzzContentAlreadyPresentIdempotency`
- `pkg/tasks FuzzContainsNormalizedXML`
- `pkg/templates/compliance FuzzDependabotUpdates`
- `pkg/templates/devcontainer FuzzDevcontainerJSON`
- `pkg/templates/makefile FuzzMakefileTestTarget`

The template targets stay deferred per the issue #240 decision unless the
decision is amended. Remaining weak/tautological or otherwise unproven targets
stay deferred pending a bounded 30s audit or explicit owner waiver; the separate
`#241` oracle rework has merged, and its deleted `FuzzValidateXML` is no longer
part of the allowlist.

### Blocked / separate workstreams

- `SanitizeModuleName` / module-path ESC/blank-line behavior is a separate known
  defect workstream. No `FuzzSanitizeModuleName` validity target is added here,
  no production fix is bundled, and a strict "valid Go module path" oracle must
  not be added to this program until the separate workstream resolves the
  contract.
- Archive extraction silent truncation (`SCB-019`/`SCB-020` in
  `ExtractTarGz`) remains a separate known defect workstream and is not fixed or
  bundled here.

## Schedule and workflow behavior

[`.github/workflows/nightly-fuzz.yml`](../.github/workflows/nightly-fuzz.yml) is
one Linux-only (`ubuntu-latest`) job:

- **Triggers:** `schedule` at `23 3 * * *` UTC (off top-of-hour) and
  `workflow_dispatch` only. There is no `pull_request` or `push` trigger. A
  scheduled workflow must exist on the default branch to run.
- **Concurrency:** `group: nightly-fuzz`, `cancel-in-progress: false`. A pending
  dispatch may replace another pending dispatch, but an active run is never
  cancelled.
- **Permissions:** workflow and job permissions are both exactly
  `contents: read`. There is no `issues: write` or other write scope, and no
  write token is exposed to fuzz steps or third-party actions.
- **Budget/timeout:** `timeout-minutes: 30` for the job. Each target runs with
  explicit positive `-fuzztime=30s`, `-fuzzminimizetime=15s`, `-timeout=180s`,
  and `-run '^$'` against exactly one target/package. Unbounded or default-forever
  fuzzing is never used; `-timeout=0` is forbidden.
- **Target presence/completeness:** the job discovers source targets and runs
  `go test <pkg> -list '^Fuzz'` per package to check for unknown/missing/
  duplicate/unclassified targets, and for each scheduled target requires
  `go test <pkg> -list '^Target$'` to print the exact target line. Missing `-fuzz`
  targets otherwise exit 0/PASS, so the list check is mandatory. Completeness or
  presence drift is recorded as a failure (package-list-failed/missing-or-
  renamed/unclassified/source-list-missing/list-failed) with its log, but the
  workflow does **not** abort before fuzzing: it continues through the bounded
  fuzz loop for every scheduled target, collecting per-target results, and exits
  nonzero only after the continue-all collection completes.
- **Failure visibility:** the step starts with explicit `set -euo pipefail`
  (matching GitHub's Bash invocation) as the fail-closed backstop for unexpected
  or infrastructure failures. Expected per-target failure points — package and
  target `go test -list` discovery, per-target log setup/append, and the fuzz
  `go test | tee` pipeline with explicit `PIPESTATUS` capture — are guarded so
  the loop records a `target|pkg|status|rc|timestamp` line after every target,
  tees per-target logs into `$RUNNER_TEMP/fuzz-logs`, continues to later targets
  after a failure so one failure cannot hide later coverage, writes the summary
  to the job and step summary on exit, and exits nonzero if any target or
  completeness check failed. Unexpected failures outside those guarded points
  (including summary, step-summary, and record writes) are not masked and fail
  closed nonzero via errexit and the EXIT trap. There is no
  `continue-on-error`/`|| true` masking or global `set +e` on the fuzz
  invocation.
- **Actions and tools:** actions are pinned to full commit SHAs:
  `actions/checkout` v7, `actions/setup-go` v7 (`go-version-file: go.mod`,
  `cache: false` to avoid overlapping the whole-GOCACHE cache with the fuzz
  corpus cache), and `actions/cache/restore`/`actions/cache/save` v6.1.0. The
  workflow does not install any unpinned tool.
- **Cold compile cost and 30-minute headroom:** `actions/setup-go` runs with
  `cache: false`, so the Go build cache is cold on each nightly runner and
  compile/link time consumes part of the 30-minute job ceiling before and around
  target execution. The headroom rationale is the 13-target × 30s = 390s pure
  fuzz budget plus per-target `go test` startup/link/baseline work, explicit
  15s minimization allowance per target, and cold compile time; this is a
  budget rationale, not a measured hosted-runner figure. The required
  scratch-repository `workflow_dispatch` live verification gate must measure
  cold-compile time and total wall time on a cold GitHub-hosted runner (also
  confirm permissions/cache/failure paths), and the first two lean nights must
  measure wall/cache/corpus growth. Residual risk: cold compile plus growing
  baseline or minimization could consume much of the 30-minute ceiling; if that
  happens, reduce target scope or adjust the budget/timeout under owner review
  rather than skipping targets silently or making fuzzing unbounded.
- **60-day schedule note:** GitHub disables scheduled workflows in public
  repositories after 60 days of inactivity. Re-enable the workflow from the
  Actions tab (or push a commit to the default branch that touches the
  workflow), then run `workflow_dispatch` to verify it.

### Corpus cache

- **Path:** `$(go env GOCACHE)/fuzz`, resolved into a step output rather than a
  hard-coded home path.
- **Key:** includes runner OS, Go version from `go env GOVERSION`,
  `hashFiles('go.mod', 'go.sum', '.github/workflows/nightly-fuzz.yml')`,
  `github.run_id`, and `github.run_attempt`. `restore-keys` use the prefix
  without run id/attempt. The key rotates every run because GitHub Actions
  caches are immutable once saved.
- **Save policy:** `actions/cache/save` runs with `if: success()` by default
  (success-only save). A failed run does not save a crasher corpus; failure
  inputs are preserved separately only under an approved security policy.
- **Limits:** cache entries unused for 7 days are evicted and the repository has
  a 10 GB cache cap. Cache save failures are reported by the action and are
  non-fatal to cache persistence by design; check the `du -sh` log step for
  corpus size growth. Never cache credentials or secrets; only trusted
  `schedule`/`workflow_dispatch` runs can write caches.

## Local commands and reproduction

A missing target on raw `-fuzz` exits 0 with a "no fuzz tests to fuzz" warning,
so always check `-list` first and fail closed:

```sh
pkg=internal/util/fileutil
target=FuzzSafePath

# Fail-closed target presence check: this must print the exact target line.
go test "./${pkg}" -list "^${target}$" | grep -Fxq "${target}"

# Bounded local run with explicit positive flags.
go test "./${pkg}" -run '^$' -fuzz "^${target}$" \
  -fuzztime=30s -fuzzminimizetime=15s -timeout=180s
```

Repeat with one package/target pair at a time (never a multi-target `-fuzz`
pattern). Do not omit `-fuzztime`, do not use `-timeout=0`, and do not run an
unbounded soak. A failing crasher is written under
`<package>/testdata/fuzz/<Target>/<hash>`; replay it with:

```sh
go test "./${pkg}" -run "FuzzTarget/<hash>"
# or, explicitly anchored to the target and corpus entry:
go test "./${pkg}" -run '^FuzzTarget$/<hash>$'
```

See the scheduled target list above for the package of each target.

## Failure artifacts, public triage, and security policy

**Default policy (security-deferred):** scbake is a public repository and
[`.github/SECURITY.md`](../.github/SECURITY.md) directs vulnerability reports to
private disclosure through GitHub Security Advisories. Until the
security owner/maintainer records an explicit policy decision, there is **no
automatic** raw failure artifact upload and no automatic public triage issue from
the nightly workflow. The workflow:

- fails the job closed and reports failures in the per-target summary and job
  logs/step summary;
- does **not** automatically upload raw failing inputs/logs as a public
  artifact;
- does **not** automatically open or comment on a public triage issue;
- keeps the job read-only (`contents: read` only).

Public Actions logs can still contain failure messages or test inputs, so treat
raw fuzz failures as potentially sensitive. Do not paste raw inputs or exploit
details into a public issue. Follow [`.github/SECURITY.md`](../.github/SECURITY.md)
for private reporting, and triage manually or under an explicit
security-owner-approved private-safe path.

If the security owner later explicitly approves public synthetic failure
artifacts, the conditional design is:

- a short-retention (`7` days) artifact containing only newly generated failing
  inputs/logs, excluding the committed seed
  (`pkg/tasks/testdata/fuzz/FuzzSafeArchiveEntryName/c1cbf34c66a5db43`) and never
  uploading the whole workspace/testdata;
- a unique artifact name such as `fuzz-failure-<run_id>-<run_attempt>` with
  `if-no-files-found: warn`;
- a **separate** least-privilege triage job (`needs: [fuzz]`, `if: failure()`)
  with `contents: read` and `issues: write` only, pinned tooling, exact
  deduplication, and metadata-only issue/comment bodies naming target(s),
  package, commit, run URL, artifact name/URL if enabled, and the private
  `SECURITY.md` link;
- existing labels `bug`, `needs-triage`, and `area:tests` (verify label
  existence before use), no raw failing inputs or exploit details in public
  issue bodies, no issue on success/cancel, and an issue-step failure that never
  masks the fuzz failure or artifact;
- never claiming a minimized input is attached unless the file actually exists.

Without that explicit approval, automatic artifact upload and triage-issue
creation remain **deferred**; this is the recorded amendment to the original
acceptance wording.

## Committed crashers and corpus policy

- Generated interesting inputs live in the Actions fuzz corpus cache, not in the
  repository.
- Never commit a failing seed to `master` or a pull request, and never weaken an
  oracle to hide a production defect.
- A minimized crasher may be committed under `testdata/fuzz/<Target>/<hash>` only
  **after** the underlying production defect has been separately fixed and
  verified (or after a test/oracle defect has been fixed), and the normal test
  suite reproduces and passes it. Reference the separate fix/issue.
- The workflow never runs `git commit` or `git push` and never edits production
  code.

## Defect discovery: stop, report, and separate GPM debate

If tests, fuzzing, CI, review, or any other observation uncovers a **novel
production defect**:

1. **Stop** the #240 work immediately; do not fix the defect in this branch and
   do not weaken or hide it in the target/oracle.
2. **Report** it separately to the user with the exact `origin/master` SHA,
   target/command, failing input file/content, error/stack output, minimal
   reproducer, observed vs expected behavior, and whether it may be
   security-sensitive.
3. Treat the defect as a new issue and run the full GPM-style fix debate on its
   own separate local branch/worktree. Only after that separate process fixes and
   verifies the defect may the minimized crasher become a committed regression
   seed.
4. If a target cannot satisfy its invariant without hitting the defect, mark the
   #240 acceptance item blocked/no-decision rather than merging a tautological or
   failing target.

Known archive `ExtractTarGz` silent truncation (`SCB-019`/`SCB-020`) and
`SanitizeModuleName`/module_path ESC/blank-line defects remain separate
workstreams and are never fixed or bundled here.

## Expansion, deferral, and ClusterFuzzLite/OSS-Fuzz

The initial tier is 13 targets at 30s. A named maintainer/owner and tracking
issue must exist for the expansion review; there is no unowned calendar trigger.

Expand the same scheduled list to the remaining non-template targets at
`-fuzztime=60s` and `timeout-minutes: 45` only after **all** of:

- 28 days of scheduled operation (or an earlier explicitly agreed owner review)
  with at least 95% successful runs;
- median wall time of at most 12 minutes;
- documented nightly budget/corpus-growth review; and
- `#241` merged plus a bounded 30s audit of its targets, or an explicit owner
  waiver for named targets.

Template targets remain deferred unless the issue #240 decision is amended. The
workflow completeness check must pass after any expansion list edit, and the
workflow file hash in the cache key invalidates the old corpus prefix on a
target-list/budget change.

ClusterFuzzLite/OSS-Fuzz integration is deferred: add no `.clusterfuzzlite/`,
OSS-Fuzz project, PAT, storage repository, or workflow now. Revisit only after at
least four weeks of scheduled operation with a named signal metric (for example
a real production defect/crasher or sustained corpus/coverage growth) and a new
GPM decision; elapsed time alone is not adoption.

## Blocking gates

Per the conditional decision record, these open-owner approvals/gates remain
unresolved for the merged workflow and must be recorded before expansion or
Phase 3 automation (and before treating the conditional program as fully
approved):

1. **Maintainer/decision owner (#240):** ratify the conditional acceptance
   wording/amendments: six Phase 1 targets; exclude/block `FuzzSanitizeModuleName`
   to the separate workstream; 13-target/30s initial tier and 30m timeout
   (amending literal `16 targets / 60s`); revised 13 list; template deferral;
   expansion gate and named owner; crasher-after-fix wording.
2. **Security owner/maintainer (`.github/SECURITY.md`, `docs/TRIAGE.md`):** choose
   and record the public-repo failure policy: (a) default private-safe/deferred
   raw artifact and auto-issue (current implementation), or (b) explicit
   acceptance of public synthetic failure artifacts with 7-day retention and a
   metadata-only issue in a separate least-privilege triage job, including label
   and dedupe approval.
3. **Maintainer/tech owner (target contracts):** approve the contract decisions
   documented in the target table: `SafePath` base equality; `Sanitize` exact
   escaped set; manifest TOML-safe fields/round-trip normalization/
   `manifestStates` cleanup; `FindProjectRoot` fixture mapping/boundary coverage;
   journal blank-line/header-PID/v1-v2/torn rules; `ResolveCacheEntry`
   explicit-policy fixture and public-entry fail-closed test. If a contract
   requires a production change, stop under the defect rule.
4. **CI/workflow owner:** approve cron `23 3 * * *` UTC + `workflow_dispatch`,
   concurrency `cancel-in-progress: false`, 30m/45m timeouts, permissions split,
   pinned action SHAs (including the new `actions/cache` dependency), cache
   success-only key/restore policy, and one scratch-repository `workflow_dispatch`
   live verification gate (or explicit acceptance of unverified Actions runtime
   residual risk). That gate must measure cold-compile time and total wall time
   with `setup-go cache: false` against the 30-minute ceiling.
5. **Maintainer/issue owner:** designate a named owner and tracking mechanism for
   the 28-day/expansion review and docs links; confirm whether #241
   weak/template targets stay deferred; confirm no ClusterFuzzLite/OSS-Fuzz/PAT
   workflow now.

These unresolved gates and the conditional status remain open. No workflow,
production, or security-policy change is made by this documentation
reconciliation.

The first two consecutive lean nights should measure baseline collection,
cold-compile time, wall time, cache size, and corpus growth; if median wall
exceeds budget or the cache approaches 10 GB, reduce scope/adjust budget/prune
under owner review rather than silently skipping targets. A failed live runtime
check or unresolved approval returns #240 to no-decision/blocked; Phase 1 may
proceed only under a separate staged amendment.
