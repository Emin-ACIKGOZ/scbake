# Scaffold Bake: The Transactional Project Scaffolder

`scbake` is a single-binary CLI tool that simplifies project setup and maintenance by applying layered infrastructure templates and language packs with rollback on handled failures. It uses a **manifest file (`scbake.toml`)** as the source of truth for configuration, ensuring consistent configuration across projects. The scbake binary is self-contained; language packs may invoke the external toolchains listed below.


## Core Philosophy: Layering, Safety, and Extensibility

`scbake` provides a safe, composable, and customizable way to manage project infrastructure.

```mermaid
graph LR
    subgraph Input
    M[scbake.toml]
    F[Flags --lang, --with]
    end

    subgraph Core Engine
    P[Planner]
    E[Executor]
    TX[Transaction Manager]
    end

    subgraph Output
    FS[Rollback-Managed Changes]
    end

    M --> P
    F --> P
    P --> E
    E <--> TX
    E --> FS
```

- **Layered Composition**
  Projects are built by applying independent **layers** (language packs and tooling templates). You can **mix and match** templates to achieve the desired setup.

- **Highly Configurable & Extensible**
  Designed for flexibility. If a language pack is missing, simply **add it**. If a template doesn't fit, you can **modify or replace it**. The handler interface simplifies extension.

- **Built-in Rollback Safety**
  File and directory writes performed by scbake's file tasks are managed by a
  transaction manager: created regular files are removed only on raw content-hash
  match, created directories deepest-first only when empty, and overwritten files
  are restored from on-disk backups. External commands are opaque, so handlers
  declare paths a command may create or modify; tracking an existing directory
  does not snapshot its contents. Rollback covers declared project files,
  declared manifests, and declared zip entry destination paths, not build state,
  pre-existing dependency trees such as `node_modules`, `.git` internals,
  non-zip extraction, or writes outside declared paths. SIGINT/SIGTERM cancel
  running tasks and run the normal rollback path, exiting 130/143; a signal that
  arrives after commit still exits 130/143 even though state is committed.
  SIGKILL and abrupt termination bypass deferred cleanup, but the next mutating
  or consistency
  command reports the interrupted transaction and `scbake recover` rolls it back
  from the on-disk journal. This is process-crash ordering only, not a
  power-loss durability guarantee: backup bytes and transaction/journal/commit
  marker/manifest directory entries are not fsynced. Rollback restore overwrites the current
  file without a current-byte/hash re-check, so external edits made during the
  run are clobbered.

- **Prioritized Execution**
  Tasks run in a defined order using **Priority Bands** (e.g., directory creation → language setup → universal config) to ensure dependencies are met.

- **Governance File Templates**
  Generates common governance files: a license, code owners, security policy,
  and community documents.

- **Custom Template Overrides (BYOT)**
  Override any embedded `.tpl` file with your own version by passing `--template-dir` or setting the `SCBAKE_TEMPLATE_DIR` environment variable. Files in the override directory shadow the compiled-in defaults, enabling team-specific customizations without recompiling. The override directory is resolved and must exist before `new`, `apply`, `update`, or `drift --repair` starts, so a stale `SCBAKE_TEMPLATE_DIR` fails those commands instead of silently falling back to the built-in templates. Manifest entries pin that override's source hash so a later update without the same `--template-dir` refuses instead of reverting to a built-in template. The hash uses the canonical override path relative to the manifest root when both share a volume (falling back to the canonical absolute path across volumes), so clones and hosts with the same layout share one identity; path casing is preserved.

- **Private Template Registries**
  Define named remote registries to host and distribute team templates with
  `scbake template registry add` and `scbake template pull`. Resolution checks
  **local overrides → configured registry cache → embedded defaults**; only
  registries listed in `registries.json` participate, and registries can override
  files of built-in templates/language packs but cannot add names. Every registry
  override requires an out-of-band SHA-256 tree digest pin stored in
  `registries.json`; downloads and resolutions verify the pin, template name,
  configured version, source URL, and freshly hashed cache tree. A pull pin
  mismatch rejects the pull; resolution skips mismatched or stale caches and
  falls through to the next source rather than rendering unverified cache
  content. Pinned build-file overrides emit an advisory stderr warning. scbake does **not** enforce
  HTTPS/redirect/TLS policy (HTTP is accepted; default Go redirect policy
  applies). The pin
  store, not cache metadata, is the trust root. See
  [docs/TEMPLATE_TRUST.md](docs/TEMPLATE_TRUST.md) for the trust model and
  accepted residual risk.

- **Template Schema & Input Validation**
  Every template can declare its expected inputs in a `schema.json` embedded alongside its templates. Before a single task executes, scbake validates the manifest metadata and `--set` flags against all selected templates' schemas, catching missing required variables early.

- **Explicit & Non-Interactive**
  No hidden prompts. Output is deterministic for fixed inputs and a fixed clock,
  except where a task fetches external content: `npm create vite@latest`,
  `go mod tidy`, and `start.spring.io` inherit upstream-version and network
  behavior. The `compliance` license text is rendered from the embedded SPDX
  snapshot, so only its copyright year follows the local clock.



## Installation

### Quick Install (macOS, Linux, and Windows via WSL/Git Bash)

Install from a **pinned release tag**. Unlike a branch URL, a release tag is
immutable, and the installer is attached to the release alongside its checksum.

`install.sh` is published as a release asset starting with the first release
that includes this installer change; older tags predate it and do not have the
asset (their `install.sh` URL 404s). Use the **latest** tag from
<https://github.com/Emin-ACIKGOZ/scbake/releases/latest>:

```bash
( set -e
# Set TAG to a release that ships install.sh. Use the latest release tag
# (see https://github.com/Emin-ACIKGOZ/scbake/releases/latest) — older tags
# do not contain the installer asset.
TAG=<tag>
BASE="https://github.com/Emin-ACIKGOZ/scbake/releases/download/${TAG}"

# Download the installer and verify it against the release checksums
# (on macOS, use: shasum -a 256 -c -)
curl -fsSL -o install.sh "${BASE}/install.sh"
curl -fsSL -o SHA256SUMS "${BASE}/SHA256SUMS"
grep 'install.sh$' SHA256SUMS | sha256sum -c -

# Run the installer, pinned to the same tag
bash install.sh "${TAG}"
)
```

The installer detects your OS/architecture and installs that release's binary to
your PATH. It downloads the release's `SHA256SUMS` and verifies the binary
against it, aborting if the checksums file is missing or the hash does not match.

> **Do not** pipe a branch URL such as
> `https://raw.githubusercontent.com/Emin-ACIKGOZ/scbake/master/install.sh`
> into `bash`: `master` is mutable, so the script can change between review and
> execution. Download a pinned release (and verify it) instead.

**See [INSTALLING.md](docs/INSTALLING.md)** for detailed instructions, troubleshooting, alternative installation methods, and the tested-vs-unverified platform matrix:
- Go Install
- Manual download from GitHub Releases
- Build from source

### Build from Source

To compile the binary yourself, ensure you have **Go 1.26.12+** installed:

#### 1. Clone the repository:
```bash
git clone https://github.com/Emin-ACIKGOZ/scbake.git
cd scbake
```

#### 2. Build the project:
```bash
go build -o scbake main.go
```

#### 3. Move the binary to your path (optional):
```bash
mv scbake /usr/local/bin/
```

## Commands & Usage

### Manifest schema version and error behavior

