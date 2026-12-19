// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readReleaseWorkflow(t *testing.T) (string, []string) {
	t.Helper()

	root := moduleRoot(t)
	path := filepath.Join(root, ".github", "workflows", "release.yml")
	data, err := os.ReadFile(path) //nolint:gosec // fixed path under the module root
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return path, strings.Split(string(data), "\n")
}

func releaseStepBlock(t *testing.T, path string, lines []string, name string) []string {
	t.Helper()

	block := yamlBlock(lines, "      - name: "+name)
	if len(block) == 0 {
		t.Fatalf("%s: release workflow has no %q step", path, name)
	}
	return block
}

func releaseStepRun(t *testing.T, path string, lines []string, name string) string {
	t.Helper()

	block := releaseStepBlock(t, path, lines, name)
	return strings.Join(collectRunBlocks(block), "\n")
}

func requireContains(t *testing.T, label, content string, wants ...string) {
	t.Helper()

	for _, want := range wants {
		if !strings.Contains(content, want) {
			t.Errorf("%s must contain %q; got:\n%s", label, want, content)
		}
	}
}

func assertStepOrder(t *testing.T, path string, lines []string, steps ...string) {
	t.Helper()

	prevAt := -1
	prevName := ""
	for _, name := range steps {
		at := blockStart(lines, "      - name: "+name)
		if at < 0 {
			t.Fatalf("%s: missing step %q", path, name)
		}
		if prevAt >= 0 && at <= prevAt {
			t.Errorf("%s: step %q must come after %q", path, name, prevName)
		}
		prevAt, prevName = at, name
	}
}

// TestReleaseWorkflowGatesOnExactSHACI is a regression guard for issue #248:
// the release must wait for CI to succeed on the commit actually checked out
// and built (after the changelog/tag step, or the tag commit on a manual
// re-release), not merely the workflow's incoming GITHUB_SHA. The tag push and
// GoReleaser must come after that gate.
func TestReleaseWorkflowGatesOnExactSHACI(t *testing.T) {
	path, lines := readReleaseWorkflow(t)

	gate := releaseStepRun(t, path, lines, "Verify CI passed for checked-out commit")
	requireContains(t, path+" CI gate", gate,
		"wait-for-ci.sh",
		"git rev-parse HEAD",
	)
	root := moduleRoot(t)
	script, err := os.ReadFile(filepath.Join(root, ".github", "scripts", "wait-for-ci.sh")) //nolint:gosec // fixed path under the module root
	if err != nil {
		t.Fatalf("read wait-for-ci.sh: %v", err)
	}
	requireContains(t, "wait-for-ci.sh", string(script),
		"actions/workflows/ci.yml/runs",
		"head_sha=${sha}",
		"conclusion",
		"success",
	)
	if strings.Contains(gate, "${GITHUB_SHA") || strings.Contains(gate, "$GITHUB_SHA") {
		t.Errorf("%s: CI gate must verify git HEAD, not the workflow's incoming GITHUB_SHA:\n%s", path, gate)
	}
	if !hasLine(yamlBlock(lines, "permissions:"), "actions: read") {
		t.Errorf("%s: workflow permissions must grant actions: read so the job can query CI runs", path)
	}
	requireContains(t, path, strings.Join(lines, "\n"), `GH_TOKEN: ${{ secrets.GITHUB_TOKEN }}`)

	assertStepOrder(t, path, lines,
		"Prepare changelog commit",
		"Verify release does not already exist",
		"Tag release commit",
		"Verify CI passed for checked-out commit",
		"Push release tag",
		"Prepare GoReleaser config",
		"Run GoReleaser",
	)

	tagPush := releaseStepRun(t, path, lines, "Push release tag")
	requireContains(t, path+" tag push", tagPush, "git push origin")
	commit := releaseStepRun(t, path, lines, "Prepare changelog commit")
	requireContains(t, path+" changelog commit", commit, "git push origin HEAD")
	if strings.Contains(commit, `git push origin "${VERSION}"`) || strings.Contains(commit, "git push origin ${{ steps.version.outputs.version }}") {
		t.Errorf("%s: changelog step must not push the release tag before the CI gate", path)
	}
}

