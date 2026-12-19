// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package integration

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"scbake/internal/testutil"
	"strings"
	"testing"
)

// issue139Setup isolates user config/cache directories and chdirs into a fresh
// work directory with no ambient template override.
func issue139Setup(t *testing.T) string {
	t.Helper()
	home := isolateUserDirs(t)
	work := filepath.Join(home, "work")
	if err := os.MkdirAll(work, 0o750); err != nil {
		t.Fatalf("creating work dir: %v", err)
	}
	t.Chdir(work)
	t.Setenv("SCBAKE_TEMPLATE_DIR", "")
	return work
}

// issue139Source returns the recorded source for the named template entry.
func issue139Source(t *testing.T, project, name string) string {
	t.Helper()
	m := decodeManifest(t, project)
	for _, tmpl := range m.Templates {
		if tmpl.Name == name {
			return tmpl.Source
		}
	}
	t.Fatalf("template %q not recorded in %s: %+v", name, filepath.Join(project, "scbake.toml"), m.Templates)
	return ""
}

// issue139WriteOverride writes a single template override under dir.
func issue139WriteOverride(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("creating override dir: %v", err)
	}
	mustWrite(t, filepath.Join(dir, ".editorconfig.tpl"), content)
}

func issue139RequireFailure(t *testing.T, out string, err error, want ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("command unexpectedly succeeded:\n%s", out)
	}
	for _, text := range want {
		if !strings.Contains(out, text) {
			t.Errorf("error output missing %q:\n%s", text, out)
		}
	}
}

func issue139RequireCleanDrift(t *testing.T, project string) {
	t.Helper()
	t.Chdir(project)
	out, err := runCLI("drift")
	if err != nil {
		t.Fatalf("drift reported residual drift: %v\n%s", err, out)
	}
	if !strings.Contains(out, "No drift detected") {
		t.Errorf("unexpected drift output:\n%s", out)
	}
}

// TestIssue139_OverrideProvenanceGuard is the issue's exact reproduction:
// applying with --template-dir then running a plain update must refuse rather
// than silently reverting to the built-in, while update with the same override
// succeeds and keeps the custom content.
func TestIssue139_OverrideProvenanceGuard(t *testing.T) { //nolint:cyclop // assertion-heavy end-to-end issue reproduction
	work := issue139Setup(t)
	override := filepath.Join(work, "tplv2")
	const custom = "root = true\n# CUSTOM\n"
	issue139WriteOverride(t, override, custom)

	project := filepath.Join(work, "s4")
	if err := os.MkdirAll(project, 0o750); err != nil {
		t.Fatalf("mkdir s4: %v", err)
	}
	t.Chdir(project)
	out, err := runCLI("apply", "--with", "editorconfig", "--template-dir", "../tplv2")
	if err != nil {
		t.Fatalf("apply with override failed: %v\n%s", err, out)
	}
	if got := mustRead(t, filepath.Join(project, ".editorconfig")); got != custom {
		t.Fatalf(".editorconfig = %q, want custom override", got)
	}
	source := issue139Source(t, project, "editorconfig")
	if !strings.HasPrefix(source, "override:") {
		t.Fatalf("recorded source = %q, want override:<hash>", source)
	}
	manifestPath := filepath.Join(project, "scbake.toml")
	manifestBefore := mustRead(t, manifestPath)

	out, err = runCLI("update")
	issue139RequireFailure(t, out, err, "editorconfig", "recorded source", source,
		"resolved source", "--reset-template-source", "--template-dir")
	if got := mustRead(t, filepath.Join(project, ".editorconfig")); got != custom {
		t.Fatalf("refused update still modified .editorconfig: %q", got)
	}
	if got := mustRead(t, manifestPath); got != manifestBefore {
		t.Fatalf("refused update modified scbake.toml:\n%s", got)
	}
	issue139RequireCleanDrift(t, project)

	// Same override supplied explicitly: the update succeeds and keeps the
	// custom content. Editing the template inside that override directory is a
	// normal override update, not a source change.
	out, err = runCLI("update", "--template-dir", "../tplv2")
	if err != nil {
		t.Fatalf("update with the recorded override failed: %v\n%s", err, out)
	}
	const custom2 = "root = true\n# CUSTOM 2\n"
	issue139WriteOverride(t, override, custom2)
	out, err = runCLI("update", "--template-dir", "../tplv2")
	if err != nil {
		t.Fatalf("update after editing the recorded override failed: %v\n%s", err, out)
	}
	if got := mustRead(t, filepath.Join(project, ".editorconfig")); got != custom2 {
		t.Fatalf(".editorconfig = %q, want updated override content", got)
	}
	if got := issue139Source(t, project, "editorconfig"); got != source {
		t.Fatalf("override source churned on content edit: %q -> %q", source, got)
	}
	issue139RequireCleanDrift(t, project)

	// drift --repair shares the update guard and refuses without the override.
	t.Chdir(project)
	out, err = runCLI("drift", "--repair")
	issue139RequireFailure(t, out, err, "recorded source", "--template-dir")
	if got := mustRead(t, filepath.Join(project, ".editorconfig")); got != custom2 {
		t.Fatalf("refused drift --repair modified .editorconfig: %q", got)
	}
	out, err = runCLI("drift", "--repair", "--template-dir", "../tplv2")
	if err != nil {
		t.Fatalf("drift --repair with the recorded override failed: %v\n%s", err, out)
	}
	issue139RequireCleanDrift(t, project)
}

