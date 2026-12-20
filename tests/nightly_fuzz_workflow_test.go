// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package integration

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
)

var (
	nightlyFuzzLineRe      = regexp.MustCompile(`^func\s+(Fuzz[A-Za-z0-9_]+)\(`)
	nightlyFuzzQuoteRe     = regexp.MustCompile(`^\s*"([^"]+)"\s*$`)
	nightlyFuzzParamRe     = regexp.MustCompile(`-fuzztime=([^\s]+)`)
	nightlyFuzzTimeoutRe   = regexp.MustCompile(`-timeout=([^\s]+)`)
	nightlyFuzzFuzzFlagRe  = regexp.MustCompile(`(?:^|\s)-fuzz(?:\s|=)`)
	nightlyFuzzFuzzMinRe   = regexp.MustCompile(`-fuzzminimizetime=([^\s]+)`)
	nightlyFuzzListTarget  = regexp.MustCompile(`-list\s+"\^\$\{target\}\$"`)
	nightlyFuzzExactTarget = regexp.MustCompile(`grep\s+-Fxq\s+--\s+"\$target"`)
	nightlyFuzzSetPlusRe   = regexp.MustCompile(`(?:^|[;&|[:space:]])set[[:space:]]+\+`)
	nightlyFuzzSetORe      = regexp.MustCompile(`(?:^|[;&|[:space:]])set[[:space:]]+[+-]o[[:space:]]+(?:errexit|pipefail)\b`)
)

// TestNightlyFuzzWorkflowStaticPolicy is a static policy guard for issue #240:
// actionlint/PyYAML alone does not enforce read-only permissions, bounded
// positive fuzz flags, fail-closed target completeness, summary/log capture,
// target allowlist exactness, or the deferred public-artifact/triage policy.
func TestNightlyFuzzWorkflowStaticPolicy(t *testing.T) {
	root := moduleRoot(t)
	path := filepath.Join(root, ".github", "workflows", "nightly-fuzz.yml")
	lines := readWorkflowLines(t, path)
	content := strings.Join(lines, "\n")
	if len(lines) < 2 || lines[0] != "# Copyright 2025 Emin Salih Açıkgöz" || lines[1] != "# SPDX-License-Identifier: Apache-2.0" {
		t.Errorf("%s: workflow must start with the repository copyright/SPDX header", path)
	}

	assertNightlyFuzzTriggers(t, path, lines, content)
	assertNightlyFuzzPermissions(t, path, lines, content)
	assertNightlyFuzzJobShape(t, path, lines)
	assertNightlyFuzzActionPins(t, path)
	assertNightlyFuzzCachePolicy(t, path, lines)
	assertNightlyFuzzBoundedRunPolicy(t, path, lines)
	assertNightlyFuzzSecurityDeferral(t, path, content)
	assertNightlyFuzzTargetAllowlist(t, root, path, lines)
	assertNightlyFuzzPhase1Files(t, root)
}

func assertNightlyFuzzTriggers(t *testing.T, path string, lines []string, content string) {
	t.Helper()
	onBlock := yamlBlock(lines, "on:")
	if len(onBlock) == 0 {
		t.Fatalf("%s: `on:` block is missing", path)
	}
	block := strings.Join(onBlock, "\n")
	for _, want := range []string{"schedule:", "- cron: '23 3 * * *'", "workflow_dispatch:"} {
		if !strings.Contains(block, want) {
			t.Errorf("%s: `on:` block must contain %q; got:\n%s", path, want, block)
		}
	}
	if got := strings.Count(block, "- cron:"); got != 1 {
		t.Errorf("%s: expected exactly one scheduled cron entry, got %d", path, got)
	}
	for _, forbidden := range []string{"push:", "pull_request:", "workflow_run:", "repository_dispatch:", "issues:"} {
		if strings.Contains(block, forbidden) {
			t.Errorf("%s: `on:` must not contain %q; only schedule/workflow_dispatch are allowed", path, forbidden)
		}
	}
	if strings.Contains(content, "pull_request_target") {
		t.Errorf("%s: pull_request_target must not appear in the nightly fuzz workflow", path)
	}
}

func assertNightlyFuzzPermissions(t *testing.T, path string, lines []string, content string) {
	t.Helper()
	assertWorkflowPermissions(t, path, lines)
	for _, forbidden := range []string{
		"issues: write", "contents: write", "actions: write", "write-all",
		"GH_TOKEN", "secrets.", "actions/upload-artifact", "gh issue",
	} {
		if strings.Contains(content, forbidden) {
			t.Errorf("%s: deferred/read-only nightly workflow must not contain %q", path, forbidden)
		}
	}
	job := yamlBlock(lines, "  fuzz:")
	if len(job) == 0 {
		t.Fatalf("%s: fuzz job is missing", path)
	}
	jobPerms := yamlBlock(job, "    permissions:")
	if len(jobPerms) == 0 {
		t.Fatalf("%s: fuzz job permissions block is missing", path)
	}
	entries := 0
	for _, line := range jobPerms[1:] {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if trimmed != "contents: read" {
			t.Errorf("%s: fuzz job permission %q is not allowed; only contents: read", path, trimmed)
		}
		entries++
	}
	if entries != 1 {
		t.Errorf("%s: fuzz job permissions must declare contents: read exactly once, got %d", path, entries)
	}
}

