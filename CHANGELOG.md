# Changelog

All notable changes to scbake are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).
## [0.17.3] - 2026-12-20

### Bug Fixes

- Bound merge and file readers with documented input caps (#334)

### Continuous Integration

- Add nightly bounded fuzzing workflow and invariant targets (#333)

## [0.17.2] - 2026-12-20

### Bug Fixes

- **go:** Reject invalid default module names at plan time (#332)

## [0.17.1] - 2026-12-20

### Bug Fixes

- **manifest:** Reject unknown schema versions and guide decode errors (#331)

### Continuous Integration

- Run pinned ShellCheck on install.sh (#327)

### Testing

- Replace weak fuzz oracles with real invariants (#330)

## [0.17.0] - 2026-12-19

### Bug Fixes

- **core:** Guard language and mixed-source provenance on update (#318)
- **templates:** Reject incompatible template languages before execution (#320)
- **registry:** Include config path in registry parse errors (#322)
- **cmd:** Fail registry-backed runs on corrupt config (#323)
- **transaction:** Implement process start tokens on macOS and Windows (#324)
- **transaction:** Require confirmation for unverified live journals (#325)
- **ci:** Configure git identity before tagging releases (#326)

### Continuous Integration

- **security:** Add pinned gitleaks repository scan (#314)
- **release:** Verify artifacts before publishing releases (#315)

### Features

- **provenance:** Add template source schema and parser (#316)
- **templates:** Record all template and language provenance (#317)
- **templates:** Expose metadata in list templates (#319)
- **registry:** Verify registry templates against trusted digest pins (#321)

## [0.16.32] - 2026-12-18

### Bug Fixes

- **registry:** Fail persistent lock permission errors with cause (#313)

## [0.16.31] - 2026-12-18

### Bug Fixes

- **registry:** Report committed durability warnings after rename (#312)

## [0.16.30] - 2026-12-18

### Bug Fixes

- **registry:** Serialize config mutations and save atomically (#311)

## [0.16.29] - 2026-12-18

### Bug Fixes

- **manifest:** Clean orphaned save temps on recovery (#310)

## [0.16.28] - 2026-12-17

### Bug Fixes

- **dry-run:** Make registry, pull, and overwrite previews truthful (#309)

### Testing

- **svelte:** Use fake npm for incidental integration tests (#307)

## [0.16.27] - 2026-12-12

### Bug Fixes

- **lock:** Retry transient Darwin lock-open EINVAL (#306)

### Build

- **go:** Bump toolchain to 1.27.5 (#303)

### Continuous Integration

- **deps:** Bump actions/setup-go from 7.0.0 to 7.1.0 (#292)
- **deps:** Bump sigstore/cosign-installer from 4.1.3 to 4.1.4 (#293)
- **deps:** Bump anchore/sbom-action/download-syft from 0.24.3 to 0.24.4 (#294)
- **deps:** Bump amannn/action-semantic-pull-request from 6.1.2 to 6.1.4 (#295)
- **commitlint:** Ignore generated dependency bump subjects (#302)

### Testing

- **cmd:** Decouple new target test from spring prerequisites (#304)
- **manifest:** Use OS-aware deep-tree timing bound (#305)

## [0.16.26] - 2026-11-20

### Bug Fixes

- **core:** Preflight compliance metadata before writes
- **core:** Preserve error order and empty set overrides
- **cli:** Reject unknown language before compliance
- **core:** Point update compliance errors at apply
- **core:** Scope compliance remediation to the project
- **core:** Keep update viable after unmanaging LICENSE
- **core:** Use the project-scoped LICENSE key in update
- **core:** Mirror unmanaged LICENSE handling in apply
- **core:** Keep unmanaged LICENSE skip under empty overrides
- **core:** Load manifest before apply selection checks
- **core:** Keep compliance checks under the root lock
- **core:** Order apply toolchain check before compliance
- **core:** Load manifest before the apply toolchain check
- **core:** Report pending transactions before compliance
- **core:** Validate recorded update selections early

### Refactor

- **cmd:** Extract new preflight selection helpers
- **core:** Share metadata precedence with preflight
- **core:** Share the compliance metadata error
- **core:** Extract update preconditions for lint

## [0.16.25] - 2026-11-20

### Bug Fixes

- **cli:** Fail list projects when no manifest exists
- **cli:** Keep the monorepo hint root-accurate
- **cli:** Quote paths and scope the monorepo update hint
- **cli:** Clean root-equivalent hint paths and quoting
- **cli:** Prevent shell injection in monorepo hint
- **cli:** Keep legacy relative update entries inert
- **cli:** Separate the hint command from flag-like paths
- **cli:** State the ancestor-search condition in the hint

### Refactor

- **manifest:** Share the manifest existence check

### Testing

- **cli:** Cover control characters in the monorepo hint
- **cli:** Isolate absent-manifest fixture from ancestors

## [0.16.24] - 2026-11-20

### Bug Fixes

- **cli:** Escape untrusted arguments at output boundaries
- **cli:** Validate template-only project names early
- **cli:** Escape registry name errors and cover C1
- **cli:** Sanitize project-root lock error messages
- **cli:** Preserve template-only names and escape lock errors
- **cli:** Sanitize remaining preflight and list errors
- **core:** Name invalid UTF-8 in project name errors

### Testing

- **cli:** Annotate the stream contract test for lint
- **cli:** Make double-escape assertions effective

## [0.16.23] - 2026-11-19

### Bug Fixes

- **tasks:** Record scbake-created .gitignore as managed
- **tasks:** Adopt legacy scbake-only .gitignore blocks
- **tasks:** Warn when user rules keep .gitignore unmanaged
- **tasks:** Reconcile legacy gitignore during language apply

### Testing

- **tasks:** Cover CRLF legacy adoption end to end

## [0.16.22] - 2026-11-19

### Bug Fixes

- **templates:** End generated files with a newline
- **tasks:** Avoid whitespace-only lines in XML insertion

### Build

- **templates:** Force LF line endings for embedded templates

### Testing

- **templates:** Satisfy the lint gate in new tests
- **templates:** Document upstream Spring pom scope
- **templates:** Cover snippet template bytes and CR

## [0.16.21] - 2026-11-19

### Bug Fixes

- **registry:** Contain LookupPath results to the cache root
- **registry:** Reject symlinked registries and directories
- **registry:** Reject symlinked registry entries consistently

### Testing

- **registry:** Document absolute-path contract rows
- **registry:** Split symlink and directory contract coverage
- **registry:** Make directory resolver test discriminating

## [0.16.20] - 2026-11-19

### Bug Fixes

- **ui:** Synchronize the spinner lifecycle under the mutex
- **ui:** Join a superseded spinner before starting
- **ui:** Serialize spinner lifecycle transitions

### Refactor

- **ui:** Cancel the spinner before joining it
- **ui:** Share the spinner lifecycle stop helper

### Testing

- **ui:** Prove the join with an in-flight renderer
- **ui:** Require zero leaked spinner renderers exactly
- **ui:** Verify supersede waits for an in-flight renderer

## [0.16.19] - 2026-11-19

### Bug Fixes

- **util:** Reject reserved segments in SanitizeModuleName
- **lang:** Resolve all dot-spelled module targets

### Documentation

- **core:** Correct the project name source comment

### Refactor

- **lang:** Resolve dot module targets through util

## [0.16.18] - 2026-11-19

### Bug Fixes

- **update:** Remove duplicate manifest load and miscount

### Testing

- **core:** Count update manifest loads through a loader seam
- **drift:** Pin the shared repair progress contract

## [0.16.17] - 2026-11-19

### Bug Fixes

- **manifest:** Reject invalid UTF-8 fields before saving
- **manifest:** Reject invalid UTF-8 at the save boundary

### Refactor

- **core:** Split manifest field validation helpers

### Testing

- **manifest:** Skip non-UTF-8 names on unrepresentable filesystems
- **manifest:** Narrow the platform skip and cover fields
- **manifest:** Probe filesystem capability before skipping

## [0.16.16] - 2026-11-19

### Bug Fixes

- **cli:** Reject unknown conflict-strategy values early

### Documentation

- **cli:** List merge in conflict-strategy references

### Testing

- **cli:** Prove invalid strategies run no command

## [0.16.15] - 2026-11-19

### Bug Fixes

- **core:** Classify the project root for accept and unmanage

### Testing

- **core:** Annotate root-path regressions for lint

## [0.16.14] - 2026-11-19

### Bug Fixes

- **update:** Stop promising --force re-manages paths

### Documentation

- Correct list, set, Spring, and release examples
- **install:** Stop advertising the curl-to-bash pipe
- **release:** Verify the installer checksum in notes
- **release:** Stop execution after a checksum failure
- **release:** Keep checksum gating inside a subshell
- Document the residual-drift exit contract and accept

### Testing

- **docs:** Remove a stale unused gosec lint directive
- **docs:** Pin installer header and drop dead check
- **docs:** Correct CONTRIBUTING pattern and set example
- **docs:** Validate installer snippets with the shell
- **docs:** Silence fixed-path lint in snippet test
- **docs:** Pin exit values and post-repair drift
- **docs:** Pin every documented exit-contract table row
- **docs:** Scope README contract checks to sections

## [0.16.13] - 2026-11-19

### Bug Fixes

- **cmd:** Report residual drift and annotate repair dry runs

## [0.16.12] - 2026-11-19

### Bug Fixes

- **templates:** Run Spring tests in the generated CI workflow

## [0.16.11] - 2026-11-19

### Bug Fixes

- **templates:** Read the Go version from go.mod in CI

### Performance

- **drift:** Skip legacy probes for scoped managed keys

## [0.16.10] - 2026-11-19

### Bug Fixes

- **tasks:** Reject XML snippets that corrupt the document

## [0.16.9] - 2026-11-18

### Bug Fixes

- **cmd:** Reject unknown template and help subcommands

## [0.16.8] - 2026-11-18

### Bug Fixes

- **cmd:** Report dry runs without claiming success

## [0.16.7] - 2026-11-18

### Bug Fixes

- **cli:** Escape terminal controls in manifest-derived output

## [0.16.6] - 2026-11-18

### Bug Fixes

- **tasks:** Adopt byte-identical files instead of conflicting

## [0.16.5] - 2026-11-18

### Bug Fixes

- **tasks:** Reject a symlinked committed base directory

## [0.16.4] - 2026-11-18

### Bug Fixes

- **release:** Make installer quiet mode succeed silently

## [0.16.3] - 2026-11-18

### Bug Fixes

- **filesystem:** Reject non-regular files before reading

## [0.16.2] - 2026-11-18

### Bug Fixes

- **release:** Create protected install dirs with sudo

## [0.16.1] - 2026-11-18

### Bug Fixes

- **cmd:** Preflight git and skip nested repos (#210)

## [0.16.0] - 2026-11-17

### Features

- **cmd:** Add accept and unmanage commands (#212)

## [0.15.2] - 2026-11-17

### Bug Fixes

- **manifest:** Record root-relative project paths (#211)

## [0.15.1] - 2026-11-17

### Bug Fixes

- **core:** Report real-run failures in dry-run (#209)

## [0.15.0] - 2026-11-17

### Bug Fixes

- **registry:** Resolve only configured registry caches (#208)

## [0.14.0] - 2026-11-17

### Bug Fixes

- **lang:** Honor explicit schema variables (#207)

## [0.13.4] - 2026-11-16

### Bug Fixes

- Reject non-local tar entry names

### Testing

- **templates:** Cover SPDX generator failure paths

## [0.13.3] - 2026-11-16

### Bug Fixes

- **manifest:** Detect manifests created after load

## [0.13.2] - 2026-11-16

### Bug Fixes

- **templates:** Single-source the SPDX license version

## [0.13.1] - 2026-11-16

### Bug Fixes

- **templates:** Render the owning project name

## [0.13.0] - 2026-11-16

### Features

- **templates:** Embed SPDX license texts

## [0.12.3] - 2026-11-15

### Bug Fixes

- **core:** Keep managed writers in update and repair

## [0.12.2] - 2026-11-15

### Bug Fixes

- **registry:** Report cached template pulls honestly

## [0.12.1] - 2026-11-15

### Bug Fixes

- **core:** Plan dry-run new in the project context

## [0.12.0] - 2026-11-15

### Bug Fixes

- **cmd:** Resolve template dir before use

## [0.11.6] - 2026-11-15

### Bug Fixes

- **registry:** Resolve same-name wrapper archives

## [0.11.5] - 2026-11-15

### Bug Fixes

- **cmd:** Reject template pulls for unknown names

### Build

- Bump Go toolchain to 1.27.4 (#194)

### Continuous Integration

- **deps:** Bump sigstore/cosign-installer from 4.1.2 to 4.1.3 (#192)
- **deps:** Bump amannn/action-semantic-pull-request from 6.1.1 to 6.1.2 (#193)

## [0.11.4] - 2026-11-09

### Bug Fixes

- **lang:** Stage svelte scaffolding in the transaction temp dir

## [0.11.3] - 2026-11-08

### Bug Fixes

- **spring:** Derive project name from absolute target path

## [0.11.2] - 2026-11-08

### Bug Fixes

- **transaction:** Retry pruned state dir instead of missing root

### Documentation

- Correct rollback verification wording

## [0.11.1] - 2026-11-08

### Bug Fixes

- **transaction:** Verify created paths before rollback

## [0.11.0] - 2026-11-08

### Documentation

- Clarify rollback scope for dependency trees

### Features

- **drift:** Report missing or invalid committed bases

## [0.10.1] - 2026-11-08

### Bug Fixes

- **transaction:** Recreate pruned lock state directory

## [0.10.0] - 2026-11-08

### Bug Fixes

- **tasks:** Store merge base under .scbake-base

## [0.9.17] - 2026-11-08

### Bug Fixes

- **transaction:** Serialize runs with a per-root lock

## [0.9.16] - 2026-11-08

### Bug Fixes

- **tasks:** Track external command side effects

## [0.9.15] - 2026-11-07

### Bug Fixes

- **tasks:** Reject stale merge base shadows

## [0.9.14] - 2026-11-07

### Bug Fixes

- **transaction:** Make the commit point an atomic marker

## [0.9.13] - 2026-11-06

### Bug Fixes

- **manifest:** Stop recording Go defaults for non-Go projects

## [0.9.12] - 2026-11-06

### Bug Fixes

- **tasks:** Ignore scbake state in every generated project

## [0.9.11] - 2026-11-06

### Bug Fixes

- **cmd:** Fail drift when no manifest exists

## [0.9.10] - 2026-11-06

### Bug Fixes

- **templates:** Emit valid devcontainer and dependabot files

## [0.9.9] - 2026-11-06

### Bug Fixes

- **templates:** Use golangci-lint v2 configuration schema

### Documentation

- **lang:** Correct rust handler template field access

## [0.9.8] - 2026-11-06

### Bug Fixes

- **core:** Stop requiring java for spring scaffolding

## [0.9.7] - 2026-11-06

### Bug Fixes

- **transaction:** Recover interrupted runs on signals and crashes
- **transaction:** Close the journal after each append
- **core:** Persist the manifest before version-control tasks
- **git:** Keep transaction state out of the initial commit
- **git:** Use a glob exclude for transaction state
- **transaction:** Keep committed runs committed after close error
- **recover:** Honor cancellation and signal exit status
- **transaction:** Keep backups after durable record close errors
- **core:** Keep committed projects after journal close errors
- **transaction:** Retain the recovery journal until root removal
- **transaction:** Resolve recovery roots canonically
- **git:** Ignore transaction state in the worktree
- **git:** Create info directory before writing exclude

### Documentation

- **git:** Clarify exclude path lifecycle

### Refactor

- **recover:** Drop redundant dry-run root canonicalization

### Testing

- **cmd:** Make rollback test platform-neutral
- **cmd:** Use discovered root path in rollback test
- **transaction:** Verify rollback restores backups on signal
- **core:** Remove unused nolint directive

## [0.9.6] - 2026-11-06

### Bug Fixes

- **cli:** Check language toolchain before creating the project directory (#155)

## [0.9.5] - 2026-11-06

### Bug Fixes

- **ci:** Pin macOS test runner to macos-26

## [0.9.4] - 2026-11-01

### Bug Fixes

- **templates:** Indent GitHub CI setup steps as sequence items

### Documentation

- Correct rollback, atomicity, and reproducibility claims
- **install:** Correct Go install and dependency requirements
- **compliance:** Use common security wording

## [0.9.3] - 2026-10-27

### Bug Fixes

- **tasks:** Scrub registry tokens from child environments

## [0.9.2] - 2026-10-27

### Bug Fixes

- **registry:** Revalidate cache against version and URL

## [0.9.1] - 2026-10-27

### Bug Fixes

- **templates:** Fill alternate SPDX copyright placeholders

### Continuous Integration

- Attest CI artifacts and lint workflows (#123)

## [0.9.0] - 2026-10-25

### Bug Fixes

- **manifest:** Bound ancestor root discovery to git roots (#122)

### Documentation

- **manifest:** Document real manifest schema and task types (#121)

## [0.8.4] - 2026-10-25

### Bug Fixes

- **schema:** Validate defaults before applying them (#120)

## [0.8.3] - 2026-10-25

### Bug Fixes

- **registry:** Reject tar link entries instead of dropping them (#119)

## [0.8.2] - 2026-10-25

### Bug Fixes

- **lang:** Reject leading-dash go module names (#118)

### Build

- Bump Go toolchain to 1.27.3 (#117)

### Continuous Integration

- **deps:** Bump goreleaser/goreleaser-action from 7.2.3 to 7.3.0 (#109)

### Documentation

- Drop self-evident and duplicated comments (#108)

## [0.8.1] - 2026-10-18

### Bug Fixes

- Create temp and staging paths with unpredictable names (#107)

### Continuous Integration

- **deps:** Bump anchore/sbom-action/download-syft from 0.20.5 to 0.24.3 (#103)
- **deps:** Bump sigstore/cosign-installer from 4.1.0 to 4.1.2 (#104)

### Documentation

- **tasks:** Remove duplicate package comment (#105)
- Deduplicate interface method comments (#106)

## [0.8.0] - 2026-10-11

### Features

- **drift:** Add read-only drift detection and repair (SCB-063) (#99)

## [0.7.0] - 2026-10-11

### Features

- **update:** Add an idempotent update command (SCB-064) (#98)

## [0.6.1] - 2026-10-11

### Bug Fixes

- **cmd:** Validate new flags before creating the project directory

## [0.6.0] - 2026-10-11

### Build

- **deps:** Upgrade the Go toolchain off EOL 1.22

### Continuous Integration

- **deps:** Bump actions/checkout from 4 to 7 (#88)
- Add a govulncheck vulnerability gate
- Pin GitHub Actions to full commit SHAs

### Features

- **release:** Sign releases and publish SBOM and provenance

### Performance

- **transaction:** Make tracked-path membership O(1)

## [0.5.22] - 2026-10-11

### Bug Fixes

- **ci:** Let the release job auto-download the svu toolchain (#89)

### Build

- **deps:** Add Dependabot and bump Go module dependencies

### Continuous Integration

- **deps:** Bump goreleaser/goreleaser-action from 6 to 7
- **deps:** Bump amannn/action-semantic-pull-request from 5 to 6
- **deps:** Bump actions/upload-artifact from 4 to 7
- **deps:** Bump golangci/golangci-lint-action from 7 to 9
- **deps:** Bump actions/setup-go from 5 to 7

### Testing

- Make repo-relative and registry tests portable on macOS and Windows

## [0.5.21] - 2026-10-11

### Bug Fixes

- **git:** Do not run target hooks when scaffolding

## [0.5.20] - 2026-10-11

### Bug Fixes

- **registry:** Validate name segments, contain pull paths, fix precedence

## [0.5.19] - 2026-10-11

### Bug Fixes

- **core:** Validate manifest project fields before rendering

## [0.5.18] - 2026-10-11

### Bug Fixes

- **fileutil:** Make path containment symlink-aware and reject escapes

## [0.5.17] - 2026-10-11

### Bug Fixes

- **ci:** Pin svu to an exact version

## [0.5.16] - 2026-10-11

### Bug Fixes

- **install:** Make checksum verification mandatory and pin docs

## [0.5.15] - 2026-10-11

### Bug Fixes

- **registry:** Constrain cache resolution and verify cached templates

## [0.5.14] - 2026-10-11

### Bug Fixes

- **install:** Fail on download errors instead of downgrading

## [0.5.13] - 2026-10-11

### Bug Fixes

- **schema:** Reject --set keys not declared by a selected schema

## [0.5.12] - 2026-10-11

### Bug Fixes

- **ci:** Pass workflow_dispatch tag via env

## [0.5.11] - 2026-10-11

### Bug Fixes

- **transaction:** Sweep stale transaction dirs and ignore .scbake

## [0.5.10] - 2026-10-10

### Bug Fixes

- **tasks:** Scope managed_files keys by project root

## [0.5.9] - 2026-10-10

### Bug Fixes

- **registry:** Keep download context alive and redact credentials

## [0.5.8] - 2026-10-10

### Bug Fixes

- **tasks:** Track created dirs on rollback and correct the artifact ledger

## [0.5.7] - 2026-10-10

### Bug Fixes

- **tasks:** Make append idempotency line-aware

## [0.5.6] - 2026-10-10

### Bug Fixes

- **transaction:** Accept dot-prefixed names and resolve relative paths against root

## [0.5.5] - 2026-10-10

### Bug Fixes

- **manifest:** Default scbake_version for empty manifests (#67)

## [0.5.4] - 2026-10-10

### Bug Fixes

- **cli:** Register apply and list exactly once (#66)

### Continuous Integration

- Pin the macOS test jobs to an unaffected runner image (#16)

## [0.5.3] - 2026-10-10

### Bug Fixes

- **fileutil:** Reject foreign-absolute paths in SafePath (#17)

### Continuous Integration

- Test on Linux, macOS, and Windows and enforce a coverage gate
- Enforce Conventional Commits on pull requests
- Automate releases with svu, git-cliff, and goreleaser
- Validate pull request titles for squash merges
- Authenticate release pushes with a deploy key (#4)
- **release:** Guard against re-tagging and fix changelog output (#5)
- **release:** Support re-releasing an existing tag (#6)
- **release:** Re-release tags with the current goreleaser config (#7)
- **release:** Keep git state clean during goreleaser re-releases (#8)
- **release:** Use a supported template for the windows executable name (#9)
- **release:** Drop the manual .exe suffix for windows binaries (#10)

### Documentation

- **governance:** Add AI usage policy
- **scope:** Define core scope and extension boundary
- **triage:** Add issue triage guide
- **commit:** Add commit message conventions
- **contributing:** Restructure guide and add maintainer scaffolding
- **releasing:** Correct branch references to master
- **commit:** Note the enforced header length limit
- **contributing:** Require DCO sign-off
- **releasing:** Document the automated release process
- Drop stale version literal from the README

### Miscellaneous Tasks

- **github:** Replace markdown issue templates with issue forms
- **license:** Relicense scbake to Apache-2.0

### Testing

- **tasks:** Skip the POSIX permission test on Windows (#15)

## [0.5.2] - 2026-08-12

### Bug Fixes

- **pkg/tasks:** Route conflict warnings to stderr

## [0.5.1] - 2026-08-12

### Bug Fixes

- **transaction:** Commit must finalize transactions with no backups
- **ci:** Update golangci-lint version to v2.11.4

### Features

- **security:** Implement central fileutil.SafePath helpers and resolve G304/G110 warnings
- **fileutil:** Introduce reusable ExtractTarGz helper and simplify extractTarGz in pull.go

### Refactor

- **tests:** Modularize TestMonorepoGovernance into step helpers
- **core:** Modularize RunApply and executeAndFinalize into pipeline step helpers
- **cmd:** Modularize runNew by extracting bootstrapProjectDir helper
- **tasks:** Introduce WriteManagedFile helper and simplify CreateTemplateTask and LicenseTask
- **tasks:** Extract appendFileContent and trackTaskFile helpers in pkg/tasks
- **cmd:** Replace custom splitOnce with standard strings.SplitN in parseSetFlags
- **templates:** Introduce tasks.BuildTemplateTasks factory to deduplicate handler boilerplate

### Testing

- **testutil:** Consolidate createTarGz test helper into internal/testutil

## [0.5.0] - 2026-08-09

### Bug Fixes

- **security:** Enforce target containment in AppendFileTask and CreateDirTask
- **security:** Correct boundary check in CreateTemplateTask path validation
- **pkg/tasks:** Locate InsertXMLTask targets structurally via encoding/xml token stream
- **pkg/tasks:** Reject undeclared namespace prefixes in ElementPath matching

### Documentation

- Add mermaid diagrams for execution flow and transaction logic

### Features

- Enhance and document native monorepo support

### Styling

- **pkg/tasks:** Gofmt alignment for splice boundary test table

### Testing

- **transaction:** Add priority-band integration tests for execution engine and rollback
- **security:** Add XML parsing boundary, path traversal, and schema fuzz tests

## [0.4.1] - 2026-06-09

### Features

- **schema:** Template input validation with pattern/enum, wire templates to metadata, extend to lang packs

## [0.4.0] - 2026-06-09

### Bug Fixes

- **new:** Correct os.Chdir side-effect and cleanup logic
- **task:** Correct file overwrite logic and implement --force
- **ui:** Unify logging in 'new' command
- **new:** Correct unexported field access idiomatically
- **core:** Make 'apply' robust on empty repositories
- **core:** Fix 'smart' template logic by using future manifest
- **lang/go:** Make Go handler idempotent
- **core:** Prevent duplicate manifest entries
- **git:** Prevent commit failure on a clean repo
- **core:** Correct project name resolution in buildPlan
- **core, lang:** Sanitize project names for Go modules
- **lang/svelte:** Run vite scaffolder from parent directory
- **lang/spring:** Run curl and unzip from parent directory
- **lang/spring:** Use robust Spring Initializr URL
- **lang/spring:** Encode project name and sanitize package for Spring Initializr URL
- **spring:** Correctly handle unzip pathing and consistent chmod execution
- **executor:** Corrected spinner animation
- **main.go.tpl:** Added comment to package for proper linting.
- **template:** Adjusted templates to apply after language packs are applied.
- **svelte_linter:** Linter correctly uses ESLint 9 for newer versions of Svelte.
- **new:** New now correctly allows initialization without a lang for project root setup
- **apply/run:** Improved path logic for Manifest and TargetPath:
- **spring.go:** Moved target directory check to correct position and added an Idempotency check.
- **svelte.go:** Added defensive checks and explicit script setup
- **Dockerfile:** Simplified devcontainer Dockerfile to use standard devcontainer base image
- **Makefile:** Makefile is now more robust and correctly handles languages
- **pom_snippet:** Added explicit checkstyle.xml location
- **cmd/apply:** Resolve linting issues in applyCmd
- **cmd/list:** Resolve linting issues in listCmd
- **cmd/new:** Resolve multiple linting issues
- **cmd/root:** Resolve linting issues in rootCmd
- **core/executor:** Resolve mnd and package-comments
- **manifest/io:** Resolve errcheck and revive warnings
- **internal/pkgs:** Add missing package comments to core modules
- **types/priority:** Resolve revive warnings and naming conflicts
- **lang:** Resolve all language handler revive warnings
- **templates:** Resolve all template handler revive warnings
- **git/checks:** Resolve noctx, nilerr, and revive warnings
- **types/priority:** Add comments for constants
- **perms:** Resolve structural var-naming warnings
- **git:** Reset to savepoint tag instead of HEAD during rollback
- **tests:** Refactor git integration tests for linter compliance
- Ci.yml moved to correct directory
- **config:** Remove deprecated keys causing golangci-lint failure
- **config:** Remove version key causing golangci-lint failure
- **test:** Configure Git identity in TestMain to fix commit failure
- Handle errors for git config in TestMain to satisfy errcheck
- **git:** Set local user identity in unit tests to resolve HEAD failure
- Corrected linting issue
- Changed branch name to master to reflect repository structure
- **transaction/util.go:** Moved a linter comment for clarity
- Resolve path traversal errors and isolate integration tests
- **git_test:** Isolate git identity using environment variables
- **.golangci.yml:** Add version field for golangci-lint v2 compatibility
- **pkg/templates/maven_linter:** Integrate plugin into pom.xml
- **pkg/lang,pkg/templates:** Add mutex protection to handler registries
- **internal/ui:** Add mutex protection to spinner goroutine access
- **internal/ui:** Synchronize output to prevent concurrent write corruption
- **internal/core:** Add timeout context to prevent indefinite hanging
- **pkg/tasks:** Optimize memory allocations in insertXMLElement
- **internal/types:** Change priority initialization panic to error return
- **internal/manifest:** Log cleanup errors instead of swallowing them
- **internal/core:** Validate and warn on empty handler results
- **internal/types:** Implement proper deep copy for manifest
- **internal/ui:** Prevent goroutine leaks in spinner with context timeout
- **internal/manifest:** Implement optimistic locking to detect concurrent modifications
- **deps:** Bump Go toolchain to 1.22.11 to address stdlib CVEs
- Remove unused nolint directives
- **test:** Update CreateTemplateTask test for state-aware reconciliation
- Restore nolint:cyclop for executeAndFinalize after state-aware changes
- Update example rust handler to match new GetTasks signature
- Resolve templates from nested registry cache directories

### Build

- Add gitignore for binaries and artifacts

### Continuous Integration

- Add test and build pipeline
- Update golangci-lint to v2.11 for version field compatibility
- Upgrade golangci-lint to v2.11 with proper v2 configuration

### Documentation

- **project:** Add community health files
- **README.md:** Update README to reflect codebase
- Update for InsertXMLTask and Maven Linter fix
- Document --conflict-strategy flag in README

### Features

- Add initial CLI structure with Cobra
- Define core project types
- Implement global flags
- **task:** Implement 'ExecCommand' task primitive
- Implement 'Plan' executor (core logic)
- **core:** Add Git pre-flight safety checks
- **core:** Implement Git snapshot and rollback
- **core:** Implement Git commit on success
- **apply:** Wire core 'apply' command lifecycle
- Add pre-flight check for external binaries
- **task:** Implement 'CreateTemplate' task primitive
- **lang:** Add 'go' language handler
- **apply:** Connect 'apply --lang' to language handlers
- Implement 'scbake.toml' manifest logic
- **apply:** Update 'apply' to be manifest-aware
- **task:** Make templates 'smart' (context-aware)
- **template:** Add 'makefile' synthesis template
- **apply:** Connect 'apply --with' to tooling templates
- **apply:** Implement path-scoped application
- **new:** Implement 'new' command wrapper
- **list:** Implement 'list' subcommands
- **ui:** Add simple, library-free spinners
- **ui:** Refine step-by-step logging
- **lang/svelte:** Add Svelte handler implementation
- **core:** Register Svelte and add pre-flight checks
- **lang/spring:** Add Spring Boot handler implementation
- **core:** Register Spring and add pre-flight checks
- **spring:** Add CreateDirTask and ensure target directory exists before Spring project setup
- **template:** Add 'ci_github' template for GitHub Actions
- **template:** Add 'editorconfig' template
- **template:** Add 'go_linter' template
- **template:** Add 'maven_linter' template
- **template:** Add 'svelte_linter' template
- **template:** Add 'devcontainer' template
- **devcontainer:** Improved devcontainer.json structure for better DX
- **golangci template:** Improved template quality
- Add priority band system and update language/template handlers
- **README:** Added readme file
- **ci:** Finalize CI pipeline and enable manual run
- **transaction:** Add atomic filesystem transaction manager with rollback and tests
- **manifest:** Implement recursive root discovery and atomic save logic
- **tasks:** Wire transaction manager into task execution
- **core:** Replace git dependency with native transaction engine
- **templates:** Add git version control template
- **templates/git:** Enforce deterministic version control lifecycle
- **pkg/tasks:** Add InsertXMLTask for XML file modifications
- **release:** V0.0.1 release with artifact publishing and documentation
- **install.sh:** Add cross-platform installer script
- Add community and compliance governance templates
- Add governance compliance features (v0.1.0)
- Implement state-aware reconciliation and conflict strategies
- Add state-aware reconciliation and conflict strategies (v0.2.0)
- Implement template overrides (BYOT) mechanism
- Add BYOT template overrides mechanism (v0.3.0)
- Add private template registry system
- **private-registry:** Add auth, versioning, subdirectory, and template validation
- Enable remote registry overrides for surgical snippets

### Miscellaneous Tasks

- Remove redundant pathing logic and unify Spring execution environment
- **go.go:** Documentation and code housekeeping
- **lint:** Add golangci-lint configuration
- **License:** Added license text
- **tasks:** Suppress false positive gosec linter errors
- **legal:** Add GPL-3.0-or-later SPDX headers to configurations
- **lang:** Align registry behavior with template registry
- Bump version from v0.0.1 to v0.1.0
- Bump version from v0.1.0 to v0.2.0
- Bump version from v0.2.0 to v0.3.0

### Performance

- **pkg/tasks:** Optimize XML operations and add comprehensive tests

### Refactor

- **lang:** Make handlers path-aware
- **core:** Consolidate manifest save operation
- **core:** Remove unused manifest parameter from buildPlan
- Remove internal comments and deprecated fields
- **cmd/list:** Decouple list command from hardcoded resources
- **core/run:** Reduce complexity and clean up linting issues
- **tasks/create_template:** Reduce complexity and improve pre-checks
- **templates:** Standardize handler instantiation
- Fully replace Git-based atomicity with custom FS transaction manager
- Centralize file markers and permissions in fileutil
- **ui,core,cmd:** Decouple terminal presentation from execution engine

### Testing

- **util:** Add unit tests for module name sanitization
- **types:** Add concurrency-safe priority sequence tests
- **manifest:** Add load and save persistence tests
- **git:** Add integration suite and fix error propagation
- **tasks:** Add unit tests for exec command task
- **tasks:** Add unit tests for directory creation
- **tasks:** Add unit tests for template creation logic and security checks
- Add integration suite and fix pathing in 'new' command
- **lang/go:** Validate task planning and priority safety
- **lang/spring:** Validate initialization sequence and priority bands
- **lang/svelte:** Validate bootstrap flow and priority bands
- **template/ci-github:** Validate workflow path and CI priority band
- **template/devcontainer:** Enforce structural integrity and deterministic sequencing
- **template/editorconfig:** Enforce deterministic config band placement
- **template/go-linter:** Enforce deterministic linter band placement
- **template/svelte-linter:** Enforce strict priority sequencing and structural integrity
- **template/makefile:** Enforce deterministic build system placement
- **maven_linter:** Add integration and edge case tests
- Expand execution path coverage for governance features
- Expand execution path coverage for state-aware reconciliation
- Expand execution path coverage for BYOT template overrides

### Report

- **docs:** Deduplicate package headers into single doc files

