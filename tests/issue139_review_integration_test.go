// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package integration

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"scbake/internal/testutil"
	"strings"
	"sync/atomic"
	"testing"
)

func issue139WriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("creating %s: %v", path, err)
	}
	mustWrite(t, path, content)
}

func issue139InjectSourceAfterLine(t *testing.T, manifestPath, needle, source string) {
	t.Helper()
	lines := strings.Split(mustRead(t, manifestPath), "\n")
	for i, line := range lines {
		if !strings.Contains(line, needle) {
			continue
		}
		indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		injected := append([]string{}, lines[:i+1]...)
		injected = append(injected, indent+`source = "`+source+`"`)
		injected = append(injected, lines[i+1:]...)
		mustWrite(t, manifestPath, strings.Join(injected, "\n"))
		return
	}
	t.Fatalf("line containing %q not found in %s", needle, manifestPath)
}

func issue139ProjectSource(t *testing.T, project, language string) string {
	t.Helper()
	m := decodeManifest(t, project)
	for _, p := range m.Projects {
		if p.Language == language {
			return p.Source
		}
	}
	t.Fatalf("project language %q not recorded in %s: %+v",
		language, filepath.Join(project, "scbake.toml"), m.Projects)
	return ""
}

func issue139ArchiveServer(t *testing.T, filesByVersion map[string]map[string]string) *httptest.Server {
	t.Helper()
	archives := make(map[string][]byte, len(filesByVersion))
	for version, files := range filesByVersion {
		archives[version] = testutil.CreateTarGz(files)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for version, archive := range archives {
			if strings.Contains(r.URL.Path, "/"+version+".tar.gz") || strings.HasSuffix(r.URL.Path, "/"+version+".tar.gz") {
				_, _ = w.Write(archive)
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestIssue139ReviewMixedOverrideRegistryVersion is the reviewer's mixed-tier
// reproducer: an override supplies Dockerfile.tpl while the registry supplies
// devcontainer.json.tpl. A registry version bump or removal must be refused
// even when the override hash is unchanged.
//
//nolint:cyclop // multi-step mixed-tier provenance regression
func TestIssue139ReviewMixedOverrideRegistryVersion(t *testing.T) {
	work := issue139Setup(t)
	override := filepath.Join(work, "ovr")
	issue139WriteFile(t, filepath.Join(override, "Dockerfile.tpl"), "FROM override\n")
	srv := issue139ArchiveServer(t, map[string]map[string]string{
		"v1": {"devcontainer.json.tpl": "{\"version\":\"v1\"}\n"},
		"v2": {"devcontainer.json.tpl": "{\"version\":\"v2\"}\n"},
	})
	pinV1 := templateTreeDigest(t, map[string]string{"devcontainer.json.tpl": "{\"version\":\"v1\"}\n"})
	pinV2 := templateTreeDigest(t, map[string]string{"devcontainer.json.tpl": "{\"version\":\"v2\"}\n"})

	for _, args := range [][]string{
		{"template", "registry", "add", "team", srv.URL, "--version", "v1", "--pin", "devcontainer=" + pinV1},
		{"template", "pull", "devcontainer", "--registry", "team"},
		{"new", "mixed", "--with", "devcontainer", "--template-dir", override},
	} {
		if out, err := runCLI(args...); err != nil {
			t.Fatalf("scbake %s failed: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	project := filepath.Join(work, "mixed")
	dockerfile := filepath.Join(project, ".devcontainer", "Dockerfile")
	devcontainerJSON := filepath.Join(project, ".devcontainer", "devcontainer.json")
	if got := mustRead(t, dockerfile); got != "FROM override\n" {
		t.Fatalf("Dockerfile = %q, want override content", got)
	}
	if got := mustRead(t, devcontainerJSON); !strings.Contains(got, `"v1"`) {
		t.Fatalf("devcontainer.json = %q, want v1 registry content", got)
	}
	source := issue139Source(t, project, "devcontainer")
	if !strings.Contains(source, "override:") || !strings.Contains(source, "registry:team@v1#") {
		t.Fatalf("mixed source = %q, want override and registry:team@v1 descriptors", source)
	}

	for _, args := range [][]string{
		{"template", "registry", "remove", "team"},
		{"template", "registry", "add", "team", srv.URL, "--version", "v2", "--pin", "devcontainer=" + pinV2},
		{"template", "pull", "devcontainer", "--registry", "team"},
	} {
		if out, err := runCLI(args...); err != nil {
			t.Fatalf("scbake %s failed: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	t.Chdir(project)
	out, err := runCLI("update", "--template-dir", override)
	issue139RequireFailure(t, out, err, "recorded source", "registry:team@v1", "resolved source", "registry:team@v2")
	if got := mustRead(t, devcontainerJSON); !strings.Contains(got, `"v1"`) {
		t.Fatalf("refused update rewrote registry-supplied file: %q", got)
	}
	if got := mustRead(t, dockerfile); got != "FROM override\n" {
		t.Fatalf("refused update rewrote override-supplied file: %q", got)
	}

	out, err = runCLI("update", "--template-dir", override, "--reset-template-source")
	if err != nil {
		t.Fatalf("reset update failed: %v\n%s", err, out)
	}
	if got := mustRead(t, devcontainerJSON); !strings.Contains(got, `"v2"`) {
		t.Fatalf("reset update did not apply v2 content: %q", got)
	}
	source = issue139Source(t, project, "devcontainer")
	if !strings.Contains(source, "override:") || !strings.Contains(source, "registry:team@v2#") {
		t.Fatalf("updated mixed source = %q, want override and registry:team@v2", source)
	}

	// Removing the registry under a still-present override must also be
	// detected instead of silently falling back to built-in for its file.
	if out, err := runCLI("template", "registry", "remove", "team"); err != nil {
		t.Fatalf("registry remove: %v\n%s", err, out)
	}
	out, err = runCLI("update", "--template-dir", override)
	issue139RequireFailure(t, out, err, "recorded source", "registry:team@v2", "resolved source", "builtin@")
	if got := mustRead(t, devcontainerJSON); !strings.Contains(got, `"v2"`) {
		t.Fatalf("refused removal update changed devcontainer.json: %q", got)
	}
	out, err = runCLI("update", "--template-dir", override, "--reset-template-source")
	if err != nil {
		t.Fatalf("reset after registry removal failed: %v\n%s", err, out)
	}
	source = issue139Source(t, project, "devcontainer")
	if !strings.Contains(source, "override:") || !strings.Contains(source, "builtin@") {
		t.Fatalf("removed-registry source = %q, want override and builtin descriptors", source)
	}
	if got := mustRead(t, dockerfile); got != "FROM override\n" {
		t.Fatalf("override file changed after registry removal: %q", got)
	}
}

// TestIssue139ReviewUnversionedRegistryRepull covers the unversioned cache
// identity: re-pulling changed content under the same registry name must not
// stay at the same source value.
//
//nolint:cyclop // multi-step cache identity regression
func TestIssue139ReviewUnversionedRegistryRepull(t *testing.T) {
	work := issue139Setup(t)
	var current atomic.Value
	setArchive := func(content string) {
		current.Store(testutil.CreateTarGz(map[string]string{".editorconfig.tpl": content}))
	}
	setArchive("root = true\n# UNVERSIONED v1\n")
	pinV1 := templateTreeDigest(t, map[string]string{".editorconfig.tpl": "root = true\n# UNVERSIONED v1\n"})
	pinV2 := templateTreeDigest(t, map[string]string{".editorconfig.tpl": "root = true\n# UNVERSIONED v2\n"})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(current.Load().([]byte))
	}))
	t.Cleanup(srv.Close)

	for _, args := range [][]string{
		{"template", "registry", "add", "team", srv.URL, "--pin", "editorconfig=" + pinV1},
		{"template", "pull", "editorconfig", "--registry", "team"},
		{"new", "unver", "--with", "editorconfig"},
	} {
		if out, err := runCLI(args...); err != nil {
			t.Fatalf("scbake %s failed: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	project := filepath.Join(work, "unver")
	oldSource := issue139Source(t, project, "editorconfig")
	if !strings.HasPrefix(oldSource, "registry:team@#") || strings.Contains(oldSource, "latest") {
		t.Fatalf("unversioned source = %q, want registry:team@#<identity> without a latest sentinel", oldSource)
	}
	t.Chdir(project)
	if out, err := runCLI("update"); err != nil {
		t.Fatalf("unchanged unversioned update failed: %v\n%s", err, out)
	}

	setArchive("root = true\n# UNVERSIONED v2\n")
	for _, args := range [][]string{
		{"template", "registry", "remove", "team"},
		{"template", "registry", "add", "team", srv.URL, "--pin", "editorconfig=" + pinV2},
		{"template", "pull", "editorconfig", "--registry", "team"},
	} {
		if out, err := runCLI(args...); err != nil {
			t.Fatalf("scbake %s failed: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	out, err := runCLI("update")
	issue139RequireFailure(t, out, err, "recorded source", oldSource, "resolved source")
	editorconfig := filepath.Join(project, ".editorconfig")
	if got := mustRead(t, editorconfig); !strings.Contains(got, "UNVERSIONED v1") {
		t.Fatalf("refused update rewrote .editorconfig: %q", got)
	}
	out, err = runCLI("update", "--reset-template-source")
	if err != nil {
		t.Fatalf("reset unversioned update failed: %v\n%s", err, out)
	}
	if got := mustRead(t, editorconfig); !strings.Contains(got, "UNVERSIONED v2") {
		t.Fatalf(".editorconfig = %q, want v2 content", got)
	}
	if got := issue139Source(t, project, "editorconfig"); got == oldSource || !strings.HasPrefix(got, "registry:team@#") {
		t.Fatalf("re-pull source = %q, want a new registry:team@#<identity>", got)
	}
}

// TestIssue139ReviewRegistryURLChange verifies that changing only the
// registry URL (same name, version, and template content) changes the verified
// cache identity and is refused by update until reset.
func TestIssue139ReviewRegistryURLChange(t *testing.T) {
	work := issue139Setup(t)
	archive := testutil.CreateTarGz(map[string]string{
		".editorconfig.tpl": "root = true\n# URL IDENTITY\n",
	})
	newServer := func() *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(archive)
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	srvA, srvB := newServer(), newServer()
	pin := templateTreeDigest(t, map[string]string{".editorconfig.tpl": "root = true\n# URL IDENTITY\n"})

	for _, args := range [][]string{
		{"template", "registry", "add", "same", srvA.URL, "--version", "v1", "--pin", "editorconfig=" + pin},
		{"template", "pull", "editorconfig", "--registry", "same"},
		{"new", "urlproj", "--with", "editorconfig"},
	} {
		if out, err := runCLI(args...); err != nil {
			t.Fatalf("scbake %s failed: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	project := filepath.Join(work, "urlproj")
	oldSource := issue139Source(t, project, "editorconfig")
	if !strings.HasPrefix(oldSource, "registry:same@v1#") {
		t.Fatalf("source = %q, want registry:same@v1#<identity>", oldSource)
	}

	for _, args := range [][]string{
		{"template", "registry", "remove", "same"},
		{"template", "registry", "add", "same", srvB.URL, "--version", "v1", "--pin", "editorconfig=" + pin},
		{"template", "pull", "editorconfig", "--registry", "same"},
	} {
		if out, err := runCLI(args...); err != nil {
			t.Fatalf("scbake %s failed: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	t.Chdir(project)
	out, err := runCLI("update")
	issue139RequireFailure(t, out, err, "recorded source", oldSource, "resolved source")
	if got := mustRead(t, filepath.Join(project, ".editorconfig")); !strings.Contains(got, "URL IDENTITY") {
		t.Fatalf("refused URL-change update rewrote .editorconfig: %q", got)
	}
}

// TestIssue139ReviewRegistrySameVersionContentChange covers same-name/same-
// version content changes and the separation of a literal "latest" version
// from an unversioned registry.
func TestIssue139ReviewRegistrySameVersionContentChange(t *testing.T) {
	work := issue139Setup(t)
	var current atomic.Value
	setArchive := func(content string) {
		current.Store(testutil.CreateTarGz(map[string]string{".editorconfig.tpl": content}))
	}
	setArchive("root = true\n# SAME VERSION v1\n")
	pinV1 := templateTreeDigest(t, map[string]string{".editorconfig.tpl": "root = true\n# SAME VERSION v1\n"})
	pinChanged := templateTreeDigest(t, map[string]string{".editorconfig.tpl": "root = true\n# SAME VERSION v1-changed\n"})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(current.Load().([]byte))
	}))
	t.Cleanup(srv.Close)

	for _, args := range [][]string{
		{"template", "registry", "add", "same", srv.URL, "--version", "v1", "--pin", "editorconfig=" + pinV1},
		{"template", "pull", "editorconfig", "--registry", "same"},
		{"new", "samever", "--with", "editorconfig"},
	} {
		if out, err := runCLI(args...); err != nil {
			t.Fatalf("scbake %s failed: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	project := filepath.Join(work, "samever")
	oldSource := issue139Source(t, project, "editorconfig")
	if !strings.HasPrefix(oldSource, "registry:same@v1#") {
		t.Fatalf("versioned source = %q, want registry:same@v1#<identity>", oldSource)
	}

	setArchive("root = true\n# SAME VERSION v1-changed\n")
	for _, args := range [][]string{
		{"template", "registry", "remove", "same"},
		{"template", "registry", "add", "same", srv.URL, "--version", "v1", "--pin", "editorconfig=" + pinChanged},
		{"template", "pull", "editorconfig", "--registry", "same"},
	} {
		if out, err := runCLI(args...); err != nil {
			t.Fatalf("scbake %s failed: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	t.Chdir(project)
	out, err := runCLI("update")
	issue139RequireFailure(t, out, err, "recorded source", oldSource, "resolved source")
	if got := mustRead(t, filepath.Join(project, ".editorconfig")); !strings.Contains(got, "SAME VERSION v1\n") {
		t.Fatalf("refused same-version update rewrote .editorconfig: %q", got)
	}

	// A registry with the literal configured version "latest" has a distinct
	// source string from an unversioned registry.
	t.Chdir(work)
	for _, args := range [][]string{
		{"template", "registry", "remove", "same"},
		{"template", "registry", "add", "same", srv.URL, "--version", "latest", "--pin", "editorconfig=" + pinChanged},
		{"template", "pull", "editorconfig", "--registry", "same"},
		{"new", "literal-latest", "--with", "editorconfig"},
	} {
		if out, err := runCLI(args...); err != nil {
			t.Fatalf("scbake %s failed: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	literalSource := issue139Source(t, filepath.Join(work, "literal-latest"), "editorconfig")
	if !strings.HasPrefix(literalSource, "registry:same@latest#") {
		t.Fatalf("literal latest source = %q, want registry:same@latest#<identity>", literalSource)
	}
}

// TestIssue139ReviewLanguagePackOverrideGuard covers the original downgrade
// bug for Go language-pack templates.
//
//nolint:cyclop // multi-step language provenance regression
func TestIssue139ReviewLanguagePackOverrideGuard(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	work := issue139Setup(t)
	override := filepath.Join(work, "go-ovr")
	issue139WriteFile(t, filepath.Join(override, "gitignore.tpl"), "# CUSTOM GITIGNORE\n")
	issue139WriteFile(t, filepath.Join(override, "main.go.tpl"), "package main\n// CUSTOM MAIN\n")

	if out, err := runCLI("new", "langproj", "--lang", "go", "--template-dir", override); err != nil {
		t.Fatalf("new go project with override failed: %v\n%s", err, out)
	}
	project := filepath.Join(work, "langproj")
	source := issue139ProjectSource(t, project, "go")
	if !strings.HasPrefix(source, "override:") {
		t.Fatalf("project source = %q, want override:<hash>", source)
	}
	mainGo := filepath.Join(project, "main.go")
	gitignore := filepath.Join(project, ".gitignore")
	if got := mustRead(t, mainGo); !strings.Contains(got, "CUSTOM MAIN") {
		t.Fatalf("main.go = %q, want override content", got)
	}
	manifestBefore := mustRead(t, filepath.Join(project, "scbake.toml"))

	t.Chdir(project)
	out, err := runCLI("update")
	issue139RequireFailure(t, out, err, "language", "go", "recorded source", source, "resolved source", "builtin@")
	if got := mustRead(t, mainGo); !strings.Contains(got, "CUSTOM MAIN") {
		t.Fatalf("refused language update rewrote main.go: %q", got)
	}
	if got := mustRead(t, gitignore); !strings.Contains(got, "CUSTOM GITIGNORE") {
		t.Fatalf("refused language update rewrote .gitignore: %q", got)
	}
	if got := mustRead(t, filepath.Join(project, "scbake.toml")); got != manifestBefore {
		t.Fatalf("refused language update changed scbake.toml:\n%s", got)
	}
	if out, err := runCLI("update", "--template-dir", override); err != nil {
		t.Fatalf("update with recorded language override failed: %v\n%s", err, out)
	}
	out, err = runCLI("update", "--reset-template-source")
	if err != nil {
		t.Fatalf("reset language source failed: %v\n%s", err, out)
	}
	if got := mustRead(t, mainGo); strings.Contains(got, "CUSTOM MAIN") {
		t.Fatalf("reset language update kept override main.go: %q", got)
	}
	if got := issue139ProjectSource(t, project, "go"); !strings.HasPrefix(got, "builtin@") {
		t.Fatalf("reset project source = %q, want builtin@<version>", got)
	}
	issue139RequireCleanDrift(t, project)
}

// TestIssue139ReviewLanguagePackRegistryGuard covers registry provenance for
// language-pack template files.
//
//nolint:cyclop // multi-step language registry provenance regression
func TestIssue139ReviewLanguagePackRegistryGuard(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	work := issue139Setup(t)
	srv := issue139ArchiveServer(t, map[string]map[string]string{
		"v1": {"main.go.tpl": "package main\n// REGISTRY GO v1\n"},
		"v2": {"main.go.tpl": "package main\n// REGISTRY GO v2\n"},
	})
	pinV1 := templateTreeDigest(t, map[string]string{"main.go.tpl": "package main\n// REGISTRY GO v1\n"})
	pinV2 := templateTreeDigest(t, map[string]string{"main.go.tpl": "package main\n// REGISTRY GO v2\n"})
	for _, args := range [][]string{
		{"template", "registry", "add", "team", srv.URL, "--version", "v1", "--pin", "go=" + pinV1},
		{"template", "pull", "go", "--registry", "team"},
		{"new", "langreg", "--lang", "go"},
	} {
		if out, err := runCLI(args...); err != nil {
			t.Fatalf("scbake %s failed: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	project := filepath.Join(work, "langreg")
	source := issue139ProjectSource(t, project, "go")
	if !strings.Contains(source, "registry:team@v1#") || !strings.Contains(source, "builtin@") {
		t.Fatalf("language registry source = %q, want registry and builtin descriptors", source)
	}
	mainGo := filepath.Join(project, "main.go")
	if got := mustRead(t, mainGo); !strings.Contains(got, "REGISTRY GO v1") {
		t.Fatalf("main.go = %q, want registry v1 content", got)
	}
	for _, args := range [][]string{
		{"template", "registry", "remove", "team"},
		{"template", "registry", "add", "team", srv.URL, "--version", "v2", "--pin", "go=" + pinV2},
		{"template", "pull", "go", "--registry", "team"},
	} {
		if out, err := runCLI(args...); err != nil {
			t.Fatalf("scbake %s failed: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	t.Chdir(project)
	out, err := runCLI("update")
	issue139RequireFailure(t, out, err, "language", "go", "recorded source", "registry:team@v1", "resolved source", "registry:team@v2")
	if got := mustRead(t, mainGo); !strings.Contains(got, "REGISTRY GO v1") {
		t.Fatalf("refused language registry update rewrote main.go: %q", got)
	}
	out, err = runCLI("update", "--reset-template-source")
	if err != nil {
		t.Fatalf("reset language registry update failed: %v\n%s", err, out)
	}
	if got := mustRead(t, mainGo); !strings.Contains(got, "REGISTRY GO v2") {
		t.Fatalf("main.go = %q, want registry v2 content", got)
	}
}

// TestIssue139ReviewRegistryExtendedNameAndVersion verifies that names with
// @/spaces and versions with slash/colon accepted by registry add/pull work
// through provenance resolution and manifest load.
func TestIssue139ReviewRegistryExtendedNameAndVersion(t *testing.T) {
	work := issue139Setup(t)
	srv := issue139ArchiveServer(t, map[string]map[string]string{
		"rel/1:beta": {".editorconfig.tpl": "root = true\n# EXTENDED\n"},
	})
	pin := templateTreeDigest(t, map[string]string{".editorconfig.tpl": "root = true\n# EXTENDED\n"})
	for _, args := range [][]string{
		{"template", "registry", "add", "team @ corp", srv.URL, "--version", "rel/1:beta", "--pin", "editorconfig=" + pin},
		{"template", "pull", "editorconfig", "--registry", "team @ corp"},
		{"new", "weird", "--with", "editorconfig"},
	} {
		if out, err := runCLI(args...); err != nil {
			t.Fatalf("scbake %s failed: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	project := filepath.Join(work, "weird")
	source := issue139Source(t, project, "editorconfig")
	if !strings.HasPrefix(source, "registry:team%20%40%20corp@rel/1:beta#") {
		t.Fatalf("extended source = %q, want encoded registry name/version", source)
	}
	t.Chdir(project)
	if out, err := runCLI("update"); err != nil {
		t.Fatalf("update over extended registry name/version failed: %v\n%s", err, out)
	}
}

// TestIssue139ReviewOverrideIdentityPortableAcrossRoots verifies the
// relative-to-manifest-root override hash is stable across clones with the
// same layout, while each clone can still update with its own relative
// override path.
func TestIssue139ReviewOverrideIdentityPortableAcrossRoots(t *testing.T) {
	work := issue139Setup(t)
	setup := func(name string) (root, override string) {
		base := filepath.Join(work, name)
		override = filepath.Join(base, "tpl")
		issue139WriteFile(t, filepath.Join(override, ".editorconfig.tpl"), "root = true\n# PORTABLE\n")
		root = filepath.Join(base, "s4")
		if err := os.MkdirAll(root, 0o750); err != nil {
			t.Fatalf("mkdir root: %v", err)
		}
		return root, override
	}
	rootA, _ := setup("clone-a")
	rootB, _ := setup("clone-b")

	for _, root := range []string{rootA, rootB} {
		t.Chdir(root)
		if out, err := runCLI("apply", "--with", "editorconfig", "--template-dir", "../tpl"); err != nil {
			t.Fatalf("apply in %s failed: %v\n%s", root, err, out)
		}
	}
	sourceA := issue139Source(t, rootA, "editorconfig")
	sourceB := issue139Source(t, rootB, "editorconfig")
	if sourceA != sourceB {
		t.Fatalf("override source differs across clones: %q != %q", sourceA, sourceB)
	}
	for _, root := range []string{rootA, rootB} {
		t.Chdir(root)
		if out, err := runCLI("update", "--template-dir", "../tpl"); err != nil {
			t.Fatalf("update with relative override in %s failed: %v\n%s", root, err, out)
		}
	}
}

// TestIssue139ReviewNoTemplateLanguageOmitsSource verifies a language pack
// with no overridable template files (Svelte) does not record a spurious
// build-version source in the manifest.
func TestIssue139ReviewNoTemplateLanguageOmitsSource(t *testing.T) {
	skipUnlessShellFixture(t)
	work := issue139Setup(t)
	binDir := installFakeNpm(t, work)
	out, err := runScbake(t, work, binDir, "new", "svproj", "--lang", "svelte")
	if err != nil {
		t.Fatalf("new --lang svelte failed: %v\n%s", err, out)
	}
	project := filepath.Join(work, "svproj")
	if source := issue139ProjectSource(t, project, "svelte"); source != "" {
		t.Fatalf("svelte project source = %q, want omitted", source)
	}
	if raw := mustRead(t, filepath.Join(project, "scbake.toml")); strings.Contains(raw, "source =") {
		t.Fatalf("svelte manifest recorded a source field:\n%s", raw)
	}
	out, err = runScbake(t, project, binDir, "update")
	if err != nil {
		t.Fatalf("update over sourceless language project failed: %v\n%s", err, out)
	}

	// A stale source for a handler that now has no overridable files is
	// refused first, then cleared by an explicit reset so a subsequent plain
	// update succeeds.
	manifestPath := filepath.Join(project, "scbake.toml")
	issue139InjectSourceAfterLine(t, manifestPath, `language = "svelte"`, "builtin@old")
	out, err = runScbake(t, project, binDir, "update")
	issue139RequireFailure(t, out, err, "language", "svelte", "recorded source", "builtin@old", "resolved source")
	out, err = runScbake(t, project, binDir, "update", "--reset-template-source")
	if err != nil {
		t.Fatalf("reset over sourceless language project failed: %v\n%s", err, out)
	}
	if source := issue139ProjectSource(t, project, "svelte"); source != "" {
		t.Fatalf("reset left project source %q, want cleared", source)
	}
	if raw := mustRead(t, manifestPath); strings.Contains(raw, "source =") {
		t.Fatalf("reset left source field in manifest:\n%s", raw)
	}
	if out, err := runScbake(t, project, binDir, "update"); err != nil {
		t.Fatalf("plain update after reset failed: %v\n%s", err, out)
	}
}

// TestIssue139ReviewNoTemplateHandlerResetClearsStaleSource covers the same
// reset-clears-source contract for a tooling template with no overridable
// template files (git).
func TestIssue139ReviewNoTemplateHandlerResetClearsStaleSource(t *testing.T) {
	work := issue139Setup(t)
	if out, err := runCLI("new", "gitproj", "--with", "git"); err != nil {
		t.Fatalf("new git project failed: %v\n%s", err, out)
	}
	project := filepath.Join(work, "gitproj")
	if source := issue139Source(t, project, "git"); source != "" {
		t.Fatalf("git template source = %q, want omitted", source)
	}
	manifestPath := filepath.Join(project, "scbake.toml")
	issue139InjectSourceAfterLine(t, manifestPath, `name = "git"`, "builtin@old")
	t.Chdir(project)
	out, err := runCLI("update")
	issue139RequireFailure(t, out, err, "template", "git", "recorded source", "builtin@old", "resolved source")
	out, err = runCLI("update", "--reset-template-source")
	if err != nil {
		t.Fatalf("reset git template source failed: %v\n%s", err, out)
	}
	if source := issue139Source(t, project, "git"); source != "" {
		t.Fatalf("reset left git source %q, want cleared", source)
	}
	if raw := mustRead(t, manifestPath); strings.Contains(raw, "source =") {
		t.Fatalf("reset left source field in git manifest:\n%s", raw)
	}
	if out, err := runCLI("update"); err != nil {
		t.Fatalf("plain update after git reset failed: %v\n%s", err, out)
	}
}