func assertNightlyFuzzJobShape(t *testing.T, path string, lines []string) { //nolint:cyclop // job shape assertions are intentionally explicit
	t.Helper()
	conc := yamlBlock(lines, "concurrency:")
	if len(conc) == 0 {
		t.Fatalf("%s: concurrency block is missing", path)
	}
	if got := yamlScalar(t, conc, "group"); got != "nightly-fuzz" {
		t.Errorf("%s: concurrency group = %q, want nightly-fuzz", path, got)
	}
	if got := yamlScalar(t, conc, "cancel-in-progress"); got != "false" {
		t.Errorf("%s: cancel-in-progress = %q, want false", path, got)
	}

	job := yamlBlock(lines, "  fuzz:")
	if len(job) == 0 {
		t.Fatalf("%s: fuzz job is missing", path)
	}
	if got := yamlScalar(t, job, "runs-on"); got != "ubuntu-latest" {
		t.Errorf("%s: runs-on = %q, want ubuntu-latest (Linux-only)", path, got)
	}
	if got := yamlScalar(t, job, "timeout-minutes"); got != "30" {
		t.Errorf("%s: job timeout-minutes = %q, want 30", path, got)
	}
	if hasKey(job, "strategy") {
		t.Errorf("%s: initial nightly job should not define a cross-OS matrix", path)
	}
	if hasKey(job, "continue-on-error") {
		t.Errorf("%s: job must not set continue-on-error", path)
	}
	setupGo := yamlBlock(job, "      - name: Set up Go")
	if len(setupGo) == 0 {
		t.Fatalf("%s: Set up Go step is missing", path)
	}
	if got := yamlScalar(t, setupGo, "cache"); got != "false" {
		t.Errorf("%s: setup-go cache = %q, want false to avoid overlapping the fuzz corpus cache", path, got)
	}
	if got := yamlScalar(t, setupGo, "go-version-file"); got != "go.mod" {
		t.Errorf("%s: setup-go go-version-file = %q, want go.mod", path, got)
	}
}

func assertNightlyFuzzActionPins(t *testing.T, path string) {
	t.Helper()
	total, findings := scanWorkflowUses(t, path)
	if total < 4 {
		t.Fatalf("%s: expected at least 4 pinned action uses, found %d", path, total)
	}
	for _, finding := range findings {
		t.Error(finding)
	}
	data, err := os.ReadFile(path) //nolint:gosec // fixed path under the module root
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	content := string(data)
	for _, want := range []string{
		"actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1",
		"actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5",
		"actions/cache/restore@55cc8345863c7cc4c66a329aec7e433d2d1c52a9",
		"actions/cache/save@55cc8345863c7cc4c66a329aec7e433d2d1c52a9",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("%s: expected pinned action %q", path, want)
		}
	}
}

func assertNightlyFuzzCachePolicy(t *testing.T, path string, lines []string) { //nolint:cyclop // cache key and ordering assertions are intentionally explicit
	t.Helper()
	job := yamlBlock(lines, "  fuzz:")
	restore := yamlBlock(job, "      - name: Restore fuzz corpus cache")
	if len(restore) == 0 {
		t.Fatalf("%s: Restore fuzz corpus cache step is missing", path)
	}
	save := yamlBlock(job, "      - name: Save fuzz corpus cache")
	if len(save) == 0 {
		t.Fatalf("%s: Save fuzz corpus cache step is missing", path)
	}
	if got := yamlScalar(t, save, "if"); got != "success()" {
		t.Errorf("%s: cache save condition = %q, want success() (success-only save)", path, got)
	}
	pathExpr := "steps.paths.outputs.fuzz_dir"
	for name, block := range map[string][]string{"restore": restore, "save": save} {
		if got := yamlScalar(t, block, "path"); got != "${{ "+pathExpr+" }}" {
			t.Errorf("%s: %s cache path = %q, want ${{ %s }}", path, name, got, pathExpr)
		}
		key := yamlScalar(t, block, "key")
		for _, want := range []string{"runner.os", "steps.paths.outputs.go_version", "hashFiles('go.mod', 'go.sum', '.github/workflows/nightly-fuzz.yml')", "github.run_id", "github.run_attempt"} {
			if !strings.Contains(key, want) {
				t.Errorf("%s: %s cache key %q missing %q", path, name, key, want)
			}
		}
	}
	restoreText := strings.Join(restore, "\n")
	idx := strings.Index(restoreText, "restore-keys:")
	if idx < 0 {
		t.Fatalf("%s: restore cache step missing restore-keys", path)
	}
	restoreKeys := restoreText[idx:]
	if strings.Contains(restoreKeys, "github.run_id") || strings.Contains(restoreKeys, "github.run_attempt") {
		t.Errorf("%s: restore-keys prefix must not include run_id/run_attempt:\n%s", path, restoreKeys)
	}
	if !strings.Contains(restoreKeys, "hashFiles('go.mod', 'go.sum', '.github/workflows/nightly-fuzz.yml')") {
		t.Errorf("%s: restore-keys prefix must include the go.mod/go.sum/workflow hash", path)
	}
	jobText := strings.Join(job, "\n")
	restoreAt := blockStart(job, "      - name: Restore fuzz corpus cache")
	fuzzAt := blockStart(job, "      - name: Run bounded fuzz targets")
	saveAt := blockStart(job, "      - name: Save fuzz corpus cache")
	if restoreAt < 0 || restoreAt >= fuzzAt || fuzzAt >= saveAt {
		t.Errorf("%s: cache restore must precede fuzzing and save must follow it (restore=%d fuzz=%d save=%d)", path, restoreAt, fuzzAt, saveAt)
	}
	if !strings.Contains(jobText, "du -sh") {
		t.Errorf("%s: workflow must log fuzz corpus cache size with du -sh", path)
	}
}