// TestReleaseWorkflowConfiguresGitIdentity guards against a prepared-release
// run skipping "Prepare changelog commit" and then failing to create the
// annotated tag because no committer identity is configured. actions/checkout
// docs configure the GitHub Actions bot identity explicitly before git commit;
// annotated tags require the same user.name/user.email identity.
func TestReleaseWorkflowConfiguresGitIdentity(t *testing.T) {
	path, lines := readReleaseWorkflow(t)

	identity := releaseStepRun(t, path, lines, "Configure git identity")
	requireContains(t, path+" git identity", identity,
		`git config user.name "github-actions[bot]"`,
		`git config user.email "41898282+github-actions[bot]@users.noreply.github.com"`,
	)
	if hasKey(releaseStepBlock(t, path, lines, "Configure git identity"), "if") {
		t.Errorf("%s: git identity must be configured unconditionally so prepared-release runs can tag", path)
	}
	assertStepOrder(t, path, lines,
		"Checkout",
		"Configure git identity",
		"Prepare changelog commit",
		"Tag release commit",
	)
}

// TestReleaseWorkflowRunsBinaryGovulncheck is a regression guard for issue
// #248: source-only govulncheck is not enough; the built release binaries must
// be scanned in binary mode for at least linux/amd64 and windows/amd64.
func TestReleaseWorkflowRunsBinaryGovulncheck(t *testing.T) {
	path, lines := readReleaseWorkflow(t)

	scan := releaseStepRun(t, path, lines, "Scan release binaries for known vulnerabilities")
	requireContains(t, path+" binary scan", scan,
		"govulncheck -mode=binary",
		"dist/scbake_linux_amd64_*/scbake",
		"dist/scbake_windows_amd64_*/scbake.exe",
	)

	install := releaseStepRun(t, path, lines, "Install govulncheck")
	requireContains(t, path+" govulncheck install", install,
		"go install golang.org/x/vuln/cmd/govulncheck@v1.9.0",
	)

	assertStepOrder(t, path, lines,
		"Run GoReleaser",
		"Scan release binaries for known vulnerabilities",
	)
}

// TestReleaseWorkflowVerifiesSignatureAndAttestations is a regression guard
// for issue #248: the release must verify the checksum signature against the
// expected workflow identity and issuer, and verify provenance for every
// attested release asset (including install.sh and the signature bundle).
func TestReleaseWorkflowVerifiesSignatureAndAttestations(t *testing.T) {
	path, lines := readReleaseWorkflow(t)

	signature := releaseStepRun(t, path, lines, "Verify release signature")
	requireContains(t, path+" signature verification", signature,
		"cosign verify-blob",
		"--bundle dist/SHA256SUMS.sigstore.json",
		`--certificate-identity "https://github.com/${GITHUB_REPOSITORY}/.github/workflows/release.yml@refs/heads/master"`,
		`--certificate-oidc-issuer "https://token.actions.githubusercontent.com"`,
		"dist/SHA256SUMS",
	)

	attest := strings.Join(releaseStepBlock(t, path, lines, "Attest build provenance"), "\n")
	requireContains(t, path+" attestation", attest,
		"subject-path:",
		"dist/scbake_*/scbake*",
		"dist/*.sbom.json",
		"dist/SHA256SUMS",
		"dist/SHA256SUMS.sigstore.json",
		"install.sh",
	)

	verify := releaseStepRun(t, path, lines, "Verify build provenance")
	requireContains(t, path+" provenance verification", verify,
		"gh attestation verify",
		"binaries=(dist/scbake_*/scbake*)",
		"sboms=(dist/*.sbom.json)",
		`[ "${#binaries[@]}" -eq 0 ]`,
		`[ "${#sboms[@]}" -eq 0 ]`,
		"No binary release assets matched dist/scbake_*/scbake*",
		"No SBOM release assets matched dist/*.sbom.json",
		`"${binaries[@]}"`,
		`"${sboms[@]}"`,
		"dist/SHA256SUMS",
		"dist/SHA256SUMS.sigstore.json",
		"install.sh",
		`--repo "${GITHUB_REPOSITORY}"`,
		`--signer-workflow "${GITHUB_REPOSITORY}/.github/workflows/release.yml"`,
		"--source-ref refs/heads/master",
		`--source-digest "${source_digest}"`,
	)

	assertStepOrder(t, path, lines,
		"Run GoReleaser",
		"Scan release binaries for known vulnerabilities",
		"Verify release signature",
		"Attest build provenance",
		"Verify build provenance",
		"Publish verified release",
	)
}