`scbake.toml` is a schema-versioned manifest; `scbake_version` is the manifest
schema version, not the CLI release version. A missing or empty value defaults
to `v0.3.0`. This release accepts only `v0.0.1`, `v0.1.0`, `v0.2.0`, and
`v0.3.0`, each also without the optional single leading lowercase `v` (for
example `0.3.0`); the raw spelling in the file is preserved. Every other value
fails closed before planning or any persistent manifest, project-file, or temp
mutation:

- a newer core version (`v0.3.1`, `v0.4.0`, `v1.0.0`, `v99.0.0`, or
  `v0.4.0-rc.1`) reports that it was created by a newer scbake and tells you to
  upgrade;
- a supported-shape but unlisted older version (`v0.0.0`, `v0.2.1`) reports
  that it is not supported by this scbake;
- malformed values (`v0.3`, `v0.3.0-alpha.1`, leading zeros, uppercase `V`,
  whitespace, or control/format characters) report `invalid scbake_version`
  and the expected `MAJOR.MINOR.PATCH` shape.

Because scbake is pre-1.0, a manifest schema bump must update this allowlist
alongside `DefaultSbakeVersion`, the tests, and the docs. The gate validates
the version string only; additive fields that do not change `scbake_version`
still follow the downgrade warning under `unmanage`. There is no `doctor`
command and no automatic migration. Manifest
`Save` writes a `0600` temp file and renames it over `scbake.toml`, so an
existing manifest's mode/owner/ACL/xattrs are replaced and an in-root symlink
manifest is replaced rather than followed.

A TOML decode failure (syntax, value type, duplicate key, or invalid UTF-8)
reports bounded, sanitized parser detail plus a single-line recovery step: fix
the TOML, restore it from version control or an external backup, or move it
aside (this discards recorded state) and regenerate with `scbake apply` (or
`scbake new` for a new directory). Scbake keeps no durable backup; if a run was
interrupted, try `scbake recover`. Read, permission, missing-file, containment,
and non-regular-file errors keep their accurate cause and are not labeled as
corrupt TOML. A fresh-target `scbake new` creates an isolated project and does
not load a corrupt manifest in the parent directory.

Mutating commands generally acquire the documented root lock before loading the
manifest, so a busy lock keeps exit `75` precedence over manifest errors; a
rejected load releases the lock without persistent `.scbake` residue or
manifest changes. Exceptions: `new` preflights Git, creates the directory and
empty manifest, then locks; `apply --with git` runs its read-only Git preflight
before locking; and `recover` returns without locking when no transaction state
exists. `apply`, `update`, and `new` do not print usage for
runtime/domain errors (including schema, corrupt-manifest, and busy errors).
Their genuine CLI usage errors still print usage on stderr and exit `1`:
unknown flags, wrong argument counts, invalid `--conflict-strategy`, and
malformed `--set key=value` syntax. `accept`, `drift`, and `unmanage` keep
their existing silence for runtime and flag/argument errors; `recover`,
`template`, and `help` topics keep their baseline usage behavior. `--help`
and `-h` still exit `0` with help on stdout.

### `new`: Create a New Project

Creates a new directory, bootstraps the `scbake.toml` manifest, and applies language packs and templates.

**Note:** Git initialization can be added via the `--with git` template. When the template will run, Git must be installed and able to resolve both the author and committer identity (`user.name`/`user.email`, or **both** the `GIT_AUTHOR_*` and `GIT_COMMITTER_*` environment pairs; either pair alone is not enough). When the template will run, a missing identity fails before anything is written, including in a dry run. The template is skipped with a notice when the target already contains `.git` (even a broken or dangling entry), when a `.git` entry exists in the target's nearest existing ancestor chain (the filesystem boundary root discovery uses), or when Git reports it inside a work tree; a skipped target needs no identity and exits 0. The ancestor check still applies when Git refuses to inspect the repository, for example with `GIT_CEILING_DIRECTORIES`, an empty or corrupt `.git`, or dubious ownership. `GIT_DIR` alone can make an unrelated target look like a work tree and cause a skip, but `GIT_DIR` together with `GIT_WORK_TREE` naming another repository is not detected: the target is not skipped and the template's Git commands commit into that other repository. Unset `GIT_DIR` and `GIT_WORK_TREE` (or run without them) whenever you use `--with git`. A bare repository has no `.git` entry and is not detected. At detectable boundaries, `scbake` does not create a nested repository.

```bash
scbake new <project-name> [--lang <lang>] [--with <template...>] [--license <spdx>] [--copyright-holder <name>] [--template-dir <dir>] [--conflict-strategy <strategy>]
```

| Flag                 | Description                                      | Example                     |
| :------------------- | :----------------------------------------------- | :-------------------------- |
| `--lang`             | Primary language pack (`go`, `svelte`, `spring`) | `--lang go`                 |
| `--with`             | Comma-separated tooling templates                | `--with makefile,ci_github` |
| `--license`          | SPDX License ID (required for `compliance`; embedded, works offline) | `--license MIT`             |
| `--copyright-holder` | Copyright holder name (required for `compliance`) | `--copyright-holder "Acme Corp"` |
| `--template-dir`     | Directory with custom template overrides         | `--template-dir ./my-tpls`  |
| `--set`              | Set template variable (`key=value`, can be repeated) | `--lang go --set module_path=github.com/acme/app` |
| `--conflict-strategy`| How to resolve file drift: `merge`, `fail`, `overwrite`, `artifact`, `keep-local` | `--conflict-strategy overwrite` |

**Example:**

```bash
scbake new my-backend --lang go --with makefile,ci_github
```


### `apply`: Apply Templates to an Existing Project

Applies new language packs or tooling templates to an existing path. Because `scbake` uses its own transaction logic, it does **not** require a clean Git tree to start; rollback and opaque-command caveats still apply. `apply`, `update`, and `drift --repair` require an existing project root and fail instead of creating a missing target directory; use `new` to bootstrap a new project.

Before any task runs, `apply` checks language-specific tooling templates against the target project's known languages: an explicit `--lang`, manifest projects at or below the target path, or the deepest enclosing manifest project when a nested target has no project of its own (including a root project at `.`). An incompatible selection fails before commands such as `npm install` run. Pass `--force` to print a warning and continue anyway. Templates without language restrictions, handlers that declare neither supported-language metadata nor a compatibility predicate, and targets with no known language are treated as compatible; a monorepo root with mixed languages allows a template when at least one target language is supported. A handler's compatibility predicate takes precedence over its metadata. `update` reconciles recorded templates without re-running this compatibility preflight, so a template applied with `--force` remains updatable.

```bash
scbake apply [--lang <lang>] [--with <template...>] [--template-dir <dir>] [--conflict-strategy <strategy>] [<path>]
```

| Argument | Description      | Default |
| :------- | :--------------- | :------ |
| `<path>` | Target directory | `.`     |

**Example:**

```bash
scbake apply --with maven_linter
```


### `update`: Update a Generated Project

Re-applies the managed template file writes recorded in `scbake.toml`, bringing a
generated project up to date **without clobbering local edits**. It does not
replay side-effecting commands or tasks whose writes are not tracked in the
`managed_files` ledger, such as file appends or XML insertions. Recorded managed
writers, including the compliance LICENSE generator, are replayed. A LICENSE
that already matches its recorded hash is left untouched, so a clean update
needs no network and does not re-stamp the copyright year. When LICENSE is
missing or modified, the text is rendered from the embedded SPDX snapshot; no
network access is needed. An unknown license ID is the fail-closed case, and
`update` then leaves the managed files untouched. To change license terms, run
`apply --with compliance` (or delete LICENSE before `update`).