func assertNightlyFuzzBoundedRunPolicy(t *testing.T, path string, lines []string) { //nolint:cyclop // bounded-flag and failure-visibility assertions are intentionally explicit
	t.Helper()
	job := yamlBlock(lines, "  fuzz:")
	if len(job) == 0 {
		t.Fatalf("%s: fuzz job is missing", path)
	}
	fuzzStep := yamlBlock(job, "      - name: Run bounded fuzz targets")
	if len(fuzzStep) == 0 {
		t.Fatalf("%s: Run bounded fuzz targets step is missing", path)
	}
	if hasKey(fuzzStep, "continue-on-error") {
		t.Errorf("%s: fuzz step must not set continue-on-error", path)
	}
	if got := yamlScalar(t, fuzzStep, "shell"); got != "bash" {
		t.Errorf("%s: fuzz step shell = %q, want bash so the harness runs under GitHub's Bash invocation", path, got)
	}
	run := yamlScalar(t, fuzzStep, "run")
	if strings.Contains(run, "|| true") {
		t.Errorf("%s: fuzz step must not mask failures with || true", path)
	}
	script := extractRunScript(t, fuzzStep)
	firstCommand := ""
	for _, line := range strings.Split(script, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		firstCommand = trimmed
		break
	}
	if firstCommand != "set -euo pipefail" {
		t.Errorf("%s: fuzz step must start with explicit `set -euo pipefail` (after optional comments/blank lines), got %q", path, firstCommand)
	}
	for _, line := range strings.Split(script, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if nightlyFuzzSetPlusRe.MatchString(trimmed) || nightlyFuzzSetORe.MatchString(trimmed) {
			t.Errorf("%s: fuzz step must not toggle errexit/pipefail globally: %q", path, trimmed)
		}
	}
	for _, want := range []string{
		"PIPESTATUS", "fuzz-summary.txt", "fuzz-logs", "GITHUB_STEP_SUMMARY",
		"trap finalize EXIT", "%s|%s|%s|%s|%s", "continue",
		"-fuzztime=30s", "-fuzzminimizetime=15s", "-timeout=180s",
		"-run '^$'", `-fuzz "^${target}$"`, `-list "^${target}$"`,
		`grep -Fxq -- "$target"`, "go test -list", "'^Fuzz'",
		"classified:", "source-list-missing", "list-source-missing",
		"unclassified", "missing-or-renamed", "list-failed",
	} {
		if !strings.Contains(run, want) {
			t.Errorf("%s: bounded fuzz run script must contain %q", path, want)
		}
	}
	if !nightlyFuzzListTarget.MatchString(run) && !strings.Contains(run, `-list "^${target}$"`) {
		t.Errorf("%s: fuzz loop must check target presence with -list", path)
	}
	if !nightlyFuzzExactTarget.MatchString(run) && !strings.Contains(run, `grep -Fxq -- "$target"`) {
		t.Errorf("%s: fuzz loop must match the exact target line", path)
	}

	// Join backslash continuations and inspect every actual -fuzz invocation.
	for _, command := range shellCommands(fuzzStep) {
		if !nightlyFuzzFuzzFlagRe.MatchString(command) {
			continue
		}
		if strings.Contains(command, "-fuzztime") && strings.Contains(command, "-fuzzminimizetime") && strings.Contains(command, "-timeout") {
			assertBoundedFuzzCommand(t, path, command)
			continue
		}
		t.Errorf("%s: `-fuzz` invocation lacks explicit bounded flags: %s", path, command)
	}
	if strings.Contains(run, "-fuzztime=0") || strings.Contains(run, "-timeout=0") {
		t.Errorf("%s: workflow must never use -fuzztime=0 or -timeout=0", path)
	}
	for _, m := range nightlyFuzzParamRe.FindAllStringSubmatch(run, -1) {
		if m[1] == "0" || m[1] == "0s" {
			t.Errorf("%s: non-positive -fuzztime value %q", path, m[1])
		}
	}
	for _, m := range nightlyFuzzFuzzMinRe.FindAllStringSubmatch(run, -1) {
		if m[1] == "0" || m[1] == "0s" {
			t.Errorf("%s: non-positive -fuzzminimizetime value %q", path, m[1])
		}
	}
	for _, m := range nightlyFuzzTimeoutRe.FindAllStringSubmatch(run, -1) {
		if m[1] == "0" || m[1] == "0s" {
			t.Errorf("%s: non-positive -timeout value %q", path, m[1])
		}
	}
}

func assertBoundedFuzzCommand(t *testing.T, path, command string) {
	t.Helper()
	for _, want := range []string{"-fuzztime=30s", "-fuzzminimizetime=15s", "-timeout=180s", "-run '^$'"} {
		if !strings.Contains(command, want) {
			t.Errorf("%s: bounded fuzz command missing %q: %s", path, want, command)
		}
	}
}