// TestReleaseWorkflowPublishesOnlyVerifiedDraft is a regression guard for
// issue #248 finding 1: GoReleaser must create a draft release, every scan and
// verification must run before publication, and publication must be the final
// step with failure cleanup for the draft and freshly created tag.
func TestReleaseWorkflowPublishesOnlyVerifiedDraft(t *testing.T) {
	root := moduleRoot(t)
	path, lines := readReleaseWorkflow(t)

	goreleaserConfig, err := os.ReadFile(filepath.Join(root, ".goreleaser.yaml")) //nolint:gosec // fixed path under the module root
	if err != nil {
		t.Fatalf("read .goreleaser.yaml: %v", err)
	}
	requireContains(t, ".goreleaser.yaml", string(goreleaserConfig), "draft: true")
	if strings.Contains(string(goreleaserConfig), "draft: false") {
		t.Error(".goreleaser.yaml must not publish directly; release.draft must stay true")
	}

	preflightBlock := strings.Join(releaseStepBlock(t, path, lines, "Verify release does not already exist"), "\n")
	requireContains(t, path+" release preflight", preflightBlock,
		"id: preflight",
		"releases?per_page=100",
		"already exists; delete it before re-running",
	)

	run := strings.Join(releaseStepBlock(t, path, lines, "Run GoReleaser"), "\n")
	if strings.Contains(run, "--draft=false") {
		t.Errorf("%s: GoReleaser must not be asked to publish directly", path)
	}
	if !strings.Contains(run, "args: release --clean") {
		t.Errorf("%s: GoReleaser step must build/upload the release assets", path)
	}

	record := releaseStepRun(t, path, lines, "Record draft release")
	requireContains(t, path+" draft record", record,
		"releases?per_page=100",
		`join("|")`,
		"release_id=",
		"is_prerelease=",
		"Expected exactly one draft release",
	)

	pushTag := strings.Join(releaseStepBlock(t, path, lines, "Push release tag"), "\n")
	requireContains(t, path+" tag push", pushTag,
		"id: push_tag",
		"pushed=true",
	)

	publish := releaseStepRun(t, path, lines, "Publish verified release")
	requireContains(t, path+" publish", publish,
		"publish-release.sh",
		`"${RELEASE_ID}"`,
		`"${IS_PRERELEASE}"`,
		`"${manual}"`,
		"TAG_INPUT",
	)

	assertStepOrder(t, path, lines,
		"Verify release does not already exist",
		"Tag release commit",
		"Verify CI passed for checked-out commit",
		"Push release tag",
		"Run GoReleaser",
		"Record draft release",
		"Scan release binaries for known vulnerabilities",
		"Verify release signature",
		"Attest build provenance",
		"Verify build provenance",
		"Publish verified release",
		"Clean up failed release",
	)

	cleanupBlock := strings.Join(releaseStepBlock(t, path, lines, "Clean up failed release"), "\n")
	requireContains(t, path+" cleanup", cleanupBlock,
		"failure()",
		"steps.preflight.outcome == 'success'",
		"release-cleanup.sh",
		"RELEASE_ID: ${{ steps.record_release.outputs.release_id }}",
		"TAG_PUSHED: ${{ steps.push_tag.outputs.pushed }}",
		"TAG_INPUT",
		`"$(git rev-parse HEAD)"`,
	)
}

