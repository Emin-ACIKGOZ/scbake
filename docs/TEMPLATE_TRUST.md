# Template Trust, Registry Pinning, and Verification

scbake templates are **arbitrary output by design**. Applying a template can
write build scripts, CI workflows, container definitions, linters, and source
files whose generated content may execute later when you build, lint, or run CI.
scbake is not a sandbox and does not inspect the semantics of generated files.

This document records what scbake verifies, how registry trust is pinned, what
it warns about, and the accepted residual risk for template/registry trust. It is
the reference for issue #41 and covers the template/registry trust boundary.

## Trust tiers

Template files resolve through the chain **local override → configured registry
cache → embedded default**. Each tier has a different trust basis:

| Tier | Source | Trust basis |
| :--- | :----- | :---------- |
| Built-in | Compiled into the scbake binary | Trust in the scbake binary/release you installed |
| Local override | `--template-dir` / `SCBAKE_TEMPLATE_DIR` | Local files you explicitly selected; scbake does not hash, sign, or verify them |
| Registry | Pulled archive in the local cache | Only registries configured in `registries.json` participate, and cached content must match the trusted per-template SHA-256 pin stored in that config (not cache-local metadata) |

Registries can override files of built-in templates and language packs, but
they cannot add new template or language names. Removing a registry from
`registries.json` disables its cached content; `template registry remove` also
deletes its cache.

## Trusted pins

Every registry template override requires a **trusted SHA-256 tree digest**
before it can be pulled into the cache or rendered. The digest is computed over
the extracted template tree (`hashTree`): regular files only, sorted
slash-normalized relative paths, with length-framed path and content records.
Symlinks and other non-regular entries make hashing fail closed. A trusted
template publisher can compute the same value from a trusted template checkout
with `scbake template digest <dir>`; the input must be a real non-empty
directory containing at least one regular file at any depth, so regular files,
empty directories, missing paths, and symlink inputs are rejected rather than
producing unusable digests. Pull-time template validation uses the same recursive
regular-file/symlink walk, so deeply nested template layouts accepted by digest
computation are also accepted by pull.

The trusted pin lives in the user registry config (`registries.json`, normally
mode `0600`), outside the template cache. There are three supported ways to
supply or change it out of band:

1. Preconfigure it when adding the registry:
   ```sh
   scbake template registry add team https://templates.example/team \
     --pin makefile=<sha256>
   ```
   `--pin template=<sha256>` is repeatable for multiple templates.
2. Bootstrap it on the first verified pull:
   ```sh
   scbake template pull makefile --registry team --sha256 <sha256>
   ```
   The extracted tree is verified against `<sha256>` before caching and before
   the pin is persisted in `registries.json`.
3. Rotate it explicitly:
   ```sh
   scbake template pin makefile --registry team --sha256 <new-sha256>
   ```
   Passing a different `--sha256` to `template pull` while a pin is already
   configured fails; pulls never silently replace an existing pin.

A pull with no configured pin and no `--sha256` fails before making a network
request and explains these bootstrap options. Pins use lowercase 64-character
hexadecimal SHA-256 digests; invalid pins fail config load, add, pin, and pull
operations. `template pull --dry-run` performs no network request and writes
nothing to config or cache; when a real cached hit or fresh pull would persist a
newly supplied `--sha256` pin in `registries.json`, the preview adds a
`Would pin template ...` line. A matching stored pin, conflicting pin, or source
mismatch does not advertise a pin write.

## What is verified on pull

`scbake template pull` extracts the downloaded archive into a staging directory
without executing its contents. Before the staged tree is promoted into the
cache or a manifest is recorded, scbake:

1. Computes the deterministic SHA-256 over the staged extracted tree.
2. Compares it to the trusted pin (stored config pin or explicit `--sha256`).
3. On mismatch, refuses the pull with the actual and expected digests and
   leaves any existing trusted cache, manifest, and pin untouched.
4. On match, atomically installs a first pin when one was supplied with
   `--sha256`, swaps the verified tree into the cache, and records a sibling
   `<cache>/<registry>/<template>.manifest.json` containing the template name,
   tree hash, configured version, and a hash of the download URL. First-pin
   installation re-checks under the config lock that the registry still has the
   same URL, version, and subdirectory and that no concurrent rotation or first
   pull has installed a different pin; conflicts fail instead of overwriting.

The sibling manifest is cache-local provenance, not the trust root. On later
pulls, a cache entry is reused only when its manifest identity, version,
download source, tree hash, and trusted pin all match; a version or URL change
or missing provenance forces a re-download (and that download still has to match
the trusted pin).