```bash
scbake update [--template-dir <dir>] [--conflict-strategy <strategy>] [--reset-template-source] [<path>]
```

| Argument | Description      | Default |
| :------- | :--------------- | :------ |
| `<path>` | Target directory | `.`     |

Unlike `apply`, `update` reads *what was applied* from the manifest and runs no
side-effecting commands (no `go mod init`, `npm install`, …), so it is safe to
run repeatedly:

- **Idempotent in managed content, but not write-free.** With no template
  change and no drift, `update` rewrites no managed template files; it still
  persists `scbake.toml` via temp+rename (and refreshes recorded source
  metadata) on every run. That manifest write is current behavior and a
  limitation, not a no-write promise.
- **Three-way merge.** A pristine copy of each managed file is kept under
  `.scbake-base/`; when both the template and your file changed, `update` merges
  non-overlapping edits. Overlapping edits are written to a `<file>.scbake-new`
  artifact instead of being applied.
- **Policy.** `--conflict-strategy` accepts `merge` (default), `fail`,
  `overwrite`, `artifact`, and `keep-local`.
- **Provenance guard.** Entries for tooling templates and language packs with
  overridable template files record a `source`:
  `builtin@<version>`, `override:<hash>`, or
  `registry:<name>@<version>#<cache-identity>`. Language packs with no
  overridable files (for example Svelte and Spring) omit `source`, and legacy
  entries without one remain valid. Multiple contributing tiers for one entry
  (for example an override file plus a registry-supplied sibling file) are
  recorded as a sorted `;`-separated composite, so no lower tier can switch
  silently behind an unchanged override. Registry names/versions outside the
  safe token set are percent-encoded; registry names and versions accepted by
  `template registry add`/`pull` therefore round-trip through the manifest.
  Before planning, `update` resolves each selected language pack and template
  through the current override/registry/builtin chain and refuses when that
  source differs from the recorded one. This prevents an override from silently
  reverting to built-in, a registry version/name/content/URL change from
  switching template files, or a mixed-tier lower source from changing unnoticed.
  Supply the original `--template-dir` or registry configuration to match the
  source (edits inside that same override directory still apply normally), or
  pass `--reset-template-source` to accept and re-record the new source. A
  legacy entry with no recorded `source` is allowed and backfilled on the next
  mutating run. `drift --repair` shares the same guard and reset flag. The
  override hash is relative to the manifest root when possible for portability,
  with case-sensitive path comparison and an absolute-path fallback across
  volumes.

**Exit contract:**

`update` exits 0 when it completes, including when blocking drift remains because
`--conflict-strategy merge` preserved local edits. Exit 0 therefore means “the
command ran”, not “the tree is clean”.

| Outcome | Exit |
| :------ | :--- |
| No changes needed, or the tree is clean after the update | 0 |
| Completed with residual drift (for example, merge preserved local edits) | 0 |
| Load, plan, write, or commit failure | non-zero |

