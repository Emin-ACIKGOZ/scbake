# Release Process

scbake releases are **automated**. You do not hand-write versions or tags. Merging a
release-worthy commit to `master` triggers the [Release workflow](workflows/release.yml),
which computes the next version, prepares `CHANGELOG.md`, waits for CI on the exact
commit, builds a **draft** release, verifies it, and only then publishes it.

## Version model

Versions are derived from [Conventional Commits](docs/COMMIT_MESSAGES.md) via
[`svu`](https://github.com/caarlos0/svu):

| Commit | Release |
| :----- | :------ |
| `fix:`, `perf:` | patch |
| `feat:` | minor |
| `!` / `BREAKING CHANGE:` | **minor** while `0.x` (see `.svu.yml` `v0: true`) |
| `docs:`, `chore:`, `ci:`, `test:`, `style:`, `refactor:`, `build:` | none |

The **git tag is the single source of truth**. The binary version is injected at build
time (`-X scbake/cmd.version={{ .Tag }}`); the code no longer hard-codes a version. At
`1.0`, revisit `.svu.yml` so breaking changes bump the major version.

## What triggers a release

- A push or merge to `master` that contains at least one release-worthy commit since the
  last tag.
- Manually, via **Actions → Release → Run workflow** (`workflow_dispatch`) from
  `master`. The workflow rejects runs from any other ref so the signing and
  attestation identity stays pinned to `refs/heads/master`.

If there are no release-worthy commits, the workflow exits without releasing.

## Pipeline

1. `svu next` computes the next version from the git history. On a manual
   re-release, the `tag` input selects the existing tag instead. A prepared release
   commit pushed by the previous run (see step 3) is detected by its
   `chore(release): vX.Y.Z` subject and `Release-Prepared: true` trailer.
2. [gitleaks](https://github.com/gitleaks/gitleaks) scans the repository and its
   history for secrets (see [SECURITY.md](SECURITY.md#secret-scanning)). CI runs
   the same scan, so the CI gate below also covers it.
3. For automatic releases that need a changelog update, [`git-cliff`](https://git-cliff.org)
   regenerates `CHANGELOG.md`, commits it (`chore(release): vX.Y.Z` with
   `Release-Prepared: true`), pushes it to `master`, and stops. That push triggers
   the next Release run with `GITHUB_SHA` equal to the built commit (concurrency
   serializes runs on `master`). If there are no changelog changes, the current
   run continues because `HEAD` already equals `GITHUB_SHA`.
4. The build run verifies that no release already exists for the tag, creates the
   annotated tag locally (manual tags already exist), and waits for the `ci.yml`
   workflow to succeed for `git rev-parse HEAD` — the prepared commit, current
   commit, or tag commit for a manual re-release — not merely the workflow's
   incoming `GITHUB_SHA`. The tag is pushed only after CI succeeds; a failed,
   cancelled, or missing CI run fails the release.
5. [GoReleaser](https://goreleaser.com) cross-builds `linux`/`darwin`/`windows` ×
   `amd64`/`arm64`, produces and signs the assets below, uploads them to a
   **draft** GitHub Release (`release.draft: true`), and leaves it unpublished.
6. Before publication, the workflow runs `govulncheck -mode=binary` on the built
   `linux/amd64` and `windows/amd64` binaries, `cosign verify-blob` on
   `SHA256SUMS`, attests build provenance for every release asset, and verifies
   each subject with `gh attestation verify` pinned to the signer workflow, ref,
   and expected source digest.
7. Only after every check passes does `Publish verified release` run
   `.github/scripts/publish-release.sh` against the exact draft release ID
   recorded by this run (`gh api --method PATCH ... draft=false`). Automatic
   stable releases are marked latest (`make_latest=true`); prereleases are not.
   A manual tag re-release is marked latest only when its version is at least the
   current latest stable release, so re-releasing an **older stable** tag leaves
   the existing `latest` pointer intact (`make_latest=false`).
8. On failure, `Clean up failed release` runs
   `.github/scripts/release-cleanup.sh` only if preflight passed. It deletes only
   the exact draft release ID recorded for this run while it is still a draft,
   and deletes an automatic tag only when this run successfully pushed it, it
   still points at the built commit, and no published release remains. It never
   deletes a pre-existing draft or an externally created tag; no public release
   is created before verification succeeds.

## Asset contract

These names are **required by `install.sh`** and the README install one-liner. Do not
change them without updating `install.sh` and `README.md`:

- Binaries: `scbake-<os>-<arch>` (`scbake-windows-<arch>.exe` on Windows).
- Checksums: a file named exactly `SHA256SUMS`.
- SBOMs: `scbake_<version>_<os>_<arch>.sbom.json` on every target (GoReleaser
  uses the `scbake` binary name even for Windows), SPDX JSON via Syft.
- Signature: `SHA256SUMS.sigstore.json`, a keyless cosign (Sigstore) bundle over
  `SHA256SUMS`. Built-provenance attestations are stored on the repository.

The workflow attests and then verifies `dist/scbake_*/scbake*` (the six
binaries), `dist/*.sbom.json` (the six SBOMs), `dist/SHA256SUMS`,
`dist/SHA256SUMS.sigstore.json`, and `install.sh` — that is, every published
release asset.

Because the signature covers the checksum file and the checksum file lists every
binary and `install.sh`, a valid signature authenticates all of them. The
signing OIDC identity is this workflow on the ref that triggered the run
(`…/.github/workflows/release.yml@refs/heads/master` for the normal `master`
push and for `workflow_dispatch` runs, which default to `master`). **Run a
manual dispatch from `master`** (passing the tag as the `tag` input): running
the workflow from a tag changes the identity to `@refs/tags/<tag>`, which
`install.sh`'s pinned identity will not accept. See
[docs/INSTALLING.md](../docs/INSTALLING.md#verifying-a-release) for the exact
verification commands.

## Verifying a published release

After a release is published, download its assets and run the same checks the workflow
runs, from a clean temporary directory. The block is wrapped in a subshell with
`set -euo pipefail`; every failing command, including an attestation iteration,
aborts the verification.

```sh
(
set -euo pipefail
TAG=vX.Y.Z
REPO=Emin-ACIKGOZ/scbake
# SOURCE_DIGEST is the commit recorded in build provenance. For automatic releases
# this is the release tag commit (`git rev-parse "${TAG}^{commit}"` in a clone);
# for manual tag re-releases it is the workflow run's GITHUB_SHA on master.
SOURCE_DIGEST="${SOURCE_DIGEST:?set SOURCE_DIGEST to the recorded provenance commit}"

gh release download "$TAG" --repo "$REPO" --dir "release-${TAG}"
cd "release-${TAG}"

# 1. Verify the SHA256SUMS signature against this repository's release workflow.
cosign verify-blob \
  --bundle SHA256SUMS.sigstore.json \
  --certificate-identity "https://github.com/${REPO}/.github/workflows/release.yml@refs/heads/master" \
  --certificate-oidc-issuer "https://token.actions.githubusercontent.com" \
  SHA256SUMS

# 2. Verify every downloaded binary and install.sh against SHA256SUMS.
sha256sum --check --ignore-missing SHA256SUMS
# macOS: shasum -a 256 -c SHA256SUMS

# 3. Verify build provenance for every attested asset.
for file in \
  scbake-linux-amd64 scbake-linux-arm64 \
  scbake-darwin-amd64 scbake-darwin-arm64 \
  scbake-windows-amd64.exe scbake-windows-arm64.exe \
  scbake_*.sbom.json \
  SHA256SUMS SHA256SUMS.sigstore.json install.sh; do
  gh attestation verify "$file" \
    --repo "$REPO" \
    --signer-workflow "${REPO}/.github/workflows/release.yml" \
    --source-ref refs/heads/master \
    --source-digest "${SOURCE_DIGEST}" || exit 1
done
)
```

`install.sh` performs the equivalent cosign check for a pinned install when `cosign`
is available; set `SCBAKE_REQUIRE_SIGNATURE=1` to require it.

## Guardrails

- `master` is protected: changes land through a pull request; commit messages are
  checked by `commitlint`; the PR title is checked (squash merges make the title the
  released commit).
- The release job **pushes a commit and a tag** to the protected `master` branch. It
  authenticates with a dedicated **deploy key** (`RELEASE_DEPLOY_KEY` secret) that is a
  bypass actor on the `master protection` ruleset. `GITHUB_TOKEN` cannot push to a
  protected branch, and GitHub Actions cannot be a ruleset bypass actor on a
  user-owned repository. Human contributors must use pull requests.

## Repository setup (one-time, already applied)

This repository relies on the following GitHub configuration:

- **Ruleset** `master protection` (branch target `refs/heads/master`): requires a pull
  request and the `Lint`, `Coverage gate`, `Commit messages`, and `PR title` status
  checks; blocks force-pushes and deletions. A **deploy key** is the sole bypass actor.
- **Deploy key** `scbake release bot` (write access) + `RELEASE_DEPLOY_KEY` secret.
- **Private vulnerability reporting** enabled; **Discussions** enabled.
- **Labels** for triage (see [docs/TRIAGE.md](../docs/TRIAGE.md)).

## Correcting a bad release

If the wrong version was tagged or released:

1. Delete the release and tag:
   ```sh
   gh release delete vX.Y.Z --yes
   git push origin --delete vX.Y.Z
   ```
2. Fix the cause. If the tag was not yet consumed by users, you may amend history;
   otherwise add a corrective commit (`fix:` or `revert:`).
3. Re-run the Release workflow (or push a new release-worthy commit).

Never rewrite or delete a tag that downstream users may already depend on. Prefer a
follow-up patch release.

## Re-releasing an existing tag

To rebuild and re-publish the assets for an existing tag (for example, after a transient
failure or to add missing assets), delete any existing release first, then run the
workflow manually with the tag:

```sh
gh release delete vX.Y.Z --yes
gh workflow run release.yml -f tag=vX.Y.Z
```

The workflow refuses to run if a release for that tag already exists. It checks out the
tag, skips changelog preparation and tag creation, verifies that CI succeeded for the
checked-out tag commit, and runs GoReleaser to build a fresh draft release, which is
verified before publication. The dispatch must run from `master`; the `tag` input
selects the tag, rather than dispatching the workflow from the tag ref.

For a manual tag re-release, `actions/attest-build-provenance` records the workflow
run's `GITHUB_SHA` (the `master` tip that dispatched the run), not the older tag
commit. The exact built commit is verified by the CI gate and the checked-out tag; the
provenance source digest is verified against that workflow-run commit. Manual
re-releases never delete the pre-existing tag on failure. They delete the unpublished
draft release once `Record draft release` has recorded its ID; a failure before that
step can leave an unpublished orphan draft that blocks preflight retries until it is
removed manually.

Re-releasing an **older stable** tag (for example `v0.16.31` while `v0.16.32` is
current) is published with `make_latest=false`, so the repository's `latest` release
and the version served by the README installer remain the newer release. Only an
automatic stable release or a manual re-release whose version is at least the current
latest stable release sets `make_latest=true`. Tags are validated as strict SemVer
2.0.0 (leading `v`; no leading-zero numeric core or prerelease identifiers, and no
empty dot-separated identifiers; build metadata identifiers may have leading zeros),
and comparison follows SemVer precedence with build metadata ignored. If the
repository has no published full release yet, the manual stable release is eligible
to become latest.

## Failure cleanup and cancellation

The workflow's `Clean up failed release` step runs
`.github/scripts/release-cleanup.sh` only when preflight succeeded and a later step
failed. It is deliberately resource-scoped:

- It deletes only the exact draft release ID recorded by `Record draft release` for
  this run, and only if that release is still a draft. A pre-existing draft that
  caused preflight to fail is never touched, and a release that became published
  during an ambiguous publish failure is left intact with its tag.
- It deletes an automatic tag only when `Push release tag` succeeded in this run, the
  remote tag still points to the built commit, and no published release remains for
  that tag. A failed or conflicting tag push, an externally modified tag, or a manual
  re-release tag is never deleted.
- If GoReleaser fails after creating a draft but before `Record draft release`
  captures its ID, or if `Record draft release` itself fails, no release ID is
  recorded and the unpublished draft is left for manual cleanup. It does not become
  public, but it blocks a preflight retry until removed with
  `gh release delete vX.Y.Z --yes`.

If a run is cancelled, times out before cleanup, or the runner crashes, delete any
leftover draft release and, for an automatic release that never published, the tag:

```sh
gh release list --repo Emin-ACIKGOZ/scbake --limit 100
gh release delete vX.Y.Z --repo Emin-ACIKGOZ/scbake --yes
git push origin --delete vX.Y.Z   # only if this tag was created for an unpublished release
```

If a release was already published and is later found bad, revoke it by deleting
the release/tag before consumers depend on it, or publish a follow-up patch release
and never rewrite tags users may already have; see
[Correcting a bad release](#correcting-a-bad-release).

## Pre-merge checklist (release-triggering PRs)

- [ ] CI is green (lint, cross-platform tests, coverage, secret scan).
- [ ] Commit messages and the PR title conform to Conventional Commits.
- [ ] If the manifest or CLI changed and breaks users, the breaking change is called out.

## Permissions and secrets

- The workflow uses the default `GITHUB_TOKEN` with `contents: write` and
  `actions: read` (to query the CI run for the exact commit being released).
- `id-token: write` lets cosign and the attestation action mint a short-lived
  Sigstore signing certificate from GitHub's OIDC issuer.
- `attestations: write` stores the SLSA build-provenance attestations.
- No external secrets or signing keys are required: signing is **keyless**
  (Sigstore Fulcio/Rekor), so there is no long-lived key to leak or rotate.

## Residual risk

- **Same-runner verification.** `cosign verify-blob`, `gh attestation verify`, and
  `govulncheck -mode=binary` run in the same release job that built and signed the
  artifacts. They catch misconfiguration, wrong identities, and vulnerable binaries,
  but a **compromised runner** (or release credentials) could forge both the artifacts
  and the checks. Stronger isolation would require a separately trusted verifier or
  SLSA level 3.
- **Manual tag re-release provenance source digest.** For a manual tag re-release,
  build provenance records the workflow run's `GITHUB_SHA` (the `master` tip at
  dispatch), not the checked-out tag commit. The CI gate still verifies the exact tag
  commit, and the workflow verifies provenance against the actual workflow-run source
  digest; normal automatic releases have `GITHUB_SHA == HEAD` and verify
  `--source-digest "$(git rev-parse HEAD)"`.
- **Cancellation or runner failure cleanup.** Failure cleanup is best-effort in the
  workflow; a cancelled run or runner failure can leave an unpublished draft release
  or an automatic release tag behind. They must be removed manually using the
  commands above; no public release or `latest` pointer is created until verification
  succeeds.
- **Deploy-key push triggers CI.** Automatic releases rely on the deploy-key push of
  the prepared changelog commit to `master` triggering a `ci.yml` push run for that
  exact commit. If no successful run appears within one hour, the gate fails closed.

## Related

- [docs/COMMIT_MESSAGES.md](../docs/COMMIT_MESSAGES.md) — commit conventions.
- [docs/SCOPE.md](../docs/SCOPE.md) — what belongs in core.
- [RELEASING.md](RELEASING.md) — this document.
