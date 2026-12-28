# scbake Architecture

This document explains scbake's design for contributors and maintainers.

## Overview

scbake is a **manifest-driven project scaffolder with rollback** built on three core concepts:

1. **Handlers** - Plugins (language packs, templates) that define what to create
2. **Tasks** - Discrete operations (create files, run commands) that handlers compose
3. **Transactions** - Rollback of created paths and backed-up files

```
User Command (scbake new)
    ↓
Handler Discovery & Registration
    ↓
Handler.GetTasks() → []Task
    ↓
Priority Sorting (execute in order)
    ↓
Task Execution (with transaction tracking)
    ↓
On success: Commit (delete backups)
On failure: Rollback (delete verified created paths deepest-first; restore backups)
```

---

## Core Components

### 1. Handler Interface

All language packs and templates implement this interface:

```go
// pkg/lang/registry.go
type Handler interface {
    GetTasks(targetPath string, templateDir string, registryCacheDir string, vars map[string]string) ([]types.Task, error)
}

// pkg/templates/registry.go
type Handler interface {
    GetTasks(targetPath string, templateDir string, registryCacheDir string) ([]types.Task, error)
}
```

Language handlers take one extra parameter, `vars map[string]string`, which
carries only the explicit `--set` values for the current invocation. Template
handlers keep the three-path form; they read inputs from `.Metadata` while
rendering.

The three path parameters support the **template resolution chain**:
1. `targetPath` — project root directory
2. `templateDir` — local override directory (`--template-dir` or `$SCBAKE_TEMPLATE_DIR`)
3. `registryCacheDir` — pulled template cache (`~/.cache/scbake/templates/`)

Tasks created at plan time use `registryCacheDir` and trusted
`TaskContext.RegistryPolicies` (per-template SHA-256 pins plus configured source
identity) later at execution time to resolve template files through the chain:
**local overrides → configured registry cache → embedded defaults**.

Handlers that resolve templates while building the plan (before execution time)
should implement the optional `types.RegistryPolicyHandler`
(`GetTasksWithRegistryPolicies(..., policies []templateregistry.RegistryPolicy)`);
core prefers it and passes trusted pins and source identity. The legacy
`types.RegistryAwareHandler`/`GetTasksWithRegistries(..., registries []string)`
shape remains for compatibility but only resolves matching pins from the default
user registry config and fails closed otherwise. The base `Handler` interfaces
are unchanged, and handlers that only create `CreateTemplateTask` need not
implement either optional interface.

Tooling template handlers may optionally implement `templates.MetadataProvider`
(description, supported languages, required binaries/flags, `--set` keys) for
`list templates`, and `templates.CompatibilityProvider` for language
compatibility. `new` and `apply` preflight selected templates against the
selected `--lang` and manifest projects at or below the target before planning
or creating transaction state; when no project matches at or below a nested
target, the deepest enclosing project (including a root project at `.`) supplies
its language. An incompatible selection fails unless `--force` is set, which
warns on stderr and continues. Unknown compatibility (no metadata or predicate,
empty `SupportedLanguages` without a restricting predicate, or a target with no
known language) is allowed. `update` only reconciles recorded templates and
skips this preflight so a previously forced template remains updatable.

**Responsibility**: Given a project path, return a list of tasks to execute.

**Examples**:
- `pkg/lang/go/go.go` - Go language handler
- `pkg/templates/makefile/makefile.go` - Makefile template

**Key insight**: Handlers inspect the target tree but do not modify it; they only produce tasks.

### 2. Task Interface

All operations (file creation, command execution, etc.) implement this interface:

```go
// internal/types/plan.go
type Task interface {
    Description() string
    Priority() int
    Validate(tc TaskContext) error
    Execute(tc TaskContext) error
}
```

`Validate` is the read-only dry-run path: it must perform the same pre-write
checks and return the same error `Execute` would return for the same starting
state without creating, modifying, or deleting anything. `Validate` purity/parity
is a documented expectation, not mechanically enforced; per-task exceptions and
`TaskContext.Manifest` caveats apply.

**Six built-in task types** in `pkg/tasks/` plus `compliance.LicenseTask`
(`pkg/templates/compliance`, a managed-file writer replayed by `update` and
`drift --repair`):

| Type | Purpose | Example |
|------|---------|---------|
| **CreateTemplateTask** | Create files from Go templates (managed writer) | Create `Makefile` from template |
| **AppendFileTask** | Append to a file, creating it if absent (idempotent) | Append an entry to `.github/CODEOWNERS` |
| **ExecCommandTask** | Run an external command directly (argv, no shell) | `go mod init` |
| **CreateDirTask** | Create directory structure | Create `src/` directory |
| **InsertXMLTask** | Insert XML into existing files | Add plugin to `pom.xml` |
| **ScaffoldTask** | Run a generator in an empty staging leaf, then move its output into the target | Scaffold a Vite + Svelte project |
| **LicenseTask** (`pkg/templates/compliance`) | Generate/repair managed `LICENSE` from the embedded SPDX snapshot | Create `LICENSE` for `compliance` |

**Key insight**: Tasks are **self-contained operations** with their own error handling; file tasks integrate with transaction tracking.

### 3. Transaction System

scbake's transaction system provides **rollback for handled failures**:

```mermaid
sequenceDiagram
    participant E as Executor
    participant T as Transaction Manager
    participant FS as Filesystem

    E->>T: Execute Task 1
    T->>FS: Backup/Track File 1
    E->>T: Execute Task 2
    T->>FS: Backup/Track File 2
    E->>T: Execute Task 3 (FAILS)
    Note over E,FS: Failure detected, starting rollback
    T->>FS: Delete verified created paths deepest-first
    T->>FS: Restore backed-up files
    Note over E,FS: Tracked changes rolled back (handled failures)
```

