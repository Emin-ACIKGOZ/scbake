// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"scbake/internal/filesystem/transaction"
	"scbake/internal/manifest"
	"scbake/internal/types"
	"scbake/internal/ui"
	"scbake/internal/util/fileutil"
	"scbake/pkg/templates"
	"strings"
	"testing"
)

// TestCheckTemplateCompatibility verifies the language gate rejects a
// language-specific template for an unrelated project while allowing
// compatible, language-agnostic, no-language, and unknown custom handlers.
func TestCheckTemplateCompatibility(t *testing.T) { //nolint:cyclop // table of independent compatibility rules
	t.Run("rejects incompatible language", func(t *testing.T) {
		err := CheckTemplateCompatibility([]string{"svelte_linter"}, []string{"go"}, false)
		if err == nil {
			t.Fatal("svelte_linter on go = nil, want incompatibility error")
		}
		for _, want := range []string{"svelte_linter", "go", "svelte", "supported languages: svelte", "--force"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error = %q, want it to contain %q", err, want)
			}
		}
	})

	t.Run("compatible language", func(t *testing.T) {
		if err := CheckTemplateCompatibility([]string{"svelte_linter"}, []string{"svelte"}, false); err != nil {
			t.Fatalf("svelte_linter on svelte = %v, want nil", err)
		}
	})

	t.Run("language agnostic template", func(t *testing.T) {
		if err := CheckTemplateCompatibility([]string{"editorconfig"}, []string{"go"}, false); err != nil {
			t.Fatalf("editorconfig on go = %v, want nil", err)
		}
	})

	t.Run("unknown target language allows template", func(t *testing.T) {
		if err := CheckTemplateCompatibility([]string{"svelte_linter"}, nil, false); err != nil {
			t.Fatalf("svelte_linter with unknown language = %v, want nil", err)
		}
		if err := CheckTemplateCompatibility([]string{"svelte_linter"}, []string{""}, false); err != nil {
			t.Fatalf("svelte_linter with empty language = %v, want nil", err)
		}
	})

	t.Run("custom handler without metadata allows template", func(t *testing.T) {
		const name = "compat-test-custom-template"
		templates.Register(name, noMetadataTestHandler{})
		if err := CheckTemplateCompatibility([]string{name}, []string{"go"}, false); err != nil {
			t.Fatalf("custom handler on go = %v, want nil", err)
		}
	})

	t.Run("multiple languages allowed when any matches", func(t *testing.T) {
		if err := CheckTemplateCompatibility([]string{"svelte_linter"}, []string{"go", "svelte"}, false); err != nil {
			t.Fatalf("svelte_linter on mixed go+svelte = %v, want nil", err)
		}
	})

	t.Run("multiple incompatible templates aggregated", func(t *testing.T) {
		err := CheckTemplateCompatibility([]string{"svelte_linter", "maven_linter"}, []string{"go"}, false)
		if err == nil {
			t.Fatal("incompatible selection = nil, want error")
		}
		for _, want := range []string{"svelte_linter", "maven_linter", "go", "--force"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error = %q, want it to contain %q", err, want)
			}
		}
	})

	t.Run("unknown template wins over compatibility", func(t *testing.T) {
		err := CheckTemplateCompatibility([]string{"svelte_linter", "compat-missing-template"}, []string{"go"}, false)
		if err == nil || !strings.Contains(err.Error(), "unknown template") {
			t.Fatalf("error = %v, want unknown template error", err)
		}
	})
}

// TestCheckTemplateCompatibilityForceWarns verifies --force reports the
// incompatibility on stderr and lets the selection continue.
func TestCheckTemplateCompatibilityForceWarns(t *testing.T) {
	var err error
	stdout, stderr := captureManageOutput(t, func() {
		err = CheckTemplateCompatibility([]string{"svelte_linter"}, []string{"go"}, true)
	})
	if err != nil {
		t.Fatalf("forced compatibility check = %v, want nil", err)
	}
	if stdout != "" {
		t.Errorf("forced warning wrote stdout: %q", stdout)
	}
	for _, want := range []string{"Warning", "svelte_linter", "go", "svelte", "--force"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("forced warning stderr = %q, want it to contain %q", stderr, want)
		}
	}
}