// shellCommands joins backslash continuations inside the step's run body and
// returns the resulting logical lines.
func shellCommands(step []string) []string {
	// Extract the run block lines from the step block (indented under run: |).
	var script []string
	inRun := false
	runIndent := 0
	for _, line := range step {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "run:") {
			inRun = true
			runIndent = indentOf(line)
			continue
		}
		if !inRun {
			continue
		}
		if trimmed != "" && indentOf(line) <= runIndent {
			break
		}
		script = append(script, line)
	}
	var logical []string
	var current strings.Builder
	for _, line := range script {
		text := strings.TrimSpace(line)
		if strings.HasSuffix(text, `\`) {
			current.WriteString(strings.TrimSuffix(text, `\`))
			current.WriteString(" ")
			continue
		}
		current.WriteString(text)
		logical = append(logical, current.String())
		current.Reset()
	}
	if current.Len() > 0 {
		logical = append(logical, current.String())
	}
	return logical
}

func assertNightlyFuzzSecurityDeferral(t *testing.T, path, content string) {
	t.Helper()
	for _, forbidden := range []string{
		"upload-artifact", "issues: write", "gh issue", "issue create",
		"fuzz-failure-", "secrets.GITHUB_TOKEN",
	} {
		if strings.Contains(content, forbidden) {
			t.Errorf("%s: public failure artifact/auto-issue path %q must remain deferred by default", path, forbidden)
		}
	}
}

func assertNightlyFuzzTargetAllowlist(t *testing.T, root, path string, lines []string) { //nolint:cyclop // allowlist and discovery comparisons are intentionally explicit
	t.Helper()
	job := yamlBlock(lines, "  fuzz:")
	fuzzStep := yamlBlock(job, "      - name: Run bounded fuzz targets")
	if len(fuzzStep) == 0 {
		t.Fatalf("%s: fuzz step is missing", path)
	}
	scheduled := extractTargetList(t, path, fuzzStep, "scheduled")
	deferred := extractTargetList(t, path, fuzzStep, "deferred")

	wantScheduled := []string{
		"internal/drift FuzzDetect_RoundTrip",
		"internal/filesystem/transaction FuzzTransactionCommitState",
		"internal/filesystem/transaction FuzzRecoverJournalCreateHash",
		"internal/filesystem/transaction FuzzTransactionJournalBytes",
		"internal/manifest FuzzManifestSaveLoad",
		"internal/manifest FuzzFindProjectRoot",
		"internal/templateregistry FuzzResolveCacheEntry",
		"internal/util FuzzSanitize",
		"internal/util/fileutil FuzzSafePath",
		"pkg/tasks FuzzSafeArchiveEntryName",
		"pkg/tasks FuzzHashContentEOL",
		"pkg/tasks FuzzInsertXMLElement",
		"pkg/tasks FuzzGitignoreIgnoresInternalState",
	}
	wantDeferred := []string{
		"internal/merge FuzzMergeIdentity",
		"internal/schema FuzzSchemaVariableValidation",
		"internal/util/fileutil FuzzExtractTarGz",
		"pkg/tasks FuzzContentAlreadyPresentIdempotency",
		"pkg/tasks FuzzContainsNormalizedXML",
		"pkg/templates/compliance FuzzDependabotUpdates",
		"pkg/templates/devcontainer FuzzDevcontainerJSON",
		"pkg/templates/makefile FuzzMakefileTestTarget",
	}
	assertStringSet(t, path+" scheduled", scheduled, wantScheduled)
	assertStringSet(t, path+" deferred", deferred, wantDeferred)

	allow := make(map[string]bool, len(scheduled)+len(deferred))
	for _, entry := range append(append([]string{}, scheduled...), deferred...) {
		key := strings.ReplaceAll(entry, " ", "|")
		if allow[key] {
			t.Errorf("%s: duplicate allowlisted target %q", path, entry)
		}
		allow[key] = true
	}
	if strings.Contains(strings.Join(append(append([]string{}, scheduled...), deferred...), "\n"), "FuzzSanitizeModuleName") {
		t.Errorf("%s: FuzzSanitizeModuleName must stay excluded from #240", path)
	}

	discovered := discoverFuzzTargets(t, root)
	if len(discovered) == 0 {
		t.Fatal("discovered no fuzz targets; scanner is broken")
	}
	for key := range discovered {
		if !allow[key] {
			t.Errorf("%s: discovered fuzz target %s is not classified in scheduled/deferred allowlist", path, strings.ReplaceAll(key, "|", " "))
		}
	}
	for key := range allow {
		if !discovered[key] {
			t.Errorf("%s: allowlisted fuzz target %s was not discovered in source", path, strings.ReplaceAll(key, "|", " "))
		}
	}
	for _, key := range discoveredOrder(discovered) {
		if strings.HasSuffix(key, "|FuzzSanitizeModuleName") {
			t.Errorf("%s: discovered FuzzSanitizeModuleName is blocked from #240", key)
		}
	}
}

func extractTargetList(t *testing.T, path string, step []string, name string) []string {
	t.Helper()
	startRe := regexp.MustCompile(`^\s*` + regexp.QuoteMeta(name) + `=\($`)
	var out []string
	inList := false
	for _, line := range step {
		trimmed := strings.TrimSpace(line)
		if !inList {
			if startRe.MatchString(trimmed) {
				inList = true
			}
			continue
		}
		if trimmed == ")" {
			return out
		}
		if m := nightlyFuzzQuoteRe.FindStringSubmatch(trimmed); m != nil {
			out = append(out, m[1])
		}
	}
	t.Fatalf("%s: %s array not closed", path, name)
	return nil
}

func assertStringSet(t *testing.T, label string, got, want []string) {
	t.Helper()
	gotCopy := append([]string{}, got...)
	wantCopy := append([]string{}, want...)
	sort.Strings(gotCopy)
	sort.Strings(wantCopy)
	if strings.Join(gotCopy, "\n") != strings.Join(wantCopy, "\n") {
		t.Errorf("%s mismatch:\ngot:\n%s\nwant:\n%s", label, strings.Join(gotCopy, "\n"), strings.Join(wantCopy, "\n"))
	}
}

func discoverFuzzTargets(t *testing.T, root string) map[string]bool {
	t.Helper()
	out := make(map[string]bool)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		data, readErr := os.ReadFile(path) //nolint:gosec // repository tree walk
		if readErr != nil {
			return readErr
		}
		relDir, relErr := filepath.Rel(root, filepath.Dir(path))
		if relErr != nil {
			return relErr
		}
		pkg := filepath.ToSlash(relDir)
		for _, line := range strings.Split(string(data), "\n") {
			if m := nightlyFuzzLineRe.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
				out[pkg+"|"+m[1]] = true
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("discover fuzz targets: %v", err)
	}
	return out
}

func discoveredOrder(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func assertNightlyFuzzPhase1Files(t *testing.T, root string) {
	t.Helper()
	targets := []struct {
		file   string
		target string
	}{
		{"internal/util/fileutil/safepath_fuzz_test.go", "FuzzSafePath"},
		{"internal/util/sanitize_fuzz_test.go", "FuzzSanitize"},
		{"internal/manifest/roundtrip_fuzz_test.go", "FuzzManifestSaveLoad"},
		{"internal/manifest/findroot_fuzz_test.go", "FuzzFindProjectRoot"},
		{"internal/filesystem/transaction/journal_fuzz_test.go", "FuzzTransactionJournalBytes"},
		{"internal/templateregistry/resolver_fuzz_test.go", "FuzzResolveCacheEntry"},
	}
	for _, tc := range targets {
		path := filepath.Join(root, filepath.FromSlash(tc.file))
		data, err := os.ReadFile(path) //nolint:gosec // fixed test path under module root
		if err != nil {
			t.Errorf("missing Phase 1 fuzz file %s: %v", tc.file, err)
			continue
		}
		pattern := regexp.MustCompile(`(?m)^func\s+` + regexp.QuoteMeta(tc.target) + `\(`)
		if !pattern.Match(data) {
			t.Errorf("%s must define %s", tc.file, tc.target)
		}
		if tc.file == "internal/util/sanitize_fuzz_test.go" {
			if regexp.MustCompile(`(?m)^func\s+FuzzSanitizeModuleName\(`).Match(data) {
				t.Errorf("%s must not define FuzzSanitizeModuleName in #240", tc.file)
			}
		}
	}
}

// TestNightlyFuzzWorkflowScriptFailClosed executes the workflow's fuzz-step
// bash script against a stub `go` binary. It verifies fail-closed target
// completeness/presence, continue-all per-target summary collection, and
// bounded flags without running real 30s fuzzing or requiring Actions.
func TestNightlyFuzzWorkflowScriptFailClosed(t *testing.T) { //nolint:cyclop // end-to-end stub scenarios are intentionally explicit
	if runtime.GOOS != "linux" {
		t.Skip("workflow bash script test requires Linux bash with associative arrays")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}
	root := moduleRoot(t)
	lines := readWorkflowLines(t, filepath.Join(root, ".github", "workflows", "nightly-fuzz.yml"))
	job := yamlBlock(lines, "  fuzz:")
	fuzzStep := yamlBlock(job, "      - name: Run bounded fuzz targets")
	script := extractRunScript(t, fuzzStep)

	discovered := discoverFuzzTargets(t, root)
	var allTargets []string
	for _, key := range discoveredOrder(discovered) {
		allTargets = append(allTargets, strings.ReplaceAll(key, "|", " "))
	}

	baseDir := t.TempDir()
	binDir := filepath.Join(baseDir, "bin")
	if err := os.MkdirAll(binDir, 0o750); err != nil {
		t.Fatal(err)
	}
	stubPath := filepath.Join(binDir, "go")
	if err := os.WriteFile(stubPath, []byte(stubGoScript), 0o700); err != nil { //nolint:gosec // test stub must be executable
		t.Fatal(err)
	}
	scriptPath := filepath.Join(baseDir, "fuzz-step.sh")
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}

	type scenarioConfig struct {
		targets             []string
		extraEnv            []string
		setup               func(t *testing.T, scenarioDir, stepSummary string)
		verifyFiles         func(t *testing.T, scenarioDir string, out []byte)
		skipSummaryRead     bool
		skipStepSummaryRead bool
	}
	runScenarioConfig := func(t *testing.T, cfg scenarioConfig) (string, string, error) {
		t.Helper()
		scenarioDir := t.TempDir()
		targetsPath := filepath.Join(scenarioDir, "targets.txt")
		if err := os.WriteFile(targetsPath, []byte(strings.Join(cfg.targets, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		logPath := filepath.Join(scenarioDir, "go.log")
		stepSummary := filepath.Join(scenarioDir, "step-summary.md")
		if cfg.setup != nil {
			cfg.setup(t, scenarioDir, stepSummary)
		}
		cmd := exec.CommandContext(t.Context(), bash, "--noprofile", "--norc", "-eo", "pipefail", scriptPath) //nolint:gosec // fixed test script path
		cmd.Dir = root
		cmd.Env = append(os.Environ(),
			"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
			"RUNNER_TEMP="+scenarioDir,
			"GITHUB_STEP_SUMMARY="+stepSummary,
			"STUB_TARGETS="+targetsPath,
			"STUB_GO_LOG="+logPath,
		)
		cmd.Env = append(cmd.Env, cfg.extraEnv...)
		out, runErr := cmd.CombinedOutput()
		if cfg.verifyFiles != nil {
			cfg.verifyFiles(t, scenarioDir, out)
		}
		var summary string
		summaryData, err := os.ReadFile(filepath.Join(scenarioDir, "fuzz-summary.txt")) //nolint:gosec // test temp artifact
		if err != nil {
			if !cfg.skipSummaryRead {
				t.Fatalf("read fuzz summary: %v\noutput:\n%s", err, out)
			}
		} else {
			summary = string(summaryData)
		}
		if !cfg.skipStepSummaryRead {
			stepData, err := os.ReadFile(stepSummary) //nolint:gosec // test temp artifact
			if err != nil {
				t.Fatalf("read step summary: %v\noutput:\n%s", err, out)
			}
			if !strings.Contains(string(stepData), "Nightly fuzz summary") {
				t.Errorf("step summary missing summary heading:\n%s", stepData)
			}
		}
		goLog, err := os.ReadFile(logPath) //nolint:gosec // test temp artifact
		if err != nil {
			t.Fatalf("read go stub log: %v\noutput:\n%s", err, out)
		}
		return summary, string(goLog), runErr
	}
	runScenario := func(t *testing.T, targets []string, extraEnv ...string) (string, string, error) {
		t.Helper()
		return runScenarioConfig(t, scenarioConfig{targets: targets, extraEnv: extraEnv})
	}

	t.Run("success runs every scheduled target and records summary", func(t *testing.T) {
		summary, goLog, runErr := runScenario(t, allTargets)
		if runErr != nil {
			t.Fatalf("normal scenario exited nonzero: %v\nsummary:\n%s", runErr, summary)
		}
		assertSummaryScheduledTargets(t, summary, "passed")
		for _, flag := range []string{"-fuzztime=30s", "-fuzzminimizetime=15s", "-timeout=180s", "-run ^$"} {
			if !strings.Contains(goLog, flag) {
				t.Errorf("go stub log missing bounded flag %q:\n%s", flag, goLog)
			}
		}
		if got := strings.Count(goLog, "-fuzztime=30s"); got < 13 {
			t.Errorf("expected at least 13 bounded fuzz invocations, got %d:\n%s", got, goLog)
		}
	})

	t.Run("target failure continues later targets and exits nonzero", func(t *testing.T) {
		summary, _, runErr := runScenario(t, allTargets, "STUB_FAIL_TARGET=FuzzSafePath")
		if runErr == nil {
			t.Fatal("failing target scenario unexpectedly exited 0")
		}
		if !strings.Contains(summary, "FuzzSafePath|internal/util/fileutil|failed|1|") {
			t.Errorf("failing target not recorded as failed:\n%s", summary)
		}
		for _, want := range []string{
			"FuzzSafePath|internal/util/fileutil|failed|1|",
			"FuzzSafeArchiveEntryName|pkg/tasks|passed|0|",
			"FuzzHashContentEOL|pkg/tasks|passed|0|",
			"FuzzInsertXMLElement|pkg/tasks|passed|0|",
			"FuzzGitignoreIgnoresInternalState|pkg/tasks|passed|0|",
		} {
			if !strings.Contains(summary, want) {
				t.Errorf("summary missing %q:\n%s", want, summary)
			}
		}
		assertSummaryScheduledTargets(t, summary, "")
	})

	t.Run("missing scheduled target fails closed", func(t *testing.T) {
		var filtered []string
		for _, entry := range allTargets {
			if entry != "internal/util/fileutil FuzzSafePath" {
				filtered = append(filtered, entry)
			}
		}
		summary, _, runErr := runScenario(t, filtered)
		if runErr == nil {
			t.Fatal("missing target scenario unexpectedly exited 0")
		}
		if !strings.Contains(summary, "FuzzSafePath|internal/util/fileutil|missing-or-renamed|1|") {
			t.Errorf("missing target not recorded fail-closed:\n%s", summary)
		}
		if !strings.Contains(summary, "FuzzSafeArchiveEntryName|pkg/tasks|passed|0|") {
			t.Errorf("missing target aborted later targets:\n%s", summary)
		}
	})

	t.Run("compile or list failure records failures and continues", func(t *testing.T) {
		summary, _, runErr := runScenario(t, allTargets, "STUB_COMPILE_FAIL_PKG=internal/util/fileutil")
		if runErr == nil {
			t.Fatal("compile/list failure scenario unexpectedly exited 0")
		}
		if !strings.Contains(summary, "-|internal/util/fileutil|package-list-failed|1|") {
			t.Errorf("package list failure not recorded:\n%s", summary)
		}
		if !strings.Contains(summary, "FuzzSafePath|internal/util/fileutil|list-failed|1|") {
			t.Errorf("target list failure not recorded:\n%s", summary)
		}
		if !strings.Contains(summary, "FuzzSafeArchiveEntryName|pkg/tasks|passed|0|") {
			t.Errorf("compile/list failure aborted later targets:\n%s", summary)
		}
	})

	t.Run("pre-existing log path records log-failed and continues", func(t *testing.T) {
		summary, _, runErr := runScenarioConfig(t, scenarioConfig{
			targets: allTargets,
			setup: func(t *testing.T, scenarioDir, _ string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Join(scenarioDir, "fuzz-logs", "FuzzSafePath.log"), 0o750); err != nil {
					t.Fatal(err)
				}
			},
		})
		if runErr == nil {
			t.Fatal("pre-existing log path scenario unexpectedly exited 0")
		}
		if !strings.Contains(summary, "FuzzSafePath|internal/util/fileutil|log-failed|1|") {
			t.Errorf("log setup failure not recorded:\n%s", summary)
		}
		for _, passed := range []string{
			"FuzzSafeArchiveEntryName|pkg/tasks|passed|0|",
			"FuzzGitignoreIgnoresInternalState|pkg/tasks|passed|0|",
		} {
			if !strings.Contains(summary, passed) {
				t.Errorf("pre-existing log path aborted later target %q:\n%s", passed, summary)
			}
		}
		assertSummaryScheduledTargets(t, summary, "")
	})

	t.Run("unwritable step summary fails closed", func(t *testing.T) {
		summary, _, runErr := runScenarioConfig(t, scenarioConfig{
			targets: allTargets,
			setup: func(t *testing.T, _, stepSummary string) {
				t.Helper()
				if err := os.MkdirAll(stepSummary, 0o750); err != nil {
					t.Fatal(err)
				}
			},
			skipStepSummaryRead: true,
		})
		if runErr == nil {
			t.Fatal("unwritable step summary scenario unexpectedly exited 0")
		}
		assertSummaryScheduledTargets(t, summary, "passed")
	})

	t.Run("late summary write failure fails closed", func(t *testing.T) {
		_, _, runErr := runScenarioConfig(t, scenarioConfig{
			targets:  allTargets,
			extraEnv: []string{"STUB_BREAK_SUMMARY_AFTER_FIRST_RECORD=1"},
			verifyFiles: func(t *testing.T, scenarioDir string, out []byte) {
				t.Helper()
				snapshot, err := os.ReadFile(filepath.Join(scenarioDir, "fuzz-summary.first-row.txt")) //nolint:gosec // test temp artifact
				if err != nil {
					t.Fatalf("read first-row snapshot: %v\noutput:\n%s", err, out)
				}
				if !strings.Contains(string(snapshot), "FuzzDetect_RoundTrip|internal/drift|passed|0|") {
					t.Errorf("first summary row was not recorded before the failure:\n%s", snapshot)
				}
			},
			skipSummaryRead:     true,
			skipStepSummaryRead: true,
		})
		if runErr == nil {
			t.Fatal("late summary write failure scenario unexpectedly exited 0")
		}
	})
}

func assertSummaryScheduledTargets(t *testing.T, summary, requireStatus string) {
	t.Helper()
	for _, want := range []string{
		"FuzzDetect_RoundTrip|internal/drift|",
		"FuzzTransactionCommitState|internal/filesystem/transaction|",
		"FuzzRecoverJournalCreateHash|internal/filesystem/transaction|",
		"FuzzTransactionJournalBytes|internal/filesystem/transaction|",
		"FuzzManifestSaveLoad|internal/manifest|",
		"FuzzFindProjectRoot|internal/manifest|",
		"FuzzResolveCacheEntry|internal/templateregistry|",
		"FuzzSanitize|internal/util|",
		"FuzzSafePath|internal/util/fileutil|",
		"FuzzSafeArchiveEntryName|pkg/tasks|",
		"FuzzHashContentEOL|pkg/tasks|",
		"FuzzInsertXMLElement|pkg/tasks|",
		"FuzzGitignoreIgnoresInternalState|pkg/tasks|",
	} {
		line := findSummaryLine(summary, want)
		if line == "" {
			t.Errorf("summary missing scheduled target %q:\n%s", want, summary)
			continue
		}
		if requireStatus != "" && !strings.Contains(line, "|"+requireStatus+"|0|") {
			t.Errorf("summary line for %q = %q, want status %s rc 0", want, line, requireStatus)
		}
	}
}

func findSummaryLine(summary, prefix string) string {
	for _, line := range strings.Split(summary, "\n") {
		if strings.HasPrefix(line, prefix) {
			return line
		}
	}
	return ""
}

func extractRunScript(t *testing.T, step []string) string {
	t.Helper()
	var script []string
	inRun := false
	runIndent := 0
	for _, line := range step {
		trimmed := strings.TrimSpace(line)
		if !inRun {
			if strings.HasPrefix(trimmed, "run:") {
				inRun = true
				runIndent = indentOf(line)
			}
			continue
		}
		if trimmed != "" && indentOf(line) <= runIndent {
			break
		}
		script = append(script, line)
	}
	if len(script) == 0 {
		t.Fatalf("no run script found in step:\n%s", strings.Join(step, "\n"))
	}
	return strings.Join(script, "\n")
}

const stubGoScript = `#!/usr/bin/env bash
set -uo pipefail
printf '%s\n' "$*" >> "${STUB_GO_LOG:?}"
if [ -n "${STUB_BREAK_SUMMARY_AFTER_FIRST_RECORD:-}" ] && [ -f "${STUB_GO_LOG:?}.first-fuzz-done" ] && [ ! -f "${STUB_GO_LOG:?}.summary-broken" ]; then
  cp "${RUNNER_TEMP:?}/fuzz-summary.txt" "${RUNNER_TEMP:?}/fuzz-summary.first-row.txt"
  rm -f "${RUNNER_TEMP:?}/fuzz-summary.txt"
  mkdir "${RUNNER_TEMP:?}/fuzz-summary.txt"
  : > "${STUB_GO_LOG:?}.summary-broken"
fi
if [ "${1:-}" != "test" ]; then
  echo "unexpected go invocation: $*" >&2
  exit 2
fi
pkg="${2#./}"
list_pattern=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "-list" ]; then
    list_pattern="$arg"
  fi
  prev="$arg"
done
if [ -n "$list_pattern" ]; then
  if [ -n "${STUB_COMPILE_FAIL_PKG:-}" ] && [ "$pkg" = "$STUB_COMPILE_FAIL_PKG" ]; then
    echo "stub compile failure for ${pkg}" >&2
    exit 1
  fi
  if [ "$list_pattern" = "^Fuzz" ]; then
    while read -r p t; do
      if [ "$p" = "$pkg" ]; then
        printf '%s\n' "$t"
      fi
    done < "${STUB_TARGETS:?}"
    printf 'ok\t%s\t0.001s\n' "$pkg"
    exit 0
  fi
  target="${list_pattern#^}"
  target="${target%$}"
  while read -r p t; do
    if [ "$p" = "$pkg" ] && [ "$t" = "$target" ]; then
      printf '%s\n' "$t"
      printf 'ok\t%s\t0.001s\n' "$pkg"
      exit 0
    fi
  done < "${STUB_TARGETS:?}"
  printf 'ok\t%s\t0.001s\n' "$pkg"
  exit 0
fi
target=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "-fuzz" ]; then
    target="$arg"
  fi
  prev="$arg"
done
target="${target#^}"
target="${target%$}"
if [ -n "${STUB_BREAK_SUMMARY_AFTER_FIRST_RECORD:-}" ] && [ ! -f "${STUB_GO_LOG:?}.first-fuzz-done" ]; then
  : > "${STUB_GO_LOG:?}.first-fuzz-done"
fi
if [ -n "${STUB_FAIL_TARGET:-}" ] && [ "$target" = "$STUB_FAIL_TARGET" ]; then
  printf 'stub failure for %s\n' "$target"
  exit 1
fi
printf 'stub fuzz pass for %s %s\n' "$pkg" "$target"
exit 0
`

func TestFuzzingDocsAndLinks(t *testing.T) {
	root := moduleRoot(t)
	docPath := filepath.Join(root, "docs", "FUZZING.md")
	data, err := os.ReadFile(docPath) //nolint:gosec // fixed doc path under module root
	if err != nil {
		t.Fatalf("read %s: %v", docPath, err)
	}
	doc := string(data)
	for _, want := range []string{
		"FuzzSafePath", "FuzzSanitize", "FuzzManifestSaveLoad",
		"FuzzFindProjectRoot", "FuzzTransactionJournalBytes",
		"FuzzResolveCacheEntry", "FuzzSanitizeModuleName",
		"23 3 * * *", "workflow_dispatch", "cancel-in-progress: false",
		"-fuzztime=30s", "-fuzzminimizetime=15s", "-timeout=180s",
		"timeout-minutes: 30", "$(go env GOCACHE)/fuzz", "restore-keys",
		"if: success()", "7 days", "10 GB", "SECURITY.md",
		"no automatic", "ClusterFuzzLite", "OSS-Fuzz", "28 days",
		"60 days", "ExtractTarGz", "SCB-019", "SCB-020",
		"full GPM-style fix debate", "blocked", "seed-only",
		"FuzzSafeArchiveEntryName/c1cbf34c66a5db43",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("%s: missing required documentation content %q", docPath, want)
		}
	}
	for _, rel := range []string{
		"CONTRIBUTING.md", "README.md", "docs/CI_ARTIFACTS.md", "docs/TRIAGE.md",
	} {
		linkPath := filepath.Join(root, filepath.FromSlash(rel))
		linkData, readErr := os.ReadFile(linkPath) //nolint:gosec // fixed doc path under module root
		if readErr != nil {
			t.Fatalf("read %s: %v", linkPath, readErr)
		}
		if !strings.Contains(string(linkData), "FUZZING.md") {
			t.Errorf("%s must link to docs/FUZZING.md", rel)
		}
	}
}