// TestReleaseWorkflowAlignsProvenanceWithBuiltCommit is a regression guard for
// issue #248 finding 2: automatic releases must run with GITHUB_SHA equal to
// the checked-out built commit (via the prepared changelog commit handoff) and
// verify attestations with --source-digest; manual tag re-releases check the
// actual workflow-run provenance commit and document that distinction.
func TestReleaseWorkflowAlignsProvenanceWithBuiltCommit(t *testing.T) {
	path, lines := readReleaseWorkflow(t)

	version := releaseStepRun(t, path, lines, "Determine version")
	requireContains(t, path+" version detection", version,
		"Release-Prepared: true",
		"chore(release):",
		"prepared=true",
		"Building prepared release commit",
	)

	prepare := releaseStepRun(t, path, lines, "Prepare changelog commit")
	requireContains(t, path+" changelog preparation", prepare,
		`git commit -s -m "chore(release): ${VERSION}" -m "Release-Prepared: true"`,
		"git push origin HEAD",
		"pushed=true",
	)
	if strings.Contains(prepare, "git tag") {
		t.Errorf("%s: the changelog preparation step must not tag before CI passes", path)
	}

	generate := strings.Join(releaseStepBlock(t, path, lines, "Generate CHANGELOG.md"), "\n")
	requireContains(t, path+" changelog generation condition", generate,
		"steps.version.outputs.prepared != 'true'",
	)
	requireContains(t, path+" changelog preparation condition", strings.Join(releaseStepBlock(t, path, lines, "Prepare changelog commit"), "\n"),
		"steps.version.outputs.prepared != 'true'",
	)

	verify := releaseStepRun(t, path, lines, "Verify build provenance")
	requireContains(t, path+" provenance commit check", verify,
		"git rev-parse HEAD",
		"GITHUB_SHA",
		`source_digest="$sha"`,
		`source_digest="${GITHUB_SHA}"`,
		`--source-digest "${source_digest}"`,
		"requires GITHUB_SHA",
		"CI gate verified tag commit",
	)
}

// TestReleaseDocsListVerificationCommands is a regression guard for issue #248:
// RELEASING.md must document exact fail-fast verification commands and the
// residual risks; SECURITY.md must document the secret-scan false-positive
// policy.
func TestReleaseDocsListVerificationCommands(t *testing.T) {
	root := moduleRoot(t)

	releasing, err := os.ReadFile(filepath.Join(root, ".github", "RELEASING.md")) //nolint:gosec // fixed path under the module root
	if err != nil {
		t.Fatalf("read .github/RELEASING.md: %v", err)
	}
	requireContains(t, ".github/RELEASING.md", string(releasing),
		"cosign verify-blob",
		"--bundle SHA256SUMS.sigstore.json",
		`--certificate-identity "https://github.com/${REPO}/.github/workflows/release.yml@refs/heads/master"`,
		`--certificate-oidc-issuer "https://token.actions.githubusercontent.com"`,
		`gh attestation verify "$file"`,
		`--signer-workflow "${REPO}/.github/workflows/release.yml"`,
		"--source-ref refs/heads/master",
		`--source-digest "${SOURCE_DIGEST}"`,
		"SHA256SUMS SHA256SUMS.sigstore.json install.sh",
		"sha256sum --check --ignore-missing SHA256SUMS",
		"set -euo pipefail",
		"Residual risk",
		"Same-runner verification",
		"publish-release.sh",
		"release-cleanup.sh",
		"older stable",
		"compromised runner",
		"Clean up failed release",
		"unpublished orphan draft",
		"unpublished draft is left for manual cleanup",
	)

	security, err := os.ReadFile(filepath.Join(root, ".github", "SECURITY.md")) //nolint:gosec // fixed path under the module root
	if err != nil {
		t.Fatalf("read .github/SECURITY.md: %v", err)
	}
	requireContains(t, ".github/SECURITY.md", string(security),
		"Secret scanning",
		"gitleaks",
		"gitleaks:allow",
		".gitleaks.toml",
		"False-positive policy",
		"Same-runner limitation",
		"unpublished draft release for manual cleanup",
	)

	installing, err := os.ReadFile(filepath.Join(root, "docs", "INSTALLING.md")) //nolint:gosec // fixed path under the module root
	if err != nil {
		t.Fatalf("read docs/INSTALLING.md: %v", err)
	}
	requireContains(t, "docs/INSTALLING.md", string(installing),
		"set -euo pipefail",
		"gh attestation verify",
		"--source-digest",
		"manual tag re-release",
	)
}