// TestTargetProjectLanguages verifies scoped monorepo language discovery and
// that invalid manifest entries are left for normal manifest validation.
func TestTargetProjectLanguages(t *testing.T) {
	m := &types.Manifest{
		Projects: []types.Project{
			{Name: "api", Path: "services/api", Language: "go"},
			{Name: "nested", Path: "services/api/sub", Language: "go"},
			{Name: "web", Path: "apps/web", Language: "svelte"},
			{Name: "prefix", Path: "services/apix", Language: "spring"},
			{Name: "invalid", Path: "bad", Language: "go); rm -rf /"},
		},
	}
	cases := []struct {
		name        string
		rc          RunContext
		projectPath string
		want        []string
	}{
		{name: "root covers all valid projects", rc: RunContext{}, projectPath: ".", want: []string{"go", "spring", "svelte"}},
		{name: "exact subproject and nested boundary", rc: RunContext{}, projectPath: "services/api", want: []string{"go"}},
		{name: "nested projects included", rc: RunContext{}, projectPath: "services/api/sub", want: []string{"go"}},
		{name: "unrelated target is unknown", rc: RunContext{}, projectPath: "docs", want: []string{}},
		{name: "explicit lang included", rc: RunContext{LangFlag: "rust"}, projectPath: "apps/web", want: []string{"rust", "svelte"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := targetProjectLanguages(tc.rc, m, tc.projectPath)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("targetProjectLanguages = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestTargetProjectLanguagesEnclosingFallback verifies a nested target inside a
// recorded manifest project inherits the deepest enclosing project's language
// when no project matches at or below the target.
func TestTargetProjectLanguagesEnclosingFallback(t *testing.T) {
	m := &types.Manifest{
		Projects: []types.Project{
			{Name: "root", Path: ".", Language: "go"},
			{Name: "api", Path: "services/api", Language: "spring"},
			{Name: "web", Path: "apps/web", Language: "svelte"},
		},
	}
	cases := []struct {
		name        string
		rc          RunContext
		projectPath string
		want        []string
	}{
		{name: "nested below root project", rc: RunContext{}, projectPath: "docs", want: []string{"go"}},
		{name: "deepest enclosing project wins", rc: RunContext{}, projectPath: "services/api/sub", want: []string{"spring"}},
		{name: "explicit lang preserved with fallback", rc: RunContext{LangFlag: "rust"}, projectPath: "services/api/sub", want: []string{"rust", "spring"}},
		{name: "exact project does not inherit enclosing root", rc: RunContext{}, projectPath: "apps/web", want: []string{"svelte"}},
		{name: "root target includes all projects", rc: RunContext{}, projectPath: ".", want: []string{"go", "spring", "svelte"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := targetProjectLanguages(tc.rc, m, tc.projectPath)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("targetProjectLanguages = %v, want %v", got, tc.want)
			}
		})
	}
}

type noMetadataTestHandler struct{}

func (noMetadataTestHandler) GetTasks(string, string, string) ([]types.Task, error) {
	return nil, nil
}

// languageRestrictedTask creates a marker file; it lets the force path run
// without invoking any external toolchain.
type languageRestrictedTask struct {
	path string
}

func (t *languageRestrictedTask) Description() string              { return "language restricted marker" }
func (t *languageRestrictedTask) Priority() int                    { return int(types.PrioLinter) }
func (t *languageRestrictedTask) Validate(types.TaskContext) error { return nil }

func (t *languageRestrictedTask) Execute(tc types.TaskContext) error {
	if tc.Tx != nil {
		if err := tc.Tx.TrackWrite(t.path, []byte("created\n")); err != nil {
			return err
		}
	}
	return os.WriteFile(t.path, []byte("created\n"), fileutil.PrivateFilePerms)
}

type languageRestrictedHandler struct {
	target string
	meta   types.TemplateMetadata
}

func (h languageRestrictedHandler) TemplateMetadata() types.TemplateMetadata { return h.meta }
func (h languageRestrictedHandler) SupportsLanguage(language string) bool {
	return h.meta.SupportsLanguage(language)
}
func (h languageRestrictedHandler) GetTasks(string, string, string) ([]types.Task, error) {
	return []types.Task{&languageRestrictedTask{path: h.target}}, nil
}

// TestRunApplyCompatibilityPreflight verifies apply rejects an incompatible
// template before planning or transaction state, and that --force warns and
// still executes the plan.
func TestRunApplyCompatibilityPreflight(t *testing.T) { //nolint:cyclop // regression covers reject and force-warn paths
	const templateName = "compat-test-gated-template"
	root := t.TempDir()
	marker := filepath.Join(root, "gated.txt")
	templates.Register(templateName, languageRestrictedHandler{
		target: marker,
		meta: types.TemplateMetadata{
			Description:        "test gated template",
			SupportedLanguages: []string{"svelte"},
		},
	})
	if err := os.WriteFile(filepath.Join(root, fileutil.ManifestFileName),
		[]byte("[[projects]]\nname = \"api\"\npath = \".\"\nlanguage = \"go\"\n"), fileutil.PrivateFilePerms); err != nil {
		t.Fatal(err)
	}

	rc := RunContext{
		TargetPath:       root,
		ManifestPathArg:  ".",
		WithFlag:         []string{templateName},
		ConflictStrategy: types.ConflictOverwrite,
	}
	err := RunApply(rc, ui.NewPlainReporter(5, false))
	if err == nil || !strings.Contains(err.Error(), "does not support") {
		t.Fatalf("RunApply incompatibility error = %v, want language incompatibility", err)
	}
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Errorf("incompatible apply executed its task (stat err: %v)", statErr)
	}
	if _, statErr := os.Stat(filepath.Join(root, fileutil.InternalDir)); !os.IsNotExist(statErr) {
		t.Errorf("incompatible apply created transaction state (stat err: %v)", statErr)
	}

	rc.Force = true
	var runErr error
	_, stderr := captureManageOutput(t, func() {
		runErr = RunApply(rc, ui.NewPlainReporter(5, false))
	})
	if runErr != nil {
		t.Fatalf("forced RunApply = %v, want nil; stderr: %s", runErr, stderr)
	}
	if !strings.Contains(stderr, "Warning") || !strings.Contains(stderr, "--force") {
		t.Errorf("forced RunApply stderr = %q, want a --force warning", stderr)
	}
	if _, statErr := os.Stat(marker); statErr != nil {
		t.Errorf("forced apply did not execute its task: %v", statErr)
	}

	m, _, loadErr := manifest.Load(root)
	if loadErr != nil {
		t.Fatalf("loading manifest after forced apply: %v", loadErr)
	}
	if len(m.Projects) != 1 || m.Projects[0].Language != "go" {
		t.Errorf("forced apply changed project metadata: %+v", m.Projects)
	}
}

type predicateOverrideConflictHandler struct {
	meta types.TemplateMetadata
}

func (predicateOverrideConflictHandler) GetTasks(string, string, string) ([]types.Task, error) {
	return nil, nil
}

func (h predicateOverrideConflictHandler) TemplateMetadata() types.TemplateMetadata {
	return h.meta
}

func (predicateOverrideConflictHandler) SupportsLanguage(language string) bool {
	return language == "go"
}

// TestCheckTemplateCompatibilityPredicateOverrideDiagnostic verifies conflict
// errors and force warnings omit metadata SupportedLanguages when a handler
// predicate overrides that metadata.
func TestCheckTemplateCompatibilityPredicateOverrideDiagnostic(t *testing.T) {
	cases := []struct {
		name string
		meta types.TemplateMetadata
	}{
		{
			name: "compat-test-predicate-overrides-metadata",
			meta: types.TemplateMetadata{SupportedLanguages: []string{"svelte"}},
		},
		{
			name: "compat-test-predicate-only",
			meta: types.TemplateMetadata{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			templates.Register(tc.name, predicateOverrideConflictHandler{meta: tc.meta})

			err := CheckTemplateCompatibility([]string{tc.name}, []string{"svelte"}, false)
			if err == nil {
				t.Fatal("predicate rejection = nil, want incompatibility error")
			}
			for _, want := range []string{tc.name, "svelte", "--force"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want it to contain %q", err, want)
				}
			}
			if strings.Contains(err.Error(), "supported languages") {
				t.Errorf("predicate-authoritative error rendered metadata: %q", err)
			}

			var warnErr error
			_, stderr := captureManageOutput(t, func() {
				warnErr = CheckTemplateCompatibility([]string{tc.name}, []string{"svelte"}, true)
			})
			if warnErr != nil {
				t.Fatalf("forced predicate rejection = %v, want nil", warnErr)
			}
			if !strings.Contains(stderr, "Warning") || !strings.Contains(stderr, "--force") {
				t.Errorf("forced warning = %q, want warning and --force", stderr)
			}
			if strings.Contains(stderr, "supported languages") {
				t.Errorf("predicate-authoritative warning rendered metadata: %q", stderr)
			}
		})
	}
}

// TestRunApplyPendingPrecedesCompatibilitySelection verifies an interrupted
// transaction is reported before incompatible or invalid selections, for real
// and dry-run apply runs.
func TestRunApplyPendingPrecedesCompatibilitySelection(t *testing.T) {
	cases := []struct {
		name   string
		rc     RunContext
		hidden string
	}{
		{
			name:   "incompatible template",
			rc:     RunContext{WithFlag: []string{"svelte_linter"}},
			hidden: "does not support",
		},
		{
			name:   "unknown template",
			rc:     RunContext{WithFlag: []string{"compat-missing-template"}},
			hidden: "unknown template",
		},
		{
			name:   "unknown language",
			rc:     RunContext{LangFlag: "bogus", WithFlag: []string{"editorconfig"}},
			hidden: "unknown language",
		},
	}
	for _, tc := range cases {
		for _, dryRun := range []bool{false, true} {
			name := tc.name + "/real"
			if dryRun {
				name = tc.name + "/dry-run"
			}
			t.Run(name, func(t *testing.T) {
				root := t.TempDir()
				if err := os.WriteFile(filepath.Join(root, fileutil.ManifestFileName),
					[]byte("[[projects]]\nname = \"api\"\npath = \".\"\nlanguage = \"go\"\n"),
					fileutil.PrivateFilePerms); err != nil {
					t.Fatal(err)
				}
				writeDeadJournal(t, root)

				rc := tc.rc
				rc.TargetPath = root
				rc.ManifestPathArg = "."
				rc.DryRun = dryRun
				rc.ConflictStrategy = types.ConflictOverwrite

				err := RunApply(rc, ui.NewPlainReporter(5, dryRun))
				if !errors.Is(err, transaction.ErrIncompleteTransaction) {
					t.Fatalf("RunApply error = %v, want incomplete transaction", err)
				}
				if !strings.Contains(err.Error(), "incomplete transaction") {
					t.Errorf("error = %q, want recovery hint", err)
				}
				if strings.Contains(err.Error(), tc.hidden) {
					t.Errorf("selection error %q masked pending transaction: %v", tc.hidden, err)
				}
			})
		}
	}
}