// TestIssue139_ConflictingMissingOverrideAndReset covers a missing override, a
// different override directory, and explicit reset/override flag behavior.
func TestIssue139_ConflictingMissingOverrideAndReset(t *testing.T) { //nolint:cyclop // multi-step guard and reset contract
	work := issue139Setup(t)
	overrideA := filepath.Join(work, "tplA")
	overrideB := filepath.Join(work, "tplB")
	emptyOverride := filepath.Join(work, "empty")
	issue139WriteOverride(t, overrideA, "root = true\n# A\n")
	issue139WriteOverride(t, overrideB, "root = true\n# B\n")
	if err := os.MkdirAll(emptyOverride, 0o750); err != nil {
		t.Fatalf("mkdir empty override: %v", err)
	}

	project := filepath.Join(work, "proj")
	if err := os.MkdirAll(project, 0o750); err != nil {
		t.Fatalf("mkdir project: %v", err)
	}
	t.Chdir(project)
	if out, err := runCLI("apply", "--with", "editorconfig", "--template-dir", "../tplA"); err != nil {
		t.Fatalf("apply override A: %v\n%s", err, out)
	}
	sourceA := issue139Source(t, project, "editorconfig")

	// An override directory that supplies no template falls back to built-in,
	// which differs from the recorded override source and is refused.
	out, err := runCLI("update", "--template-dir", "../empty")
	issue139RequireFailure(t, out, err, "recorded source", sourceA, "resolved source", "builtin@")
	// A different override directory has a different source identity and is
	// refused unless the user explicitly resets provenance.
	out, err = runCLI("update", "--template-dir", "../tplB")
	issue139RequireFailure(t, out, err, "recorded source", sourceA, "resolved source", "override:")
	if got := mustRead(t, filepath.Join(project, ".editorconfig")); got != "root = true\n# A\n" {
		t.Fatalf("refused conflicting override changed .editorconfig: %q", got)
	}

	// Dry-run enforces the same guard and a reset dry-run writes nothing.
	out, err = runCLI("update", "--dry-run")
	issue139RequireFailure(t, out, err, "recorded source", sourceA)
	manifestBefore := mustRead(t, filepath.Join(project, "scbake.toml"))
	out, err = runCLI("update", "--dry-run", "--reset-template-source")
	if err != nil {
		t.Fatalf("reset dry-run failed: %v\n%s", err, out)
	}
	if got := mustRead(t, filepath.Join(project, ".editorconfig")); got != "root = true\n# A\n" {
		t.Fatalf("dry-run reset changed .editorconfig: %q", got)
	}
	if got := mustRead(t, filepath.Join(project, "scbake.toml")); got != manifestBefore {
		t.Fatalf("dry-run reset changed scbake.toml:\n%s", got)
	}

	// Explicit reset accepts the built-in resolution and re-records it.
	out, err = runCLI("update", "--reset-template-source")
	if err != nil {
		t.Fatalf("update --reset-template-source failed: %v\n%s", err, out)
	}
	if got := mustRead(t, filepath.Join(project, ".editorconfig")); strings.Contains(got, "# A") {
		t.Fatalf("reset update kept the old override content: %q", got)
	}
	if got := issue139Source(t, project, "editorconfig"); !strings.HasPrefix(got, "builtin@") {
		t.Fatalf("reset source = %q, want builtin@<version>", got)
	}
	issue139RequireCleanDrift(t, project)

	// Adding an override to a built-in project changes the source and is
	// refused until explicitly reset as well.
	builtinProject := filepath.Join(work, "builtin")
	if err := os.MkdirAll(builtinProject, 0o750); err != nil {
		t.Fatalf("mkdir builtin project: %v", err)
	}
	t.Chdir(builtinProject)
	if out, err := runCLI("apply", "--with", "editorconfig"); err != nil {
		t.Fatalf("apply built-in: %v\n%s", err, out)
	}
	out, err = runCLI("update", "--template-dir", "../tplA")
	issue139RequireFailure(t, out, err, "recorded source", "builtin@", "resolved source", "override:")

	// drift --repair --reset-template-source accepts the change and re-records
	// the override source; without --repair the reset flag is rejected.
	out, err = runCLI("drift", "--reset-template-source")
	issue139RequireFailure(t, out, err, "requires --repair")
	t.Chdir(project)
	if out, err := runCLI("apply", "--with", "editorconfig", "--template-dir", "../tplA"); err != nil {
		t.Fatalf("re-apply override A: %v\n%s", err, out)
	}
	out, err = runCLI("drift", "--repair", "--reset-template-source")
	if err != nil {
		t.Fatalf("drift --repair --reset-template-source failed: %v\n%s", err, out)
	}
	if got := issue139Source(t, project, "editorconfig"); !strings.HasPrefix(got, "builtin@") {
		t.Fatalf("drift repair reset source = %q, want builtin@<version>", got)
	}
}

