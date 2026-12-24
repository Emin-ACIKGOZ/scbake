# Security Policy

## Reporting a Vulnerability

If you discover a security vulnerability, do **not** open a public issue or pull request.

Instead, report it **privately** through
[GitHub Security Advisories](https://github.com/Emin-ACIKGOZ/scbake/security/advisories/new)
(the repository issue chooser's "Report a security vulnerability" link routes
there). Include:
- A clear description of the issue
- Steps to reproduce, if applicable
- Potential impact and affected versions

Do not include secrets in public artifacts; private reporting is the supported
channel.

## Scope

This policy applies to scbake's repository and release surface at `fd94173`:
- CLI commands, flags, exit behavior, and output sanitization
- Core engine, task/handler interfaces, and path-safety/transaction/recovery/locking behavior
- Manifest loading/saving, schema allowlist, provenance, and committed base handling
- Template resolution, registry config/pins/cache/pull, and archive extraction
- External command/scaffold handling, child environment/stderr, and Git integration
- Build, CI, release, and installer supply chain

Documented limitations, same-UID/same-user actors, and misuse outside documented
guarantees are generally out of scope. Fuzz failure-artifact/triage automation
remains deferred pending security-owner policy.

## Build provenance

CI artifacts from trusted runs (pushes to `master` and manual runs on `master`)
and releases are built by GitHub Actions and carry verifiable provenance. Fork
and Dependabot pull request artifacts are intentionally un-attested. Releases
are built into a draft, verified with `govulncheck -mode=binary`,
`cosign verify-blob`, and `gh attestation verify` including `--source-digest`,
and only published after those checks pass. Failures remove only the draft release
ID recorded by `Record draft release` and the fresh automatic release tag; a failure
before that ID is recorded (for example, after GoReleaser partially creates a draft)
can leave an unpublished draft release for manual cleanup. See
[CI_ARTIFACTS.md](../docs/CI_ARTIFACTS.md) for CI verification and
[INSTALLING.md](../docs/INSTALLING.md#verifying-a-release) for release
signatures and SBOMs.

**Same-runner limitation:** release verification runs in the same job/runner
that built and signed the artifacts. It detects misconfiguration, wrong
identities, and known vulnerabilities, but a compromised runner or release
credentials could forge both the artifacts and their checks. Manual tag
re-releases record the workflow run's `GITHUB_SHA` on `master` in provenance,
not the older tag commit; see
[RELEASING.md](RELEASING.md#residual-risk).

## Secret scanning

CI and the release workflow run [gitleaks](https://github.com/gitleaks/gitleaks),
pinned to an exact release, against the working tree (`gitleaks dir`) and full git
history (`gitleaks git --log-opts=--all`) using the shared `.gitleaks.toml` (which
extends the upstream default rules). CI fetches full history; the release gates on
that CI run and also scans independently for manual tag re-releases.

False-positive policy:

- **Real credentials are never suppressed.** Rotate or revoke the credential, remove
  it from history, and treat the finding as an incident. Do not add an allowlist or
  baseline entry to make CI pass.
- **Prefer narrow inline exceptions.** For a verified false positive, add a
  `gitleaks:allow` comment on the exact line (with a brief reason) rather than
  disabling a rule or path.
- **Allowlists are reviewed and narrow.** If an inline comment is impossible (for
  example, generated fixtures), add the smallest path or pattern allowlist to
  `.gitleaks.toml` with a comment explaining why it is safe. Never disable whole
  rule groups, broadly ignore directories such as `tests/`, or use a baseline to
  hide historical findings.
- **Do not print candidate secrets.** The workflows pass `--redact` so scanner output
  does not echo secret values.

## Disclosure Process

Reported vulnerabilities will be reviewed and triaged as soon as possible.  
If confirmed, a fix will be developed and released. Public disclosure may occur after a fix is available.

## Supported Versions

Only the latest released version is supported with security updates unless stated otherwise.

## Responsible Disclosure

Please allow reasonable time for investigation and remediation before public disclosure.