**Location**: `internal/filesystem/transaction/`

**Key features (scoped):**
- ✅ Tracks created files and directories and backs up existing regular files before overwrite
- ✅ Deepest-first, content-verified deletion of created paths; backups restored from the transaction directory
- ✅ Manifest updates published by temp-file rename (process-crash ordering only; no power-loss guarantee)
- ✅ Narrow cleanup of committed dead-owner and stale journal-less transaction directories on the next `new`; there is no general orphan-backup sweep
- ✅ Non-blocking per-root advisory lock (`.scbake/lock`) for mutating runs

Rollback is process-level and best-effort. SIGINT and SIGTERM cancel the running
task context and child process, run the normal rollback path, and exit 130 or
143. A signal that arrives after commit still exits 130/143 even though the
state is committed, and a second signal exits immediately without deferred
rollback, leaving the journal for recovery. SIGKILL and other abrupt process termination bypass
deferred cleanup, so every tracked mutation is recorded in an fsynced
`.scbake/tmp/tx-*/journal.jsonl` before it happens. The next `apply`, `update`,
`accept`, `unmanage`, `drift --repair`, or `drift` (including their `--dry-run`
paths where coded) reports a dead owner's uncommitted journal instead of
reporting the tree clean; `list` and template commands do not read project
transaction state. `scbake recover` replays it to restore backups and remove
verified created paths. Manifest saves put their temp file inside the active
transaction directory, and recovery sweeps dead root manifest temps only while
recovering an actual dead uncommitted transaction; a root temp without a dead
transaction is retained, and a temp owned by a live or unverified-live PID is
kept until exit or an explicit override.

This ordering protects against process crashes; it is **not** a power-loss
durability guarantee. Journal records and the commit marker are fsynced, but
backup bytes, new transaction/journal directory entries, the commit-marker
directory entry, and the manifest directory entry are not fsynced. Commit is an
atomically renamed regular `committed` marker, so a committed transaction is
never rolled back; cleanup failure after commit returns `ErrCommitted` as a
success-with-warning, and committed dead transaction directories are skipped by
`recover`/`ListPending` and cleaned by the next `new` sweep.
Malformed journals fail closed unless `recover --discard` is passed; a
verified-live owner is refused even under `--force`/`--discard`, while an
unverified live PID needs an explicit override that is unsafe if that owner is
still live.

Rollback restores backed-up existing files after containment revalidation, but
it overwrites the current path without comparing current bytes or hashes, so
external edits made during the run are clobbered. Rollback warnings (for example a created path whose
hash no longer matches) go to stderr only, do not block cleanup, and do not
retain the journal/backups; retained created paths become untracked residue that
`recover` cannot revisit.
There is no general orphan backup sweep: cleanup covers committed dead-owner
transaction directories and stale journal-less directories on `new`, while
malformed, uncommitted dead, and `.scbake-remove-*` bootstrap staging
directories are retained.

Owner liveness compares process start tokens on Linux (`/proc`), macOS (libSystem
`sysctl`), and Windows (`GetProcessTimes`), and falls back to PID-only on other
Unix platforms without a token (such as BSD). The macOS and Windows paths are
implemented and covered by package tests; CI runs the full race suite on Linux
and macOS and package tests on Windows (excluding `./tests` and `-race`), while
arm64/BSD/other runtime parity remains unverified.

External commands are tracked only when their outputs are predicted. `Track`
backs up an existing regular file but treats an existing directory as a no-op,
so a pre-existing dependency tree such as `node_modules` is not snapshotted; a
failed install can add, update, or prune packages. Treat such trees as disposable
and reinstall from the manifest and lockfile. For `ExecCommandTask.ArchivePath`,
only zip entry names/paths and destination paths are validated/tracked: modes,
sizes, entry counts, and symlink/special entries are not checked, and external
`unzip` is trusted and may create symlinks or special entries; tar extraction
can truncate silently at the per-entry cap with no aggregate limit.
Undeclared writes, network/service effects, inherited environment beyond
`SCBAKE_REGISTRY_TOKEN_*` scrubbing, and raw child stderr (up to 4 KiB in error
strings) remain outside the rollback/sanitization guarantee.

**Per-root locking**: `new` (after bootstrap), `apply`, `update`, `accept`,
`unmanage`, `drift --repair`, and `recover` (only when pending transaction state
exists) acquire a non-blocking exclusive advisory lock on `<root>/.scbake/lock`
and hold it through commit or rollback. `recover` returns without taking the
lock or creating `.scbake` when no transaction state exists. `apply --with git`
runs its read-only Git preflight before the lock, and `new` preflights Git, then
creates the directory and empty manifest before taking the lock. The lock is
scoped to the manifest root, not a subproject, so parallel runs under one root
serialize. A second mutator fails fast with exit 75 (`EX_TEMPFAIL`) before any
project mutation; callers should retry after the active run finishes. Existing-
project commands also fail rather than creating a missing root. Read-only
commands and all `--dry-run` runs do not acquire the lock. The kernel releases
the lock when the process exits or crashes, so a leftover lock file is harmless;
normal release removes the file and prunes an empty `.scbake` directory. The
lock is advisory only for non-scbake writers, and bootstrap/recovery removal
releases the lock before renaming the root, leaving a narrow release-before-
rename race. A `new`
crash after mkdir/empty-manifest creation but before the journal leaves an
orphan directory with no journal that `recover` cannot see. The manifest mtime check remains
as a best-effort fallback for non-scbake writers; the root lock is the primary
scbake-vs-scbake guard (see the optimistic-locking limitation below).