Run `scbake drift` as the gate: it exits 1 while blocking drift remains. For an
intentional local edit, record a new baseline with
[`scbake accept`](#accept-rebaseline-a-managed-file); then `drift` is clean
without discarding the edit.

**Example:**

```bash
cd my-backend
scbake update
scbake drift   # the authoritative clean/dirty gate
```

`scbake.toml` may also record additive fields. Each `[[templates]]` entry and
language-pack `[[projects]]` entry stores its `source` provenance;
`[accepted_files]` stores a user-accepted working-tree baseline per managed key,
while `[managed_files]` keeps the pristine template hash; `unmanaged_files`
lists paths detached from scbake. `update` and `drift --repair` never re-manage a detached path, and an
accepted file is a no-op only while both its working bytes and the template
render are unchanged; an `update --force` or `--conflict-strategy overwrite`
still rewrites it and clears the acceptance. Use the `accept` and `unmanage`
commands rather than editing these fields by hand.

#### Committed merge base and migration

`.scbake-base/` is committed with the project, so a fresh clone has the common
ancestor that `update` needs. The root `.gitignore` keeps private state ignored
and re-includes the committed base:

```gitignore
.scbake/
!.scbake-base/
!.scbake-base/**
!.gitignore
```

Keep this block at the end of `.gitignore`: a later pattern such as `*`
overrides the re-includes and can hide the base. Scbake appends missing lines but
does not move an existing block, so check the order after editing `.gitignore`.

Run `git add .` from the manifest root, not a subdirectory, so new base files
are staged. Inside `.scbake-base`, a managed `.gitignore` or `.gitattributes` is
stored as `.gitignore.scbake-shadow` or `.gitattributes.scbake-shadow` so Git
does not apply those rules to the base tree itself. Those two suffixed names are
reserved.

The base stores pristine rendered bytes, so it can duplicate ignored build
outputs and any secret a template rendered. It also adds repository churn
whenever generated content changes; review the committed tree before publishing.

`managed_files` hashes are EOL-insensitive for NUL-free content: every run of CR
bytes immediately before LF is folded to one LF before hashing, so CRLF and LF
hash the same. This also means NUL-free binary content containing CRLF is
treated as text for hashing, and EOL-only edits are not drift. NUL-bearing
content is hashed byte-exact. A legacy file recorded while rendered as CRLF can
report one-time drift after upgrading. Base validation accepts a base whose
normalized or raw hash matches the ledger, but a legacy CRLF ledger hash does not
survive Git normalizing the migrated base to LF. Refresh the ledger with a clean
`scbake update` (or otherwise re-record the normalized hash) before committing
the migrated base, or keep the base byte-exact with `-text`.

**Breaking change.** This release no longer reads the old `.scbake/base/` path.
Migrate once by copying the base, renaming the two Git-special files, and
committing the result:

```sh
mkdir -p .scbake-base
cp -a .scbake/base/. .scbake-base/
find .scbake-base -type f -name .gitignore \
  -exec sh -c 'mv -n "$1" "$1.scbake-shadow"' _ {} \;
find .scbake-base -type f -name .gitattributes \
  -exec sh -c 'mv -n "$1" "$1.scbake-shadow"' _ {} \;
# Ensure the ignore block above is present at the end of .gitignore.
git rm -r --cached .scbake/base 2>/dev/null || true
git add .gitignore .scbake-base
git commit -m 'chore: migrate scbake merge base to .scbake-base'
rm -rf .scbake/base
```

If the legacy ledger holds raw CRLF hashes and Git normalizes the migrated base
to LF, those hashes no longer match: run a clean `scbake update` to refresh the
ledger before committing, or keep the base byte-exact with `-text`.

`git mv .scbake/base .scbake-base` alone is insufficient: the copied
`.gitignore` and `.gitattributes` would keep names Git applies to the base tree.
A missing or invalid base fails closed to a `.scbake-new` artifact, but sparse or
partial clones that omit `.scbake-base/` cannot merge. Native Windows/macOS
filters, LFS, and `working-tree-encoding` transformations remain unverified;
plain CRLF is handled by hash and merge-input normalization.

`drift` reports a base that is absent as `base-missing` (advisory by default)
and a base whose normalized or raw hash no longer matches the ledger as
`base-invalid` (blocking). Pass `--require-base` to make a missing base block,
for example in CI that requires a complete committed base. Detection is
read-only and lock-free and never backfills the base. A no-op `update` also does
not backfill a missing base for non-LICENSE managed files under `merge`; a
clean `LICENSE` is base-repaired on any update/repair strategy, and on a clean
tree `scbake drift --repair --conflict-strategy overwrite` re-records the base
for non-LICENSE managed files as part of rewriting the file. Preserve local edits first,
because `overwrite` overwrites them and the default `merge` repair does not
backfill non-LICENSE bases.


### `drift`: Detect (and Repair) Changes to Managed Files

Reports whether the files scbake generated still match the hashes recorded in
`scbake.toml`, without writing anything. It exits non-zero when blocking drift
is found, so it can gate a CI pipeline.

```bash
scbake drift [--repair] [--require-base] [--conflict-strategy <strategy>] [--reset-template-source] [<path>]
```

| Argument | Description      | Default |
| :------- | :--------------- | :------ |
| `<path>` | Target directory | `.`     |

- **Detection is read-only.** No templates are rendered, no transaction is
  opened, no lock is taken, and the network is never touched. Detection always
  scans every managed file recorded in the manifest, not just the `<path>`
  project.
- **Modified vs. missing.** Each managed file is reported as `modified` (its
  normalized hash changed) or `missing` (deleted), with its recorded and
  on-disk hashes. Hashes are EOL-insensitive for NUL-free content, so an
  EOL-only change is not drift.
- **Accepted baselines.** A key with an `[accepted_files]` entry is compared
  against that accepted hash and reported with `accepted <hash>` instead of
  `recorded <hash>`. The committed base is still validated against the pristine
  `[managed_files]` hash.
- **Committed base.** For every current key, the pristine base under
  `.scbake-base/` is compared with the recorded hash. An absent base is
  `base-missing`; a base whose normalized or raw hash no longer matches is
  `base-invalid`, with the expected base path and both hashes. Keys resolved
  only through a legacy project path are skipped because no version wrote a
  base for a flat pre-scoping key. An unreadable base (other than "not found")
  is an error, not a finding.
- **Repair** (`--repair`) reuses the same reconciliation as `update`, so local
  edits are preserved according to `--conflict-strategy` (`merge` by default).
  Because `merge` preserves local edits, it does not clear drift; use
  `--conflict-strategy overwrite` to force generated content back. Repair also
  enforces the `update` language-pack and template provenance guard; supply
  the original `--template-dir`/registry configuration or pass
  `--reset-template-source` (requires `--repair`) to accept a changed source. Under `overwrite`, a clean
  tree also re-records a missing base for non-LICENSE managed files; a clean
  LICENSE is backfilled on any strategy. Repairing a
  missing or modified compliance LICENSE renders the text from the embedded SPDX
  snapshot, so that case needs no network access; a clean LICENSE is backfilled
  from its recorded bytes without re-rendering. An unknown license ID is the
  fail-closed case: repair stops and leaves the files untouched.

Exit behavior:

| Finding | Default | `--require-base` |
| :------ | :------ | :--------------- |
| `modified`, `missing`, `base-invalid` | exit 1 | exit 1 |
| `base-missing` only | exit 0 (advisory) | exit 1 |

`--require-base` promotes missing bases to blocking results and cannot be
combined with `--repair`. A concurrent `update` can momentarily expose a
partially written base, so detection remains lock-free and may report a
transient `base-invalid` rather than taking the project lock.

`--repair` follows the same completion contract as `update`:

| `--repair` outcome | Exit |
| :----------------- | :--- |
| Completed, including residual drift that it reports | 0 |
| Repair failed (load, render, write, or re-check) | non-zero |

It exits 0 after reports such as
`Repair finished; N managed file(s) still drifted`, because `merge`
deliberately preserves local edits. The repair did run; the tree is not
necessarily clean. Use `drift` to gate, `--conflict-strategy overwrite` to
force generated content back, or
[`accept`](#accept-rebaseline-a-managed-file) to keep an intentional edit as the
new baseline.

**Example:**

```bash
# Fail a CI job if generated infrastructure was edited or deleted.
scbake drift

# Also fail when a committed merge base is missing.
scbake drift --require-base

# Force generated content back (discarding local edits).
scbake drift --repair --conflict-strategy overwrite

# Re-apply template changes, keeping non-overlapping local edits.
scbake drift --repair --conflict-strategy merge
```


### Input size limits

Scbake bounds the inputs it reads on the merge, manifest, drift, XML insertion,
and managed-file reconciliation paths so oversized files cannot force unbounded
allocation. The limits are compile-time constants; there is no flag, environment
variable, or manifest override. The boundary is inclusive: an input of exactly
the limit is accepted and one byte or line above it is rejected.

| Limit | Value | Applies to |
| :---- | :---- | :--------- |
| `fileutil.MaxInputBytes` | 64 MiB (67,108,864 bytes) per input | `scbake.toml`; drift working files, legacy project-path probes, and `.scbake-base/` shadows; XML insertion targets; each merge input; managed-file reconciliation reads and base reads |
| `merge.MaxMergeLines` | 1,000,000 lines per input | Each merge input, counted with a missing final newline included |
| `merge.MaxCells` | 4,000,000 cells | Existing LCS table guard (base lines × changed lines), kept overflow-safe |

- **Merge identity fast path.** Equal-side inputs (`base == ours`,
  `base == theirs`, or `ours == theirs`) still resolve to `Clean` without
  copying or diffing even when above a cap. Inputs above a cap that reach
  diff/line processing return `NotText` without allocating line slices; the
  direct `merge.Merge` API conflates binary and too-large inputs.
- **Managed-file strategies.** For managed files reconciled through
  `CreateTemplateTask` (template-rendered files), an over-cap existing file on
  `update`/`drift --repair` (and non-update `apply`) preserves the local bytes:
  `merge` and `artifact` write the new template to `.scbake-new` with a warning
  naming the size limit and observed size, `fail` exits non-zero with an
  actionable error, `keep-local` skips the file, and `overwrite` proceeds to
  the canonical write instead of rejecting the file (its `sameFileContent`
  check remains a deferred reader; see below). An over-cap committed base read
  by the merge path falls back to the artifact with a distinct "pristine base
  exceeds maximum input size" warning instead of being reported as missing.
- **Compliance LICENSE update/base-repair exception.** During `update` and
  `drift --repair`, the compliance template's `LICENSE` task checks
  `ManagedFileUnchanged` and pristine-base repair before strategy
  reconciliation. An over-cap local `LICENSE` therefore fails the task
  non-zero for every `--conflict-strategy` (`merge`, `artifact`, `fail`,
  `keep-local`, `overwrite`), with no `.scbake-new` artifact and no change to
  the local bytes. An over-cap `.scbake-base/LICENSE` on a clean local
  `LICENSE` fails closed with a pristine-base too-large error; `update`/base
  repair exits non-zero and leaves both the local `LICENSE` and the committed
  base unchanged. These compliance `LICENSE` update/base-repair paths are
  excluded from the strategy/fallback behavior above; the errors still quote
  the path and report the limit and observed size. Non-update `apply --with
  compliance` does not take the update skip path and reaches normal
  reconciliation for an over-cap local `LICENSE`.
- **Fail-closed readers.** Over-cap manifest, drift (working, legacy probe, or
  committed base), and XML insertion inputs fail before decoding, hashing, or
  parsing with a non-zero exit and an error quoting the path and reporting the
  limit and observed size, for example
  `input file "scbake.toml" exceeds maximum size of 67108864 bytes (observed at least 67108865 bytes)`.
  Paths derived from manifests are quoted and terminal-safe. XML validation,
  execution, and dry-run share the same capped read and leave no partial file
  or transaction residue on failure. A cap error in a legacy drift probe is
  propagated instead of being skipped as missing; ordinary missing or
  permission errors keep the existing skip behavior.
- **`drift --repair` over-cap locals.** Repair preserves the local file and
  writes the artifact, then the post-repair drift re-check fails closed
  non-zero because the local file still exceeds the cap. This is an error exit,
  not the residual-drift exit 0 reported for ordinary merge conflicts.
- **Residual scope and memory envelope.** The caps bound input size rather than
  guaranteeing constant memory: an accepted input near the cap can still
  allocate a multiple of its size during TOML decoding, XML token walks, line
  splitting, or hashing. Legitimate files above the cap are rejected with no
  override. Adjacent reads not named above remain unbounded and are explicitly
  out of scope for this bound: `sameFileContent` canonical/artifact/dry-run
  comparisons, the `--force` path through `sameFileContent`, `planAccept`,
  compliance `.gitignore` and template override/cache readers, and other
  `SafeReadFile` callers such as file appends. No end-to-end `update`/`accept`
  memory bound is claimed while those readers are deferred. The compliance
  `LICENSE` update/base-repair paths are bounded and fail closed as described
  above, but are excluded from strategy/fallback claims. The check-then-use
  path race remains; the bounded reader opens with the existing
  no-follow/non-regular checks, rejects statically oversized files from the
  opened handle before allocation, and re-checks growth with a `limit+1` read.


### `accept`: Rebaseline a Managed File

Records the current working-tree bytes of one or more managed files as their
**accepted** drift baseline. The file itself is not rewritten, and the pristine
`[managed_files]` hash and the committed base under `.scbake-base/` are left
untouched. `drift` compares the working tree against the accepted hash, while
base validation still uses the pristine hash.

```bash
scbake accept <path>...
```

- **One-shot rebaseline.** A later edit drifts again. Accept is not "stop
  tracking"; use `unmanage` for that.
- **Managed only.** Each path must already be a `[managed_files]` key. Accept
  never adopts an untracked file, a directory, or a symlinked leaf.
- **Base preflight.** An existing committed base must still match the pristine
  ledger hash; an invalid base fails so accept cannot claim success while
  `drift` remains red. A missing base only warns, because missing bases are
  advisory unless you pass `drift --require-base`.
- **Template changes.** If a template render changes, `update` merges or writes
  against the pristine base and a canonical write clears the accepted entry;
  review the result and accept again if needed.
- **Root `.gitignore` caveat.** Accepting the root `.gitignore` while it is
  missing scbake's internal-state block records the block-less bytes as the
  baseline, and the accepted no-op suppresses regeneration. Later `apply` and
  `update` then leave `.scbake/` unignored and may not re-include
  `!.scbake-base/`, breaking the committed-base guarantee; `git status` can show
  `.scbake/` as untracked. Plain `scbake apply` fails because it needs a
  language or template, `scbake apply --lang <lang>` only warns, and
  `scbake update` exits 0 silently with the block still absent. Repair it first
  with `scbake apply --force --lang <lang>` or
  `scbake apply --conflict-strategy overwrite --lang <lang>`, or with
  `scbake update --conflict-strategy overwrite`; a manual edit also works.
  Only the language pack, or a custom template that renders the root
  `.gitignore`, can repair it: no shipped `--with` tooling template renders
  that file, so e.g. `--with makefile` leaves it block-less. Then accept.
- **Atomic and dry-run safe.** All paths are validated before any change, and
  `--dry-run` validates and prints without writing or taking the project lock.

```bash
# Keep an intentional edit and make the drift gate clean.
scbake accept main.go

# Preview without writing.
scbake accept --dry-run main.go
```


### `unmanage`: Detach a Managed File

Detaches one or more managed files from scbake. The path is removed from
`[managed_files]` and `[accepted_files]`, recorded in `unmanaged_files`, and its
committed base is removed transactionally. The working file is left exactly as
it is.

```bash
scbake unmanage <path>...
```

- **No drift, no updates.** `drift` ignores a detached path, and `update` or
  `drift --repair` will not rewrite, recreate, or re-record it.
- **Apply needs `--force`.** `apply` skips unmanaged paths by default. Running
  `scbake apply --force --lang <lang>` (or `--with <template>`) re-manages one,
  writes canonical content, and clears the unmanaged entry.
- **Root `.gitignore` is refused.** Scbake maintains its internal-state ignore
  block in the root `.gitignore`; use `accept` or edit that block manually. A
  nested `.gitignore` can be unmanaged.
- **Missing files are allowed.** The state is what is detached, so a deleted
  working file is not recreated. Repeated `unmanage` is idempotent.
- **Atomic and dry-run safe.** Base removal and the manifest save share one
  transaction; `--dry-run` writes nothing and takes no lock.

```bash
# Take ownership of a generated starter file.
scbake unmanage main.go

# Preview the base removal and manifest change.
scbake unmanage --dry-run main.go
```

> **Downgrade warning.** `source`, `[accepted_files]`, and `unmanaged_files` are
> additive and do not change the schema version. An older scbake binary ignores
> unknown fields and may drop them on save. It will report accepted edits as
> drift, recreate and re-record a missing detached path, write an existing
> detached file to a `.scbake-new` artifact instead of re-managing it, and lose
> the recorded template and language-pack sources so a later update can resolve
> a different template. Commit before running an older binary on a project that
> uses these fields. The strict `scbake_version` allowlist rejects unsupported
> version strings, but it is not full forward-schema validation and does not
> preserve unknown additive fields in an older manifest.


### `recover`: Roll Back an Interrupted Transaction

A crash or `SIGKILL` can leave a transaction journal under
`.scbake/tmp/`. The next `apply`, `update`, `accept`, `unmanage`,
`drift --repair`, or `drift` (including their `--dry-run` paths where coded)
refuses to treat that tree as clean; `list` and template commands do not read
project transaction state. Roll the interrupted run back with:

```bash
scbake recover [--force] [--discard] [<path>]
```

| Argument    | Description                                      | Default |
| :---------- | :----------------------------------------------- | :------ |
| `<path>`    | Project directory inside the manifest root       | `.`     |
| `--force`   | Treat a live PID without a verifiable start token as stale | `false` |
| `--discard` | Delete the transaction without restoring backups | `false` |

Recovery refuses to touch a transaction whose process is still running or whose
owner cannot be verified. A matching process start token proves the owner is
still running, so that transaction is refused even with `--force` or
`--discard`. A legacy journal with no `owner_start` (or a malformed token)
whose PID now belongs to a live process is refused by default; pass `--force`
to treat that PID as stale and roll the transaction back from its backups, or
`--discard` to delete it without restoring files. `--force` is unsafe if an
unverified live PID belongs to a still-running owner (it can roll back a live
process's transaction); use it only when you know the owner is gone. A malformed
journal fails closed unless you pass `--discard`; use `--discard` only when the
backups are known unusable or for an explicit malformed-journal escape, because
it deletes the transaction directory without restoring files. Committed dead
transaction directories are skipped by `recover` (`ListPending`) and cleaned by
the next `new` startup sweep, never rolled back. An interrupted `new` is removed
as a whole after a successful recovery, matching the command's handled-error
cleanup. Recovering a dead transaction also sweeps stale `scbake.toml.*.tmp`
files left in the project root by a crashed manifest save. This sweep is narrow:
a root temp without a dead transaction is retained, and a temp owned by a live
or unverified-live PID is kept until that process exits or an explicit override;
recovery stays read-only and creates no `.scbake` when no transaction exists.
Owner liveness compares process start tokens on Linux (`/proc`), macOS
(libSystem `sysctl`), and Windows (`GetProcessTimes`); other Unix platforms
without a token (such as BSD) fall back to PID-only liveness, where a live PID
is unverified and needs `--force` or `--discard`. CI runs the package suite on
Linux, macOS, and Windows, but Windows excludes `./tests` and `-race`, and
arm64/BSD runtime parity is unverified. Recovery ordering protects against process crashes; it
is not a power-loss durability guarantee because backup bytes and directory
entries are not fsynced.

### Concurrent Runs and Exit 75

Mutating commands (`new`, `apply`, `update`, `accept`, `unmanage`,
`drift --repair`, `recover`, and `recover --discard`) take a non-blocking
exclusive advisory lock on `<root>/.scbake/lock` and hold it through commit or
rollback. `recover` is an exception when no transaction state exists: it returns
success without taking the lock or creating `.scbake`. `new` preflights Git,
creates the directory and an empty manifest, and then takes the lock; `apply
--with git` runs its read-only Git preflight before locking. Otherwise mutating
commands lock before loading the manifest, so a busy lock keeps exit `75`
precedence over manifest errors. The lock is scoped to the manifest root, so
parallel subproject runs under one root serialize on the same file. If another
scbake process already holds the lock, the command fails fast with exit **75**
(`EX_TEMPFAIL`) and makes no project changes; retry after the active run
finishes. `new` can leave bootstrap residue on a busy lock, and a crash after
`mkdir`/empty-manifest creation but before the transaction journal leaves an
orphan directory with no journal that `recover` cannot see.

Read-only commands (`drift`, `list`, and template registry/cache commands) and
every `--dry-run` run do not take the project lock, so they remain usable while
a project writer is active. Template registry `add` and `remove` use a separate
registry config lock described below. `drift` and the `--dry-run` paths of
`apply`, `update`, `accept`, `unmanage`, and `drift --repair` still refuse a
tree with an interrupted transaction journal; `list` and template commands do
not read project transaction state. The lock is advisory only for non-scbake
writers, and bootstrap/recovery removal releases the lock before renaming the
root, leaving a narrow release-before-rename race.

The kernel releases the lock when the process exits, including a crash or
`SIGKILL`; a leftover `.scbake/lock` file is harmless because the lock is kernel
state, not file existence. Normal release removes the file and prunes an empty
`.scbake` directory. The manifest modification-time check is retained as a
best-effort fallback for non-scbake writers, but it is process-global and
in-process only, records mtime/absence only, misses deletion and same-mtime
writes, and its `manifestStates` map is unbounded in long-lived processes.
The root lock is the primary scbake-vs-scbake concurrency guard.

Rollback verifies created paths before removing them. A created regular file is
deleted only when a content hash recorded by the transaction still matches the
file's current raw bytes. File-task writes record that hash before writing;
declared command outputs, archive extraction destinations, and a newly saved
manifest are snapshotted after their write, so a file created once by an opaque
writer remains removable. A created directory is removed deepest-first, and only
when it is empty. Created regular files with no recorded hash, such as entries
from a legacy journal, an interrupted write, or undeclared opaque output, are
kept with a warning instead of being deleted. Warnings go to stderr only, do
not block cleanup, and do not retain the journal/backups, so retained created
paths become untracked residue that `recover` cannot revisit. Non-empty directories are kept, and
repeated opaque writers can make the recorded hash stale, leaving conservative
residue rather than deleting unverified content. Restoring a backed-up existing
file overwrites current bytes without comparing external edits, so a concurrent
non-scbake writer's changes are clobbered.


### `template registry`: Manage Remote Registries

Define and manage remote template registries for sharing templates across teams.

```bash
scbake template registry add <name> <url> [--token <token>] [--version <version>] [--subdirectory <dir>] [--pin <template>=<sha256>]...
scbake template registry remove <name>
scbake template registry list
```

| Command | Description |
| :------ | :---------- |
| `add <name> <url>` | Register a new template registry with optional auth token, default version, archive subdirectory, and repeatable trusted per-template digest pins |
| `remove <name>` | Remove a registered registry; delete its cached templates best-effort (leftover residue is retried) |
| `list` | List all configured registries, including pinned template names |

#### `template pin` and `template digest`: Manage Trusted Pins

```bash
scbake template pin <template> --registry <name> --sha256 <digest>
scbake template digest <dir>
```

`template pin` sets or explicitly rotates the trusted SHA-256 tree digest for
one template in one registry in `registries.json`. With `--dry-run`, it
validates the inputs, registry lookup, and config writability and prints a
`Would pin ...` preview without writing `registries.json` or creating config
directories or lock files. `template digest` computes the deterministic tree
digest for a trusted template directory (the same framing used by pull and
resolution) so a publisher can announce it out of band; it requires a real
non-empty directory containing at least one regular file at any depth and
rejects regular files, empty directories, missing paths, and symlink inputs;
pull validation uses the same recursive acceptance rules. Pins are enforced
before a downloaded template is cached and on every resolution. Passing a
mismatched `--sha256` to `template pull` fails rather than rotating a pin; use
`template pin`.

Registry config mutations (`registry add`, `registry remove`, and the internal
`SetToken` API) serialize across processes with an exclusive advisory lock on
`registries.json.lock` beside the config file. A mutation reloads the latest
config after taking the lock, so concurrent adds/removes do not overwrite each
other, and waits up to a bounded timeout for the lock instead of failing fast.
Saves write a temp file in the target directory, fsync it, and rename it over
the config, so concurrent readers see either the old or the new complete JSON
file on local filesystems. If fsyncing the config directory fails after the
rename, the mutation completes with a durability warning instead of rolling back
a change that is already visible. On Windows, reads open with share-delete and
replacement uses POSIX-semantics rename through os.Root so open readers keep the
old complete file, with extended-length path handling and bounded retries for
transient sharing/access errors.
Lock files attempt to copy the existing config's group where permitted and apply
the config's owner/group read-write permission bits explicitly rather than
through umask, so group-shared configs remain usable.

An existing config's mode and (where the OS permits) owner/group are preserved
on the atomic replacement path. ACLs on the old inode are not copied to the
replacement inode, so reapply ACLs after a save if you rely on them. A symlinked
config is written through to its resolved target (including relative links and
dangling links whose resolved target directory already exists) without replacing
the symlink; a dangling link whose target directory is missing fails before
writing. On platforms that report link counts (Unix-like systems), a config with
multiple hard links is refused. On Unix-like systems, saving falls back to an
in-place rewrite, which
preserves the existing inode's mode, owner, group, and ACLs but is not atomic
for concurrent readers, when the lock can be acquired beside the configured path
(for example a symlink in a writable directory) and the resolved target
directory is read-only, copying owner/group to a replacement file fails with a
permission error (for example a non-owner group member updating a group-shared
config), or renaming the replacement over the existing file fails with a
permission error (for example in a sticky shared directory). A config in a read-only directory cannot create the sibling lock and
fails before writing. On POSIX, lock files attempt to copy the config's
group separately from the owner (which an unprivileged non-owner cannot change);
transient lock permission errors while another member creates the lock are
retried; persistent permission denials fail after a short grace period with the
underlying permission error, while ordinary lock contention waits until the lock
timeout and reports the last contention error. On Windows, releasing the lock
removes the path while the handle is still held and concurrent openers retry
the brief delete-pending access-denied window, avoiding an unlink-after-unlock
race. This locking assumes a local filesystem with working OS advisory locks
(for example not NFS/SMB) and does not coordinate with external writers that
do not take `registries.json.lock`; a leftover lock file is harmless because
the lock is kernel state.

#### `template pull`: Cache Templates Locally

Downloads a template archive from a registry to the local cache (`~/.cache/scbake/templates/`), making its files available as an override for `scbake new/apply`.

```bash
scbake template pull <name> [--registry <name>] [--sha256 <digest>]
```

Only built-in tooling template and language-pack names can be pulled (see `scbake list templates` and `scbake list langs`). A registry overrides files belonging to those names; it cannot add new template or language names. Pulls only take effect for handlers that read template files: the `git`, `svelte`, and `spring` handlers currently scaffold without overridable templates.

`--dry-run` is side-effect free for the registry commands.
`template registry add|remove --dry-run` and `template pin --dry-run` validate
the same deterministic input, registry/duplicate/missing lookup, and config-path
safety and writability conditions as the real command (remove also checks
cache-eviction staging), but leave `registries.json` and the cache untouched,
and do not create the config directory. `template pull --dry-run` makes no
network request, writes no cache entry, and does not modify `registries.json`:
on a cache miss it prints the template, registry, and redacted URL it would
fetch, and on a cache hit it reports that the cached copy is up to date. When a
successful pull or cached reuse would persist a newly supplied `--sha256` pin in
`registries.json`, the preview also prints a `Would pin template ...` line; an
already stored matching pin, conflict, or source mismatch does not advertise a
pin write. Remote availability is not checked by a dry run.

If `--registry` is omitted, all configured registries are tried in order.

Every template override requires a trusted per-template SHA-256 tree digest.
The first pull needs a preconfigured pin (`registry add --pin`/`template pin`)
or an out-of-band `--sha256`; a pull without a pin fails before any network
request. Pull extraction into staging never executes archive contents, hashes the
staged tree, and verifies it against the trusted pin before caching or recording;
a mismatch rejects the pull and leaves existing trusted content untouched. On
success, a first `--sha256` pin is persisted in `registries.json` and a sibling
`<template>.manifest.json` records cache provenance. Resolution and cache reuse
require the configured pin, manifest name/version/source, and freshly hashed tree
to match; forged, stale, or unpinned caches are never rendered. See
[docs/TEMPLATE_TRUST.md](docs/TEMPLATE_TRUST.md) for the trust boundary and
accepted residual risk, including transport/HTTPS/redirect limitations.

Only configured registries participate in resolution: a cache entry whose
registry is absent from `registries.json` is never read. `template registry
remove` deletes that registry's cached templates along with the config entry, so
removal means removal. The config change is saved before the cached tree is
deleted; if that deletion fails, the command warns and still exits successfully,
and the next `registry add` or `registry remove` (or the internal `SetToken`
API) reclaims the leftover tree once it is older than 60 seconds, provided the
staged residue is deletable; if the cleanup failed because the residue's
directories are read-only, fix their permissions (for example `chmod 755` them)
so a later sweep can reclaim it.
An interrupted removal is recovered the same way: the staged tree is restored
when the registry is still configured from the same source, and discarded
otherwise. Residue left by older versions under `.evict-<digits>` names cannot be
attributed and is never removed automatically; delete it by hand while no
registry command is running. Because resolution is config-derived, deleting
`registries.json` or removing (or renaming) a registry entry disables that cache
instead of letting stale content shadow an embedded template. A missing
`registries.json` means no registries are configured. A malformed or unreadable
config fails `new`, `apply`, `update`, and `drift --repair` when the selection
could resolve registry-backed templates, naming the config file and the
`--ignore-registry-config` opt-out instead of silently rendering built-in
templates. Selections that cannot use registry overrides (such as `--with git`
or `--lang svelte`) only warn on stderr, and `template registry list` reports
the parse error with the config path. Commands that never read templates (for
example plain `drift` and `list`) do not consult the registry config. With
`--ignore-registry-config`, registry template overrides are always disabled and
the command warns explicitly; a corrupt config then continues as a
warning-only fallback. Changing a registry's URL, version, or pinned digest
makes existing cached content inert immediately because resolution checks the
configured source identity and pin; re-run `template pull` to verify and refresh
the cache. Rotating only a token does not affect cached content. Re-run
`template registry add` and `template pull` to restore an override.

`--dry-run` names the tier that supplies each template-rendered file: `[template-dir]`,
`[registry: <name>]`, or `[built-in]`. For example:

```
[DRY RUN] Create standardized .editorconfig [registry: team]
```

Archives with a single top-level directory named exactly like the template and
at least one file directly inside it (for example `makefile/makefile.tpl` for
`makefile`) are unwrapped automatically. Any other shape, including files nested
under `templates/`, needs `--subdirectory <dir>` on `template registry add` so
the archive is cached at the expected layout.

### `list`: View Available Resources

Lists available or applied resources.

```bash
scbake list [langs|templates|projects]
```

`list templates` prints each tooling template's description and supported
languages, plus any declared required binaries, required flags, and `--set`
keys. Language-agnostic or custom templates without metadata show
`supported languages: all`.

### Monorepo Management

`scbake` is natively monorepo-aware. It walks up from the target path to find the nearest `scbake.toml` or `.git` folder, allowing you to manage a fleet of projects from a single central manifest.

Discovery is bounded by the nearest Git root: a manifest at or below that root wins, and a manifest above it is ignored. When the target tree has no `scbake.toml` and no `.git` bounds it (for example a directory under `/tmp` or a shared parent), a stray ancestor manifest is **not** adopted; discovery falls back to the target directory. This prevents a stray ancestor manifest in a shared parent from supplying project state, though it is not a security boundary against a principal that can also plant `.git` (see the caveat below).

- **Central Manifest**: Initialize your monorepo root with `scbake new <root-name> --with git` (or run `git init` in the root). This gives discovery an unambiguous repository boundary.
- **Add Projects**: Run `scbake apply <path> --lang <lang>` to add a new project in a subdirectory. `scbake` will find the root manifest and add the project to the central tracking list.
- **Scoped Templates**: Apply templates to specific sub-directories by passing the path: `scbake apply services/api --with go_linter`.
- **No Nested Repositories at Detected Boundaries**: `--with git` is skipped with a notice when the target already has a `.git` entry, when a `.git` marker exists in its nearest existing ancestors (even if Git cannot inspect that repository), or when Git reports it inside a work tree. The root `.git` remains the discovery boundary; a bare repository has no `.git` marker and is not detected, and an existing nested `.git` from an older version is not removed automatically.
- **Fleet-wide Governance**: Run `scbake apply --with makefile` at the root to generate a unified build system that orchestrates all sub-projects.
- **Non-Git Monorepos**: If the central manifest lives in a tree without a Git root, pass `--allow-ancestor-search` to `apply`, `update`, `drift`, `list`, `accept`, `unmanage`, or `recover` so an ancestor manifest can be adopted. The flag never crosses a `.git` root. It is not a security boundary: a principal that can write an ancestor directory can also plant a `.git` marker there.

**Note:** `--allow-ancestor-search` is an explicit opt-in for non-Git monorepos. Without it, applying to a marker-less subproject creates a nested manifest in that subproject instead of updating the central one. `update`, `drift`, `list`, `accept`, `unmanage`, and `recover` also need the flag in a non-Git monorepo; without it, `drift` finds no local manifest and fails instead of evaluating the central one.


## Supported Language Packs

| Language   | Initialization Tasks                                                            | Required Binaries       |
| :--------- | :------------------------------------------------------------------------------ | :---------------------- |
| **Go**     | Creates `.gitignore`, `main.go`; runs `go mod init`, `go mod tidy`              | `go`                    |
| **Svelte** | Runs `npm create vite@latest`, installs dependencies, sets NPM scripts          | `npm`                   |
| **Spring** | Downloads starter zip from `start.spring.io`, extracts, makes `mvnw` executable | `curl`, `unzip` |

**Note:** Spring scaffolding only requires `curl` and `unzip`. Java is required later to build the generated project, not to create it.


## Tooling Templates

| Template        | Languages | Priority Band           | Features                                       |
| :-------------- | :-------- | :---------------------- | :--------------------------------------------- |
| `community`     | all       | Universal Config (1000) | Scaffolds `CONTRIBUTING.md`, `CODE_OF_CONDUCT.md`, `SUPPORT.md`, and `GOVERNANCE.md` |
| `editorconfig`  | all       | Universal Config (1000) | Standard file formatting across the project                       |
| `ci_github`     | all       | CI (1100)               | Conditional CI setup based on detected languages          |
| `compliance`    | all       | Linter (1200)           | Adds `SECURITY.md`, `dependabot.yml`, `CODEOWNERS`, and a `LICENSE` built from embedded SPDX data; requires `--license` and `--copyright-holder` |
| `go_linter`     | go        | Linter (1200)           | Standard `golangci-lint` configuration                     |
| `maven_linter`  | spring    | Linter (1200)           | Checkstyle config + automatic pom.xml plugin integration                       |
| `svelte_linter` | svelte    | Linter (1200)           | ESLint 9 integration for Svelte projects; requires `npm`          |
| `makefile`      | all       | Build System (1400)     | Universal build/lint scripts for all projects  |
| `devcontainer`  | all       | Dev Env (1500)          | Containerized DX with auto-detected toolchains |
| `git`  | all       | Version Control (2000)          | Initializes repo, stages all files, and creates initial commit. Skipped with a notice inside an existing work tree, below an ancestor `.git` marker, or when `.git` already exists; when it actually initializes, requires `git` and a resolvable Git identity |

`scbake list templates` is the authoritative summary: it prints each template's
description, supported languages, required binaries and flags, and `--set`
keys. Language-specific templates are rejected before execution when the target
project uses a different language, unless `--force` is given (which warns and
continues). Handlers that declare neither supported-language metadata nor a
compatibility predicate are treated as compatible with every language; a
`CompatibilityProvider` predicate takes precedence over metadata.

The `compliance` template resolves `--license` from an SPDX License List
snapshot embedded in the binary, so license generation works offline. See
[`pkg/templates/compliance/internal/spdx/README.md`](pkg/templates/compliance/internal/spdx/README.md)
for the pinned version and maintainer refresh instructions.

## Extending `scbake`

### Creating Custom Handlers

1. Create a new package under `pkg/lang` or `pkg/templates`.
2. Implement the `Handler` interface using task types.
3. Register the handler in the relevant `registry.go`.

### Available Task Types

- **CreateTemplateTask**: Creates new files from templates using a 3-tier resolution chain: **local overrides** (`--template-dir`) → **registry cache** (configured registries only) → **embedded defaults** (compiled-in)
- **AppendFileTask**: Appends content to existing files with idempotency checks
- **ExecCommandTask**: Runs an external command directly (argv, **no shell interpretation**) with optional declared-path and zip-destination tracking; only `SCBAKE_REGISTRY_TOKEN_*` is scrubbed from the inherited environment, child stderr is captured raw up to 4 KiB in error strings, and archive tracking validates zip entry names/paths only
- **CreateDirTask**: Creates directories with transaction tracking
- **InsertXMLTask**: Modifies existing XML files by inserting fragments at specified paths
- **ScaffoldTask**: Runs a project generator in an empty staging leaf and moves its output into the target, with a sentinel check and fail-closed collision preflight
- **LicenseTask** (`pkg/templates/compliance`): Managed writer for `LICENSE` (SPDX snapshot, copyright year, base repair), replayed by `update`/`drift --repair`; see [docs/EXTENDING.md](docs/EXTENDING.md)

### Example: Modifying Existing XML Files

For handlers that need to modify existing XML files (like Maven pom.xml), use `InsertXMLTask`:

```go
// Read snippet from embedded template
snippet, _ := templates.ReadFile("plugin_snippet.xml.tpl")

// Create insert task
task := &tasks.InsertXMLTask{
    FilePath:    "pom.xml",
    ElementPath: "/project/build/plugins",
    XMLContent:  string(snippet),
    Desc:        "Inject plugin into pom.xml",
    TaskPrio:    1201,
}

// The task automatically:
// - Validates XML structure
// - Prevents duplicate insertions (idempotent)
// - Integrates with transaction manager for rollback
// - Validates paths to prevent directory traversal
```


## Development Details

### Task Execution Priority

| Band Name             | Range     | Purpose               |
| :-------------------- | :-------- | :-------------------- |
| `PrioDirCreate`       | 50–99     | Directory creation    |
| `PrioLangSetup`       | 100–999   | Language setup        |
| `PrioConfigUniversal` | 1000–1099 | Universal config      |
| `PrioCI`              | 1100–1199 | CI workflows          |
| `PrioLinter`          | 1200–1399 | Linter setup          |
| `PrioBuildSystem`     | 1400–1499 | Build systems         |
| `PrioDevEnv`          | 1500-1999     | Dev environment setup |
| `PrioVersionControl`          | 2000-2100     | VCS initialization (Git) |

### Global Flags

| Flag                  | Description                                          |
| :-------------------- | :--------------------------------------------------- |
| `--dry-run`           | Show planned changes without applying them            |
| `--force`             | Override safety checks for file overwrites and template language compatibility; use `recover --force` for unverified transaction owners |
| `--template-dir`      | Directory with custom template overrides (env: `SCBAKE_TEMPLATE_DIR`) |
| `--allow-ancestor-search` | Allow ancestor `scbake.toml` discovery when no Git root bounds the tree |
| `--ignore-registry-config` | Ignore registry config and disable registry template overrides |
| `--conflict-strategy` | How to resolve file drift: `merge`, `fail`, `overwrite`, `artifact`, `keep-local` |
| `-v`, `--version`     | Show version                                          |
| `--set`              | Set template variable (`key=value`, can be repeated)  |

## Contributing

Contributions are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md) for guidelines,
[docs/SCOPE.md](docs/SCOPE.md) for what belongs in core,
[docs/COMMIT_MESSAGES.md](docs/COMMIT_MESSAGES.md) for commit conventions,
[docs/CI_ARTIFACTS.md](docs/CI_ARTIFACTS.md) for verifying CI artifacts,
[docs/FUZZING.md](docs/FUZZING.md) for fuzzing targets and the nightly fuzz
program, and [docs/TRIAGE.md](docs/TRIAGE.md) for how issues are handled.

## License

scbake is licensed under the Apache License 2.0. See [LICENSE](LICENSE) and
[NOTICE](NOTICE) for details.