// issue139RegistryServer serves version-specific editorconfig archives.
func issue139RegistryServer(t *testing.T) *httptest.Server {
	t.Helper()
	v1 := testutil.CreateTarGz(map[string]string{
		".editorconfig.tpl": "root = true\n# REGISTRY v1\n",
	})
	v2 := testutil.CreateTarGz(map[string]string{
		".editorconfig.tpl": "root = true\n# REGISTRY v2\n",
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/v1.tar.gz"):
			_, _ = w.Write(v1)
		case strings.Contains(r.URL.Path, "/v2.tar.gz"):
			_, _ = w.Write(v2)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestIssue139_RegistryProvenanceVersionAndNameChange covers registry source
// pinning across a version change and a registry-name change.
func TestIssue139_RegistryProvenanceVersionAndNameChange(t *testing.T) { //nolint:cyclop // multi-step registry provenance contract
	work := issue139Setup(t)
	srv := issue139RegistryServer(t)
	pinV1 := templateTreeDigest(t, map[string]string{".editorconfig.tpl": "root = true\n# REGISTRY v1\n"})
	pinV2 := templateTreeDigest(t, map[string]string{".editorconfig.tpl": "root = true\n# REGISTRY v2\n"})

	if out, err := runCLI("template", "registry", "add", "team", srv.URL, "--version", "v1", "--pin", "editorconfig="+pinV1); err != nil {
		t.Fatalf("registry add v1: %v\n%s", err, out)
	}
	if out, err := runCLI("template", "pull", "editorconfig", "--registry", "team"); err != nil {
		t.Fatalf("pull v1: %v\n%s", err, out)
	}
	if out, err := runCLI("new", "regproj", "--with", "editorconfig"); err != nil {
		t.Fatalf("new with registry template: %v\n%s", err, out)
	}
	project := filepath.Join(work, "regproj")
	if got := issue139Source(t, project, "editorconfig"); !strings.HasPrefix(got, "registry:team@v1#") {
		t.Fatalf("source = %q, want registry:team@v1#<identity>", got)
	}
	if got := mustRead(t, filepath.Join(project, ".editorconfig")); !strings.Contains(got, "# REGISTRY v1") {
		t.Fatalf(".editorconfig = %q, want v1 registry content", got)
	}
	t.Chdir(project)
	if out, err := runCLI("update"); err != nil {
		t.Fatalf("update with unchanged registry source failed: %v\n%s", err, out)
	}

	// Reconfigure and re-pull the same registry at v2.
	for _, args := range [][]string{
		{"template", "registry", "remove", "team"},
		{"template", "registry", "add", "team", srv.URL, "--version", "v2", "--pin", "editorconfig=" + pinV2},
		{"template", "pull", "editorconfig", "--registry", "team"},
	} {
		if out, err := runCLI(args...); err != nil {
			t.Fatalf("scbake %s failed: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	out, err := runCLI("update")
	issue139RequireFailure(t, out, err, "recorded source", "registry:team@v1", "resolved source", "registry:team@v2")
	if got := mustRead(t, filepath.Join(project, ".editorconfig")); !strings.Contains(got, "# REGISTRY v1") {
		t.Fatalf("refused update changed .editorconfig: %q", got)
	}
	out, err = runCLI("update", "--reset-template-source")
	if err != nil {
		t.Fatalf("reset to registry v2 failed: %v\n%s", err, out)
	}
	if got := mustRead(t, filepath.Join(project, ".editorconfig")); !strings.Contains(got, "# REGISTRY v2") {
		t.Fatalf(".editorconfig = %q, want v2 registry content", got)
	}
	if got := issue139Source(t, project, "editorconfig"); !strings.HasPrefix(got, "registry:team@v2#") {
		t.Fatalf("source = %q, want registry:team@v2#<identity>", got)
	}

	// A different registry name supplying the same version is a different
	// source identity too.
	for _, args := range [][]string{
		{"template", "registry", "remove", "team"},
		{"template", "registry", "add", "other", srv.URL, "--version", "v2", "--pin", "editorconfig=" + pinV2},
		{"template", "pull", "editorconfig", "--registry", "other"},
	} {
		if out, err := runCLI(args...); err != nil {
			t.Fatalf("scbake %s failed: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	out, err = runCLI("update")
	issue139RequireFailure(t, out, err, "recorded source", "registry:team@v2", "resolved source", "registry:other@v2")
	issue139RequireCleanDrift(t, project)
}

// TestIssue139_BuiltinProvenanceAndMalformed covers built-in provenance,
// version mismatch, malformed provenance rejection, and legacy migration.
func TestIssue139_BuiltinProvenanceAndMalformed(t *testing.T) { //nolint:cyclop // multi-step built-in and migration contract
	work := issue139Setup(t)
	if out, err := runCLI("new", "builtinproj", "--with", "editorconfig"); err != nil {
		t.Fatalf("new built-in project: %v\n%s", err, out)
	}
	project := filepath.Join(work, "builtinproj")
	manifestPath := filepath.Join(project, "scbake.toml")
	originalSource := issue139Source(t, project, "editorconfig")
	if !strings.HasPrefix(originalSource, "builtin@") {
		t.Fatalf("built-in source = %q, want builtin@<version>", originalSource)
	}
	t.Chdir(project)
	if out, err := runCLI("update"); err != nil {
		t.Fatalf("update built-in project failed: %v\n%s", err, out)
	}

	// A recorded built-in version that differs from this binary is refused
	// unless reset, so an older binary cannot silently downgrade.
	body := strings.Replace(mustRead(t, manifestPath), originalSource, "builtin@v0.0.1", 1)
	mustWrite(t, manifestPath, body)
	out, err := runCLI("update")
	issue139RequireFailure(t, out, err, "recorded source", "builtin@v0.0.1", "resolved source", originalSource)
	out, err = runCLI("update", "--reset-template-source")
	if err != nil {
		t.Fatalf("reset built-in version failed: %v\n%s", err, out)
	}
	if got := issue139Source(t, project, "editorconfig"); got != originalSource {
		t.Fatalf("reset source = %q, want %q", got, originalSource)
	}

	// Malformed provenance fails closed on load instead of being overwritten.
	mustWrite(t, manifestPath, strings.Replace(mustRead(t, manifestPath), originalSource, "override:short", 1))
	fileBefore := mustRead(t, filepath.Join(project, ".editorconfig"))
	out, err = runCLI("update")
	issue139RequireFailure(t, out, err, "templates[0].source", "override:short", "invalid")
	if got := mustRead(t, filepath.Join(project, ".editorconfig")); got != fileBefore {
		t.Fatalf("malformed manifest update changed .editorconfig: %q", got)
	}

	// Legacy manifests without a source field load and migrate on the next
	// mutating run.
	t.Chdir(work)
	if out, err := runCLI("new", "legacyproj", "--with", "editorconfig"); err != nil {
		t.Fatalf("new legacy project: %v\n%s", err, out)
	}
	legacy := filepath.Join(work, "legacyproj")
	legacyManifest := filepath.Join(legacy, "scbake.toml")
	lines := strings.Split(mustRead(t, legacyManifest), "\n")
	filtered := lines[:0]
	for _, line := range lines {
		if !strings.Contains(line, "source =") {
			filtered = append(filtered, line)
		}
	}
	mustWrite(t, legacyManifest, strings.Join(filtered, "\n"))
	if strings.Contains(mustRead(t, legacyManifest), "source =") {
		t.Fatal("failed to strip legacy source field from fixture")
	}
	t.Chdir(legacy)
	if out, err := runCLI("update"); err != nil {
		t.Fatalf("legacy manifest update failed: %v\n%s", err, out)
	}
	migrated := issue139Source(t, legacy, "editorconfig")
	if !strings.HasPrefix(migrated, "builtin@") {
		t.Fatalf("legacy migration source = %q, want builtin@<version>", migrated)
	}
	issue139RequireCleanDrift(t, legacy)
}

// TestIssue139_DriftRepairGuardKeepsWorkingTreeCoherent verifies repair cannot
// silently revert an override when the recorded source is absent and restores
// the custom content when the override is supplied.
func TestIssue139_DriftRepairGuardKeepsWorkingTreeCoherent(t *testing.T) {
	work := issue139Setup(t)
	override := filepath.Join(work, "tpl")
	const custom = "root = true\n# CUSTOM DRIFT\n"
	issue139WriteOverride(t, override, custom)

	project := filepath.Join(work, "driftproj")
	if err := os.MkdirAll(project, 0o750); err != nil {
		t.Fatalf("mkdir project: %v", err)
	}
	t.Chdir(project)
	if out, err := runCLI("apply", "--with", "editorconfig", "--template-dir", "../tpl"); err != nil {
		t.Fatalf("apply override: %v\n%s", err, out)
	}
	editorconfig := filepath.Join(project, ".editorconfig")
	if err := os.Remove(editorconfig); err != nil {
		t.Fatalf("remove .editorconfig: %v", err)
	}

	out, err := runCLI("drift", "--repair")
	issue139RequireFailure(t, out, err, "recorded source", "--template-dir")
	if _, statErr := os.Stat(editorconfig); !os.IsNotExist(statErr) {
		t.Fatalf("refused drift --repair recreated .editorconfig (stat err: %v)", statErr)
	}

	out, err = runCLI("drift", "--repair", "--template-dir", "../tpl")
	if err != nil {
		t.Fatalf("drift --repair with override failed: %v\n%s", err, out)
	}
	if got := mustRead(t, editorconfig); got != custom {
		t.Fatalf("drift repair restored %q, want custom override", got)
	}
	issue139RequireCleanDrift(t, project)
}