Rollback is content-aware: a created regular file is deleted only when the raw
SHA-256 recorded by the transaction still matches the current bytes. File-task
writes record the hash before writing; declared command outputs, archive
destinations, and the manifest are snapshotted after their write. A created
directory is removed deepest-first only when empty. Created regular files with
no recorded hash (for example legacy journals or interrupted writes) are kept
with a warning.

The first content snapshot of a created path is authoritative: later command
writes do not refresh it. If `go mod init` creates `go.mod` and a later command
in the same transaction (such as `go mod edit` or `go mod tidy`) modifies it
before a failure, rollback sees bytes that no longer match and keeps the file
with a warning. This is intentional: rollback will not delete bytes it cannot
prove the transaction wrote. A failed `apply --lang go` on a project without
`go.mod` can therefore leave a new, possibly unusable `go.mod`; `new` normally
avoids this because a failed `new` removes the whole project directory, though a
lock-busy failure leaves the bootstrap residue described above. Recover by
repairing the leftover directive and rerunning `apply`: set `GOTOOLCHAIN=local`
and use `go mod edit -go=<valid version>`, edit the `go` line in `go.mod` by
hand, or delete and recreate `go.mod`. `GOTOOLCHAIN=local` is needed because
under the default `GOTOOLCHAIN=auto`, a residue such as `go 1.999` makes even
`go mod edit` fail while it tries to download that toolchain. Plain
`go mod tidy` only works once the directive is satisfiable.

The check is forensic, not atomic: a writer can still replace bytes between
verification and unlink, and a background child can race the post-command
snapshot. Those races are accepted residuals.

---

## Execution Flow

### Loading & Discovery

```go
// cmd/apply.go → internal/core/run.go
func RunApply(rc RunContext, reporter types.Reporter) error {
    // 1. Discover project root & load manifest
    m, rootPath, err := manifest.Load(rc.TargetPath)

    // 2. Initialize transaction system
    tx, err := transaction.New(rootPath)

    // 3. Build execution plan
    plan, _, changes, err := buildPlan(rc)
}
```