## What is verified on use

Before a cached template file is used, resolution:

1. Requires the registry to be configured in `registries.json` with a valid
   per-template pin and to be a safe, real cache directory (symlinked registries
   and unconfigured cache directories are ignored).
2. Reads the sibling manifest once and requires its template `name`, configured
   `version`, and download-source key to match the configured registry (a URL or
   version change makes old cached content inert until it is re-pulled).
3. Recomputes the cached tree hash and requires it to equal both the manifest's
   pinned hash and the trusted pin from `registries.json`.
4. Rejects missing, malformed, mismatched, or unpinned manifests, empty trees,
   non-regular entries, and files outside the verified template directory;
   resolution then falls through to the embedded default (or local override),
   never rendering the unverified cache content.
5. Checks path containment before returning the cached file path.

Because the trusted pin is stored outside the cache, an actor who can rewrite
both the cached tree and its sibling manifest still cannot make the forged tree
resolve under the configured pin. A pin rotation, registry URL change, or
version change invalidates existing cache content immediately; re-pull after a
trusted source change to replace it. Legacy unpinned cache entries are inert and
must be re-pulled with a pin.

## Build-file override warnings

When a **pinned registry** override supplies a build-sensitive template whose
bytes differ from the embedded default, scbake prints a warning to stderr while
applying, updating, repairing, or previewing the change. The warning names the
registry, template, and output file and reminds you to review the generated file
before building or running CI.

Warnings are emitted centrally by template resolution, so they also cover custom
handlers that resolve templates directly instead of using `CreateTemplateTask`.
Build-sensitive classification covers common build, CI, container, and
executable tooling configuration, including Makefiles and `Makefile.in`,
`pom.xml` and its injected Maven plugin snippet, GitHub Actions workflows,
Dependabot and other CI configuration, `Dockerfile` / `Dockerfile.*` /
`devcontainer.json`, ESLint and golangci-lint configuration, Checkstyle
configuration, and common build manifests such as `Cargo.toml`, `go.mod`,
`meson.build`, `BUILD`/`BUILD.bazel`, `MODULE.bazel`, `WORKSPACE`,
`package.json`, Gradle, Ant, SBT, and CMake files.

The warning is advisory, not a block, and does not validate semantics. No
warning is emitted when the registry content matches the embedded template, when
the template is not build-sensitive (for example `.editorconfig` or community
documentation), when a local `--template-dir` override wins, or when the
built-in default is used.

## Accepted residual risk

The following limits are explicit and accepted for the current design:

- **The first pin is a trust decision.** A pin proves that pulled content is
  byte-for-byte the tree you pinned; it does not prove the publisher is honest or
  that the content is safe. Obtain the digest through a trusted out-of-band
  channel (signed release notes, a trusted checkout, or an approved internal
  source). If you pin a malicious digest, that content is accepted. scbake does
  **not** enforce transport security: the registry URL scheme is not validated,
  HTTP is accepted (tests use loopback HTTP), Go's default redirect policy
  applies (including possible downgrade/cross-host redirects), and there is no
  custom TLS-minimum or proxy policy. Use HTTPS and trusted network controls
  yourself; scbake does not implement detached archive signatures, registry
  PKI, or key management.
- **The pin store is the trust root.** Pins live in user-writable
  `registries.json` (`0600` by default) rather than beside the cache. This
  protects against cache tampering or a compromised cache directory, but an
  actor or process that can already modify your user config, environment, CLI
  flags, or binaries with your user's permissions can change the pin as well.
  Stronger isolation requires a separate OS account, read-only managed config,
  or signed policy/key management outside the current product decision.
- **Archive extraction limits are partial.** Pull extraction rejects symlinks,
  hardlinks, devices, FIFOs, and escaping paths and applies a per-entry size cap,
  but tar extraction can silently truncate an entry at that cap and has no
  aggregate decompressed/entry-count/depth/ratio limit. Zip tracking in
  `ExecCommandTask` validates entry names/paths only and trusts external
  `unzip`.
- **No semantic template validation.** XML well-formedness and template syntax
  are checked, but scbake does not reason about Maven executions/goals, CI
  commands, package scripts, container images, or other downstream execution
  behavior. Templates are arbitrary output by design.
- **Local overrides are unverified.** `--template-dir` content is trusted local
  input; it is intentionally exempt from registry pin verification and build-file
  override warnings.
- **Downstream execution is outside scbake.** Running `mvn`, `make`, CI
  workflows, npm lifecycle scripts, or container builds happens later under your
  control and environment.