**What happens**:
1. **Root Discovery**: `manifest.Load` walks up the directory tree from `TargetPath` until it finds an `scbake.toml` or a `.git` folder. Discovery is **bounded by the nearest Git root**: a manifest at or below that root is used, a manifest above it is ignored, and a manifest in the start directory is always accepted as local. When no `.git` bounds a marker-less tree, an ancestor manifest is adopted only with the `--allow-ancestor-search` opt-in (`manifest.LoadWithOptions`); otherwise discovery falls back to the start directory. This enables **Native Monorepo Support**, where a single root manifest manages projects in subdirectories, without silently trusting a stray manifest in a shared parent. The `git` template preserves that boundary: it is skipped when the target already contains `.git`, when the same filesystem walk finds a `.git` marker above it (even if Git refuses to inspect that repository because of `GIT_CEILING_DIRECTORIES`, an empty/corrupt `.git`, or dubious ownership), or when Git reports it inside a work tree (`GIT_DIR` alone can make an unrelated target appear inside one; `GIT_DIR` plus `GIT_WORK_TREE` naming another repository is not detected, and the template's Git commands then operate on that other repository, so unset both when using `--with git`). A bare repository has no `.git` marker and is not detected; do not apply `--with git` inside one. A nested `.git` created by an older version is not repaired automatically and must be removed manually.
2. Initialize transaction system at the discovered `rootPath` to ensure cross-project rollback.
3. Build list of tasks to execute.

**Manifest validation and errors:** `LoadWithOptions` applies the default
version, rejects unsupported/future or malformed `scbake_version` values, and
validates recorded sources before planning, normalization writes, fingerprint
updates, or any persistent mutation. A TOML decode failure includes sanitized,
bounded parser detail and fixed single-line recovery guidance (fix the file,
restore from version control or an external backup, or move it aside with the
state-loss warning and regenerate with `apply`/`new`; scbake keeps no durable
backup and `scbake recover` is the hint for interrupted runs). Read,
permission, missing-file, containment, and non-regular-file errors keep their
accurate cause without corrupt-manifest guidance. Mutating commands generally
take the root lock before loading the manifest: transient lock acquisition/release
is permitted on rejection, with no persistent residue or manifest change, and a
busy lock keeps exit `75` precedence. Exceptions: `new` preflights Git, creates
the directory and empty manifest, then locks; `apply --with git` runs its
read-only Git preflight before locking; and `recover` returns without taking the
lock or creating `.scbake` when no transaction state exists. On the CLI, `apply`, `update`, and `new` suppress usage for
runtime/domain errors while preserving usage for flags, argument counts,
`--conflict-strategy` validation, and malformed `--set` syntax; `accept`,
`drift`, and `unmanage` remain silent, and `recover`, `template`, and `help`
keep their baseline behavior.

### Phase 2: Planning

```go
// internal/core/run.go
func buildPlan(rc RunContext) (*types.Plan, string, *manifestChanges, error) {
    // 1. Get language handler (if --lang specified)
    handler, err := lang.GetHandler(rc.LangFlag)
    langTasks, err := handler.GetTasks(rc.TargetPath, rc.TemplateDir, rc.RegistryCacheDir, rc.SetVars)
    plan.Tasks = append(plan.Tasks, langTasks...)

    // 2. Get template handlers (if --with specified)
    for _, tmpl := range rc.WithFlag {
        handler, err := templates.GetHandler(tmpl)
        tmplTasks, err := handler.GetTasks(rc.TargetPath, rc.TemplateDir, rc.RegistryCacheDir)
        plan.Tasks = append(plan.Tasks, tmplTasks...)
    }

    // 3. Sort by priority
    sort.Slice(plan.Tasks, func(i, j int) bool {
        return plan.Tasks[i].Priority() < plan.Tasks[j].Priority()
    })
}
```

**What happens**:
1. Call each handler's `GetTasks()` method
2. Collect all tasks into plan
3. Sort by priority (so directory creation happens before file creation)

### Phase 3: Execution

```go
// internal/core/executor.go
func Execute(plan *types.Plan, tc types.TaskContext, reporter types.Reporter) error {
    for _, task := range plan.Tasks {
        reporter.TaskStart(task.Description(), current, total)
        err := task.Execute(tc)
        if err != nil {
            return err  // ← triggers transaction rollback via defer
        }
        reporter.TaskEnd(err)
    }
}
```

**What happens**:
1. For each task (in priority order):
   - Show spinner (CLI feedback)
   - Execute task (with transaction tracking)
   - Show success/failure indicator
2. If any task fails:
   - Transaction `Rollback()` is called (via defer in `RunApply`)
   - Backups are restored from the transaction directory.

### Phase 4: Finalization

```go
// internal/core/executor.go + internal/core/run.go
func executeAndFinalize(...) error {
    // 1. Execute non-version-control tasks, then run the between callback:
    //    persistManifestState updates/saves the manifest before the Git band
    err := executePlan(plan, tc, reporter, int(types.PrioVersionControl), func() error {
        return persistManifestState(m, tc, changes, rootPath, tx)
    })

    // 2. executePlan itself continues into version-control-band tasks
    //    (Git init/add/commit), so the initial commit captures the final manifest

    // 3. Commit transaction (write commit marker; delete backups/journal)
    err := tx.Commit()
}
```

**What happens**:
1. Tasks execute in priority order. The executor splits the plan at the
   version-control band (`PrioVersionControl`); ordinary tasks run first.
2. In the between callback, scbake merges and persists the manifest
   (`Track(manifest)` → `SaveWithTempDir` → snapshot) **before** Git tasks run,
   so the initial Git commit captures the final manifest.
3. Version-control tasks (when selected) execute after manifest persistence.
4. `tx.Commit()` publishes the `committed` marker and cleans up backups/journal.
   No directory fsync is performed, so this is process-crash ordering only, not
   a power-loss durability guarantee.

---

## Key Design Patterns

### 1. Priority Bands

Tasks execute in bands, ensuring correct ordering:

| Band | Range | Why | Examples |
|------|-------|-----|----------|
| PrioDirCreate | 50–99 | Directories must exist before file creation | `mkdir src/` |
| PrioLangSetup | 100–999 | Language initialization | `go mod init`, `npm init` |
| PrioConfigUniversal | 1000–1099 | Config files before linting | `.editorconfig` |
| PrioCI | 1100–1199 | CI setup after config | GitHub Actions |
| PrioLinter | 1200–1399 | Linters after framework setup | ESLint config |
| PrioBuildSystem | 1400–1499 | Build tools after all setup | Makefile |
| PrioDevEnv | 1500–1999 | Development setup last | Dev container |
| PrioVersionControl | 2000–2100 | Git must be last (commits everything) | Git init |

**Implementation**: `NewPrioritySequence(base, max)` gives you the next available priority in your band.

### 2. Manifest as Source of Truth

`scbake.toml` is the **single source of truth** for project state. Running
`scbake new demo --lang go --with editorconfig --set go_version=1.27.3` writes:

```toml
scbake_version = "v0.3.0"

[[projects]]
  name = "demo"
  path = "."
  language = "go"
  source = "builtin@v0.16.32"

[[templates]]
  name = "editorconfig"
  path = "."
  source = "builtin@v0.16.32"

[metadata]
  go_version = "1.27.3"

[managed_files]
  ".editorconfig" = "9a59be2b2273da919904dc36048d240a38cfe1e4d528f6c5222fee868360b34d"
  ".gitignore" = "5f93f936a7096c41860b0c66ca27264cf6d2d2dc4dce71505963c76462bbbe03"
  "main.go" = "dbab7a356d8c97f9f4bb306186a30b801e2ea07cb7fd2d4e4aa3bcf6a94e706f"
```

| Key | Meaning |
|-----|---------|
| `scbake_version` | Manifest **schema** version, not the CLI release version. Default `v0.3.0`; Load accepts the exact discrete allowlist `{v0.0.1, v0.1.0, v0.2.0, v0.3.0}` (optional single lowercase `v`, raw spelling preserved) and rejects newer/unlisted/malformed values. Save validates UTF-8/sources only (no schema-version or structural validation). |
| `[[projects]]` / `[[templates]]` | One table per applied language pack / tooling template; `path` is root-relative (`"."` for root). Optional `source` records canonical provenance (`builtin@<version>`, `override:<hash>`, `registry:<name>@<version>[#<cache-identity>]`, sorted `;` composites); legacy entries without `source` load and are backfilled on the next mutating run. |
| `[metadata]` | Inputs declared by template schemas (including defaults), values passed with `--set`, and `--license`/`--copyright-holder`. Omitted when empty. |
| `[managed_files]` | SHA-256 of every template-rendered file scbake manages, EOL-insensitive for NUL-free content, keyed by path relative to the manifest root. Drives `update` and `drift`. Omitted when empty. |
| `[accepted_files]` | Optional map of root-relative managed key to the SHA-256 of working-tree bytes the user accepted with `scbake accept`. Drift compares the working tree against this hash; `managed_files` and the committed base stay pristine. Omitted when empty. |
| `unmanaged_files` | Optional sorted, deduplicated list of root-relative paths detached with `scbake unmanage`. `update`/`drift --repair` filter their managed writers at plan time, and `apply` skips them unless `--force` re-manages the path. Omitted when empty. |

`[[projects]].path` and `[[templates]].path` name the same directory as the
matching `[managed_files]` key prefix: keys are root-relative, so a `"."` entry
(the root project) has no prefix, while `svc` yields keys such as `svc/main.go`.
Manifests written before keys were scoped may also contain flat,
project-relative keys. Older manifests may contain absolute paths: those that
resolve inside the discovered root are rebased against it in memory when the
manifest is loaded, and mutating commands that save the manifest (`apply`,
`update`, `accept`, `unmanage`, `drift --repair`) persist the relative form.
Absolute paths outside the root —
a moved or copied checkout, or a symlink alias of the root — are left unchanged
and must be fixed by hand: `apply` rejects absolute project paths as
non-relative, and `update`/`drift --repair` cannot rely on such entries. An
outside-root absolute **project** path fails the run with `project "svc" has an
invalid path …: path must be relative to the repository root` when a relative
template entry still matches the target, and reports no recorded templates when
nothing matches (for example, when both entries are outside the root). An
outside-root absolute **template** path on its own does not fail anything: a
relative project updates normally and that template entry is left unchanged,
though a later `apply` may add a relative template entry beside it.

Relative paths written by older builds are not rewritten, because the working
directory that authored them cannot be recovered. A recorded `./svc` never
matches: canonical paths are cleaned, so only the cleaned spelling can compare
equal. `repo/svc` matches only when it already is the target's canonical
root-relative path (for example, when the manifest root is the parent of
`repo`). It is inert when the manifest root is `repo` itself and the entry was
written from that root's parent: the target's canonical path there is `svc`, so
the entry names nothing. Project and template entries are matched independently,
so an inert entry only fails the run when it is the only entry naming the
target: `update`/`drift --repair` then report no templates and write nothing.
A valid `svc` entry beside an inert `./svc` still selects the target and
updates normally. A legacy `"."` is **not** inert: it is indistinguishable
from a genuine root project, so `update` or `drift --repair` run at the root
selects it and writes the recorded templates into the repository root —
creating root files such as `main.go`, `Makefile`, `.editorconfig`, and
`.github/workflows/main.yml`, overwriting existing files or leaving
`*.scbake-new` artifacts. Fix such an entry by hand, or re-apply at the
intended target and remove the stale entry. Leave `"."` unchanged when it
really is the root project.

The hashes above are real values from the current embedded templates; they change
whenever a rendered template changes. `[metadata]`, `[managed_files]`,
`[accepted_files]`, `unmanaged_files`, and project/template `source` values are
omitted when empty, so a manifest for a run with no language pack has no
`[[projects]]` or `[metadata]` table. The accepted, unmanaged, and source fields
are additive and do not change `scbake_version`; an older binary ignores them
and may drop them on save. It reports accepted edits as drift, recreates and
re-records a missing detached path, writes an existing detached file to a
`.scbake-new` artifact instead of re-managing it, and loses recorded source
provenance so a later update can resolve a different template. The
`scbake_version` allowlist rejects unsupported version strings but is not full
forward-schema validation and does not preserve unknown additive fields that
leave the version unchanged.

**Why this matters**:
- ✅ Consistency: `scbake apply` re-reads manifest
- ✅ Idempotency: Applying same templates twice is safe
- ✅ Audit trail: Git history shows what was applied, when
- ✅ Team coordination: Everyone uses same manifest

### 3. Template Resolution Chain

Template files resolve at execution time through a 3-tier fallback chain:

```
local override (--template-dir / $SCBAKE_TEMPLATE_DIR, trusted local input)
  → configured registry cache (~/.cache/scbake/templates/, pin-verified only)
  → embedded default (compiled into the binary)
```

- **Local override:** resolved first; permission errors propagate; local
  overrides are trusted local input and are not pin-verified or warning-checked.
- **Registry cache:** only registries configured in `registries.json`
  participate, in configured order (legacy cache order files are ignored). A
  cached template is eligible only when the trusted per-template SHA-256 pin
  from `registries.json` matches both the sibling manifest hash and a freshly
  computed tree hash, and the manifest name/configured version/download-source
  key match; unpinned, forged, stale, empty, or unmanifested caches are skipped
  and fall through to the embedded default.
- **Embedded default:** final fallback compiled into the binary.

**Provenance:** core records every contributing source tier as a sorted,
deduplicated `;`-separated composite of `builtin@<build version>`,
`override:<canonical-path hash>`, and
`registry:<name>@<version>#<cache-identity>` (empty version for unversioned
registries; cache identity hashes verified tree hash + download source key).
**Cache lifecycle:** `template registry add`/`pull`/`pin`/`digest` and
`template registry remove` manage the config and cache; pull extracts into
staging without execution, hashes, and verifies against the pin before
promotion; mismatch leaves existing cache/manifest/pin untouched; first-pin
persistence rechecks under the config lock. Removal stages `.evict-*` then
deletes; a failed cleanup leaves inert residue reclaimed by a later sweep
(legacy `.evict-<digits>` residue is never auto-reclaimed). A malformed config
fails template-using commands unless `--ignore-registry-config`; commands that
never read templates do not consult it. See the user guide
[README.md](../README.md#template-registry-manage-remote-registries) for
command details and dry-run previews.

**Trust, warnings, and limitations:** templates are arbitrary output by design.
The trusted pin lives outside the cache in `registries.json`; the cache-local
manifest cannot authorize content by itself. A pinned registry override that
changes a build-sensitive template emits an advisory stderr warning naming the
registry, template, and output. scbake does **not** enforce HTTPS/redirect/TLS
policy (URL scheme is not validated; HTTP is accepted; default Go redirect
policy applies), does not verify local overrides, and does not provide archive
signatures/PKI/revocation. Registry archive extraction enforces per-entry limits but tar
truncation can succeed silently with no aggregate cap. See
[TEMPLATE_TRUST.md](TEMPLATE_TRUST.md) for template/registry trust details and
accepted residual risk.

### 4. Optimistic Locking (Fallback)

scbake still detects concurrent manifest modifications via the file state
recorded at load time, as a fallback for non-scbake writers and older scbake
versions:

```go
// internal/manifest/io.go
type manifestFingerprint struct {
    modTime time.Time
    absent  bool // true when no manifest existed at Load
}

var manifestStates = make(map[string]manifestFingerprint)

func Load(...) {
    // Existing manifest: record its mtime.
    manifestStates[manifestPath] = manifestFingerprint{modTime: info.ModTime()}
    // Absent manifest: record the absence so a later creation is a conflict.
    manifestStates[manifestPath] = manifestFingerprint{absent: true}
}

func Save(...) {
    // Before saving, reject a file that changed since Load.
    state := manifestStates[manifestPath]
    current, err := os.Stat(manifestPath)
    if err == nil && (state.absent || !current.ModTime().Equal(state.modTime)) {
        return errors.New("manifest conflict: file was modified by another process")
    }

    // ...write and sync the temp file, capture its mtime before rename, then:
    // rename(tempPath, manifestPath)
    manifestStates[manifestPath] = manifestFingerprint{modTime: tempModTime}
}
```

The absent-at-load sentinel catches an external create between `Load` and
`Save`. After a successful rename, the fingerprint is refreshed from the mtime
captured on the fully written temp file, so a second in-process `Save` does not
falsely conflict and a concurrent writer's final-path mtime is never adopted.

**Why**: This check runs after task execution and catches TOCTOU
(Time-Of-Check-Time-Of-Use) changes from external editors or writers. It is no
longer the primary scbake-vs-scbake guard; the per-root lock serializes mutating
scbake processes before the manifest is loaded.

**Limitations:** the fallback is
in-process only and process-global: `manifestStates` is an unbounded map in
long-lived library use, it records only mtime/absence, missing-file checks
return nil (deletion is not detected as a conflict), and same-mtime/content-
preserving writes are undetected. `Save` also writes a `0600` temp file and
renames it over the manifest, replacing existing mode/owner/ACL/xattrs and
replacing an in-root symlink manifest rather than following it. These are
documented limitations, not concurrency or metadata-preservation guarantees.

### 5. Updating Generated Projects

`scbake update` replays the selection recorded in the manifest instead of CLI
flags. Only managed-file writers (`CreateTemplateTask`, `LicenseTask`) are
replayed; environment commands and untracked writers (`AppendFileTask`,
`InsertXMLTask`) never re-run. The provenance guard compares each selected
language pack/template's current resolved source (including mixed-tier
composites) with the recorded `source`; a mismatch fails before any write unless
`--reset-template-source` accepts and re-records the new source. Legacy entries
without `source` are allowed and backfilled.

Every managed write stores pristine rendered bytes under `.scbake-base/<path>`
(`.gitignore`/`.gitattributes` components renamed `*.scbake-shadow`; root
`.gitignore` must keep the `.scbake/` ignore and `!.scbake-base/` re-include
block last and staged from the manifest root). When both template and working
file changed, `update` runs a conservative line-oriented three-way merge against
that base; non-overlapping edits merge, and overlaps or missing/invalid bases
fall back to a `<file>.scbake-new` artifact. `LicenseTask` skips rendering a
clean `LICENSE` and repairs its base from recorded bytes; a missing/modified
LICENSE renders from the embedded SPDX snapshot with the current year, and an
unknown license ID fails closed. Changing license terms requires
`apply --with compliance` or removing `LICENSE` before `update`.

`managed_files` hashes are EOL-insensitive for NUL-free content and byte-exact
for NUL-bearing content; base validation accepts normalized or raw matching
hashes. `update` always persists the manifest via temp+rename even when no
managed file changes. A
non-LICENSE merge no-op does not backfill a missing base; a clean `LICENSE` is
base-repaired on any strategy and a clean-tree `overwrite` repair re-records
missing non-LICENSE bases. `.scbake/base/` is legacy and not read; migration is manual, and
plain Git checkout filters/LFS/working-tree-encoding remain unverified. See
[README.md](../README.md#committed-merge-base-and-migration) for migration
commands; a merged file still remains drift on the next `apply`.

### 6. Drift Detection

`scbake drift` is the read-only projection of the same `managed_files` ledger
that `update` writes. For every recorded key it hashes the working-tree file with
the EOL-insensitive contract and classifies it `modified` (normalized hash
differs), `missing` (absent), or clean. EOL-only changes to NUL-free content are
therefore not drift.

If a key has an `[accepted_files]` entry, the working-tree comparison uses that
accepted hash (`scbake accept`) and the finding is printed with `accepted`
instead of `recorded`. The pristine `[managed_files]` hash is still what the
committed base is validated against, so accepting an edit cannot hide a
`base-invalid` result. Detached paths (`unmanaged_files`) are not in
`managed_files`, so drift ignores them entirely.

For every current, non-legacy-resolved key it also reads the committed base under
`.scbake-base` with the shared shadow-path mapping and compares it to the ledger
with the same predicate `update` uses. An absent base is `base-missing`; a hash
mismatch is `base-invalid`, blocking on exit. Missing bases are advisory by
default and become blocking under `--require-base`, which cannot be combined with
`--repair`. A base read error other than `ENOENT` (for example a permission
error, directory, or symlink rejected by the containment check) is returned as
an error so detection fails closed instead of misreporting an I/O problem as
drift. Flat pre-scoping keys resolved through a project path are skipped because
no version wrote a base for them. Findings are sorted by `(path, kind)` so two
findings on one path are deterministic.

It opens no transaction, takes no project lock, renders no template, and never
touches the network, so it is safe as a CI gate; it exits non-zero when any
blocking finding remains. `--repair` delegates to `core.RunUpdate`, so detection
and repair share one reconciliation implementation (`internal/drift`). Detection
does not backfill a missing base. A non-LICENSE merge no-op update does not
backfill a missing base either; a clean `LICENSE` is base-repaired on any
update/repair strategy, and a clean-tree `overwrite` repair re-records missing
non-LICENSE bases. See
[README.md](../README.md#drift-detect-and-repair-changes-to-managed-files) for
command details.

`update` and `drift --repair` derive their plan from `[[projects]]`/`[[templates]]`,
then filter managed writers whose root-relative output path is listed in
`unmanaged_files` before execution, so `--dry-run` does not list a task the real
run skips. `apply` performs the same filter unless the global `--force` flag is
set; a forced canonical write re-manages the path and clears its unmanaged entry.

Detection is deliberately conservative: a locally edited file is drift even
when `update`'s default `merge` strategy is a no-op that preserves the edit.
A `merge`-style repair therefore leaves the file reported as drift (use
`overwrite` to force restoration), which is why `drift` after `--repair` may
still exit non-zero by design. Staying lock-free means a concurrent `update` can
momentarily expose a partially written base, which detection may report as a
transient `base-invalid` rather than waiting for or acquiring the lock.

---

## File Structure

Current package/command inventory:

```
scbake/
├── main.go
├── cmd/                       # CLI: new, apply, update, drift, accept, unmanage,
│                              #   recover, list, template, help/completion,
│                              #   root, signal, usage, template-dir
├── internal/
│   ├── core/                  # planning, executor, lifecycle, compatibility,
│   │                          #   provenance, managed reconciliation
│   ├── drift/                 # read-only drift detection + repair helpers
│   ├── filesystem/transaction/# journal, commit marker, rollback, recovery, lock
│   ├── manifest/              # schema allowlist, load/save, conflict fallback
│   ├── merge/                 # conservative line-oriented three-way merge
│   ├── preflight/             # binary/Git/template preflight checks
│   ├── proc/                  # PID/start-token liveness per platform
│   ├── provenance/            # canonical source descriptor grammar
│   ├── schema/                # schema.json parse + metadata validation
│   ├── templateregistry/      # registry config, pull, cache resolution, eviction
│   ├── testutil/              # shared test helpers
│   ├── types/                 # Task/Handler/TaskContext, Manifest, priority
│   ├── ui/                    # CLI output
│   ├── util/                  # sanitization, filelock, fileutil/path/archive
│   └── version/               # build/version metadata
├── pkg/
│   ├── lang/                  # built-in language packs: go, spring, svelte
│   ├── templates/             # 10 tooling templates (ci_github, community,
│   │                          #   compliance, devcontainer, editorconfig, git,
│   │                          #   go_linter, makefile, maven_linter, svelte_linter)
│   └── tasks/                 # CreateTemplateTask, AppendFileTask,
│                              #   ExecCommandTask, CreateDirTask, InsertXMLTask,
│                              #   ScaffoldTask (+ base_tree/template_util)
├── tests/                     # integration suite (Linux/macOS CI; excluded on Windows)
├── testdata/                  # compatibility fixtures
└── docs/                      # user/contributor documentation
```

See [README.md](../README.md) for the command surface and documentation map.

---

## Adding a New Language Pack

To add a new language (e.g., Rust):

### 1. Create Package

```bash
mkdir -p pkg/lang/rust
touch pkg/lang/rust/rust.go
```

### 2. Implement Handler

```go
package rust

import (
    "scbake/internal/types"
    "scbake/pkg/tasks"
)

type Handler struct{}

func (h *Handler) GetTasks(_ string, _ string, _ string, _ map[string]string) ([]types.Task, error) {
    // Create priority sequence
    seq, _ := types.NewPrioritySequence(types.PrioLangSetup, types.MaxLangSetup)
    var plan []types.Task

    // Add tasks
    p, _ := seq.Next()
    plan = append(plan, &tasks.ExecCommandTask{
        Cmd: "cargo",
        Args: []string{"init"},
        TaskPrio: int(p),
        RunInTarget: true,
        Desc: "Initialize Cargo project",
    })

    return plan, nil
}
```

### 3. Register Handler

In `pkg/lang/registry.go`:

```go
import "scbake/pkg/lang/rust"

func init() {
    Register("rust", &rust.Handler{})
}
```

### 4. Test

```bash
go build -o scbake main.go
./scbake new test-proj --lang rust
```

See `docs/EXTENDING.md` for a complete guide.

---

## Adding a New Template

Similar to languages, but use `pkg/templates/` and `PrioLinter`, `PrioBuildSystem`, etc.

Example: Add a Python linter template

```bash
mkdir -p pkg/templates/python_linter
```

Implement handler and register in `pkg/templates/registry.go`.

---

## Testing Guide

### Unit Tests

```bash
go test ./internal/types
go test ./pkg/lang/go
go test ./pkg/templates/makefile
```

### Integration Tests

```bash
go test ./tests  # Full end-to-end workflows
```

### Race Detection

```bash
go test ./... -race  # Check for race conditions
```

### Benchmarks

```bash
go test ./pkg/tasks -bench=.
```

### Code Quality

```bash
go fmt ./...           # Format code
golangci-lint run ./...# Lint
go vet ./...          # Vet checks
```

---

## Performance Considerations

### Handler Discovery (O(1))
- Handlers stored in map, lookup is constant time
- No filesystem scanning needed

### Task Execution (O(n))
- Tasks execute in sequence (single-threaded)
- No parallelization (rollback requires ordering)

### Transaction System (O(n))
- Rollback is linear in number of created files
- Backups are stored efficiently (copy on write could optimize future)

### Memory Usage
- ~500KB for 50 handlers
- Depends on task plan size (typically <100 tasks per project)

---

### Input Size Limits

Scbake enforces fixed compile-time input caps with no configuration surface:
`fileutil.MaxInputBytes = 64 MiB` per input (manifest, drift/base reads, XML
insertion, merge inputs, managed-file reconciliation), `merge.MaxMergeLines =
1,000,000` lines per input, and `merge.MaxCells = 4,000,000` for the LCS table
guard. Over-cap reads fail closed with quoted path/limit/observed-size errors;
managed-file strategies and the compliance `LICENSE` exception are described in
the user guide. Caps bound input size, not peak/total allocation, and adjacent
readers (`sameFileContent` canonical/artifact/dry-run comparisons, `--force`,
`planAccept`, compliance `.gitignore`/template overrides, and other
`SafeReadFile` callers) remain unbounded.

The exact limits, strategy matrix, and memory-envelope caveats are documented
in [README.md](../README.md#input-size-limits).

## Security Model

### What scbake does
✅ Validates paths to prevent directory traversal
✅ Bounds ancestor manifest discovery to the nearest Git root; marker-less ancestors require `--allow-ancestor-search` (not a security boundary against planting both manifest and `.git`)
✅ Uses transaction tracking and rollback to recover from handled failures (declared paths only; process-crash ordering, not power-loss durability)
✅ Detects concurrent modification attempts with a per-root advisory lock and an in-process mtime/absence manifest fallback
✅ Backs up files before overwrite
✅ Validates XML structure before insertion
✅ Verifies registry content against a trusted per-template SHA-256 pin stored in registry config before caching and on every resolution
✅ Verifies manifest template name, configuration version, download source, and freshly computed tree hash, rejecting forged cache content
✅ Warns when a pinned registry override changes a build-file template relative to the embedded default (advisory only)

### What scbake doesn't do
❌ Sandbox handlers or external commands
❌ Protect against a principal that can plant both `scbake.toml` and `.git` in an ancestor directory, or a same-UID/same-user writer
❌ Enforce HTTPS/TLS/redirect policy for registry URLs
❌ Authenticate or sign remote registry archives with a PKI/key-management scheme; the pin itself must be obtained through a trusted out-of-band channel
❌ Protect a pin from an actor or process with the same user's write access to `registries.json`, the CLI environment, or the scbake binary
❌ Validate the semantics of generated build files (templates are arbitrary output by design)
❌ Provide a durable audit/execution record
❌ Prevent fork bombs or enforce per-task resource limits
❌ Guarantee rollback of arbitrary external effects or archive bounds: zip tracking validates entry names/paths only, external `unzip` may create symlinks/special entries, tar extraction can truncate silently, and undeclared writes/network effects are untracked

**Trust model**: Handlers are trusted code. They run with the user's UID.
Registry content is trusted only after matching an out-of-band SHA-256 pin stored
in `registries.json`; cache content and its sibling manifest are never trusted on
their own. Build-file overrides from pinned registries warn but are not blocked.
See [TEMPLATE_TRUST.md](TEMPLATE_TRUST.md) for template/registry trust details
and accepted residual risk.

---

## Current Scope and Deferred Work

This document describes current architecture and scope; it does not promise
roadmap dates or future releases. Monorepo support, layered handlers, and the
existing task system are current behavior; runtime/subprocess plugins, hosted
marketplaces, durable audit/evidence stores, dependency solvers, migration or
`doctor` tooling are out of scope or deferred (see [docs/SCOPE.md](SCOPE.md)).

Known limitations remain in durability/fsync ordering, restore/external-edit
policy, manifest validation/conflict/metadata/update-base policy, archive and
external-`unzip` handling, registry HTTPS/redirect/environment/stderr/Git
isolation, bootstrap/signal/recovery/residue/lock-race lifecycle, platform
parity, API/deprecation commitments, and release supply-chain hardening.

---

## Contributing

1. Read this document
2. Read `CONTRIBUTING.md`
3. Follow code style: `go fmt`, `golangci-lint`
4. Add tests for new code
5. Ensure all tests pass: `go test ./...`
6. Create PR with clear description

---

## Questions?

- **How do I add a template?** See `docs/EXTENDING.md`
- **How do transactions work?** See `internal/filesystem/transaction/`
- **How is manifest versioning handled?** See `internal/manifest/io.go`
- **How are priorities resolved?** See `internal/types/priority.go`
