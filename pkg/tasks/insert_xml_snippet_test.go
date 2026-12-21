// Copyright 2025 Emin Salih Açíkgöz
// SPDX-License-Identifier: Apache-2.0

package tasks

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"scbake/internal/filesystem/transaction"
	"scbake/internal/util/fileutil"
)

// TestValidateXMLFragment covers the strict element-content rules independently
// of the task plumbing.
func TestValidateXMLFragment(t *testing.T) {
	valid := []struct {
		name      string
		snippet   string
		inherited map[string]string
	}{
		{name: "single element", snippet: `<plugin/>`},
		{name: "sibling elements", snippet: `<plugin/><plugin/>`},
		{name: "text", snippet: `plain text`},
		{name: "comment", snippet: `<!-- note -->`},
		{name: "cdata", snippet: `<![CDATA[raw <data> & more]]>`},
		{name: "ordinary processing instruction", snippet: `<?scbake note?>`},
		{name: "bound prefix", snippet: `<x:plugin xmlns:x="urn:x"><x:id>1</x:id></x:plugin>`},
		{name: "default namespace", snippet: `<plugin xmlns="urn:plugin"><id>1</id></plugin>`},
		{name: "default namespace undeclaration", snippet: `<plugin xmlns=""/>`},
		{name: "prefix rebinding", snippet: `<plugin xmlns:x="urn:a"><child xmlns:x="urn:b"><x:id>1</x:id></child></plugin>`},
		{
			name:    "same local attribute name in different namespaces",
			snippet: `<plugin xmlns:a="urn:a" xmlns:b="urn:b" a:id="1" b:id="2"/>`,
		},
		{
			name:    "same local element name in different namespaces",
			snippet: `<plugin xmlns:a="urn:a" xmlns:b="urn:b"><a:id/><b:id/></plugin>`,
		},
		{
			name:    "unprefixed attribute alongside a namespaced one",
			snippet: `<plugin xmlns:a="urn:a" a:id="1" id="2"/>`,
		},
		{
			// The default namespace applies to elements only. If it were
			// wrongly applied to the unprefixed attribute, "one" would collide
			// with a:one even though both prefixes bind the same URI.
			name:    "namespace-less unprefixed attribute under a default namespace",
			snippet: `<plugin xmlns="urn:u" xmlns:a="urn:u" xmlns:b="urn:u" a:one="1" b:two="2" one="3"/>`,
		},
		{
			name:    "reserved xml prefix correctly bound",
			snippet: `<plugin xmlns:xml="http://www.w3.org/XML/1998/namespace"/>`,
		},
		{
			name:      "prefix bound by the enclosing document",
			snippet:   `<x:plugin/>`,
			inherited: map[string]string{"x": "urn:x"},
		},
	}

	for _, tc := range valid {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			if err := validateXMLFragment(tc.snippet, tc.inherited); err != nil {
				t.Fatalf("validateXMLFragment(%q) = %v, want nil", tc.snippet, err)
			}
		})
	}

	invalid := []struct {
		name    string
		snippet string
		want    error
	}{
		{"xml declaration", `<?xml version="1.0" encoding="UTF-8"?>`, errXMLDeclarationInContent},
		{"doctype", `<!DOCTYPE project>`, errXMLDirectiveInContent},
		{"unbound element prefix", `<x:plugin/>`, errXMLUnboundPrefix},
		{"unbound attribute prefix", `<plugin x:id="1"/>`, errXMLUnboundPrefix},
		{"unbound nested prefix", `<plugin><x:id>1</x:id></plugin>`, errXMLUnboundPrefix},
		{
			name:    "unbound prefix whose literal matches another prefix's URI",
			snippet: `<z xmlns:y="x"><x:plugin/></z>`,
			want:    errXMLUnboundPrefix,
		},
		{
			name:    "empty prefixed namespace URI",
			snippet: `<plugin xmlns:x=""/>`,
			want:    errXMLInvalidNamespaceDecl,
		},
		{
			name:    "xml prefix bound to another URI",
			snippet: `<plugin xmlns:xml="urn:x"/>`,
			want:    errXMLInvalidNamespaceDecl,
		},
		{
			name:    "xml prefix bound to an empty URI",
			snippet: `<plugin xmlns:xml=""/>`,
			want:    errXMLInvalidNamespaceDecl,
		},
		{
			name:    "xml namespace bound to another prefix",
			snippet: `<plugin xmlns:y="http://www.w3.org/XML/1998/namespace"/>`,
			want:    errXMLInvalidNamespaceDecl,
		},
		{
			name:    "xml namespace bound to the default namespace",
			snippet: `<plugin xmlns="http://www.w3.org/XML/1998/namespace"/>`,
			want:    errXMLInvalidNamespaceDecl,
		},
		{
			name:    "xmlns namespace bound to the default namespace",
			snippet: `<plugin xmlns="http://www.w3.org/2000/xmlns/"/>`,
			want:    errXMLInvalidNamespaceDecl,
		},
		{
			name:    "xmlns namespace bound to a prefix",
			snippet: `<plugin xmlns:y="http://www.w3.org/2000/xmlns/"/>`,
			want:    errXMLInvalidNamespaceDecl,
		},
		{
			name:    "xmlns prefix declared",
			snippet: `<plugin xmlns:xmlns="urn:x"/>`,
			want:    errXMLInvalidNamespaceDecl,
		},
		{
			name:    "attribute name with leading colon",
			snippet: `<plugin :id="1"/>`,
			want:    errXMLInvalidQName,
		},
		{
			name:    "duplicate attribute",
			snippet: `<plugin a="1" a="2"/>`,
			want:    errXMLDuplicateAttribute,
		},
		{
			name:    "duplicate attributes behind one prefix",
			snippet: `<plugin xmlns:p="urn:p" p:a="1" p:a="2"/>`,
			want:    errXMLDuplicateAttribute,
		},
		{
			name:    "duplicate expanded attribute via two prefixes",
			snippet: `<plugin xmlns:a="urn:u" xmlns:b="urn:u" a:id="1" b:id="2"/>`,
			want:    errXMLDuplicateAttribute,
		},
		{
			name:    "duplicate reserved xml prefix attribute",
			snippet: `<plugin xml:lang="en" xml:lang="fr"/>`,
			want:    errXMLDuplicateAttribute,
		},
		{
			name:    "duplicate default namespace declaration",
			snippet: `<plugin xmlns="urn:a" xmlns="urn:b"/>`,
			want:    errXMLDuplicateNamespaceDecl,
		},
		{
			name:    "duplicate prefixed namespace declaration",
			snippet: `<plugin xmlns:p="urn:a" xmlns:p="urn:b"/>`,
			want:    errXMLDuplicateNamespaceDecl,
		},
		{
			name:    "attribute name with trailing colon",
			snippet: `<plugin id:="1"/>`,
			want:    errXMLInvalidQName,
		},
		{
			name:    "element name with leading colon",
			snippet: `<:plugin/>`,
			want:    errXMLInvalidQName,
		},
		{"element name with two colons", `<a:b:c/>`, nil},
		{"attribute name with two colons", `<plugin a:b:c="1"/>`, nil},
		{"malformed", `<plugin><id></plugin>`, nil},
		{"stray closing tag", `</plugin>`, nil},
	}

	for _, tc := range invalid {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			err := validateXMLFragment(tc.snippet)
			if err == nil {
				t.Fatalf("validateXMLFragment(%q) = nil, want error", tc.snippet)
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Errorf("validateXMLFragment(%q) = %v, want %v", tc.snippet, err, tc.want)
			}
		})
	}
}

// TestInsertXMLTask_InvalidSnippetRejected is a regression for #219: a snippet
// that strict parsers reject even though encoding/xml accepts it must fail in
// both dry-run validation and real execution, and must leave pom.xml untouched.
func TestInsertXMLTask_InvalidSnippetRejected(t *testing.T) {
	cases := []struct {
		name    string
		snippet string
	}{
		{"xml declaration", `<?xml version="1.0" encoding="UTF-8"?>`},
		{"doctype", `<!DOCTYPE project>`},
		{"doctype with name", `<!DOCTYPE project SYSTEM "project.dtd">`},
		{"unbound element prefix", `<x:plugin/>`},
		{"unbound attribute prefix", `<plugin x:id="1"/>`},
		{"empty prefixed namespace URI", `<plugin xmlns:x=""/>`},
		{"xml prefix rebound", `<plugin xmlns:xml="urn:x"/>`},
		{"xml namespace on another prefix", `<plugin xmlns:y="http://www.w3.org/XML/1998/namespace"/>`},
		{"default bound to the xmlns namespace", `<plugin xmlns="http://www.w3.org/2000/xmlns/"/>`},
		{"attribute name with leading colon", `<plugin :id="1"/>`},
		{"attribute name with trailing colon", `<plugin id:="1"/>`},
		{"element name with leading colon", `<:plugin/>`},
		{"duplicate attribute", `<plugin a="1" a="2"/>`},
		{"duplicate expanded attribute", `<plugin xmlns:a="urn:x" xmlns:b="urn:x" a:id="1" b:id="2"/>`},
		{"duplicate prefixed namespace declaration", `<plugin xmlns:p="urn:a" xmlns:p="urn:b"/>`},
		{"duplicate default namespace declaration", `<plugin xmlns="urn:a" xmlns="urn:b"/>`},
	}

	for _, tc := range cases {
		tasks := []struct {
			mode string
			run  func(t *testing.T, task *InsertXMLTask, h *testHelper) error
		}{
			{
				mode: "validate dry-run",
				run: func(_ *testing.T, task *InsertXMLTask, h *testHelper) error {
					return task.Validate(h.taskContext(true, false))
				},
			},
			{
				mode: "execute",
				run: func(_ *testing.T, task *InsertXMLTask, h *testHelper) error {
					return task.Execute(h.taskContext(false, false))
				},
			},
			{
				mode: "execute dry-run",
				run: func(_ *testing.T, task *InsertXMLTask, h *testHelper) error {
					return task.Execute(h.taskContext(true, false))
				},
			},
		}

		for _, mode := range tasks {
			t.Run(tc.name+"/"+mode.mode, func(t *testing.T) {
				h := newTestHelper(t)
				before, err := h.readPom()
				if err != nil {
					t.Fatalf("reading fixture: %v", err)
				}

				task := &InsertXMLTask{
					FilePath:    "pom.xml",
					ElementPath: "/project/build/plugins",
					XMLContent:  tc.snippet,
					Desc:        "reject document-level snippet",
					TaskPrio:    1201,
				}

				if err := mode.run(t, task, h); err == nil {
					t.Fatalf("snippet %q was accepted; want an error", tc.snippet)
				}

				after, err := h.readPom()
				if err != nil {
					t.Fatalf("re-reading fixture: %v", err)
				}
				if after != before {
					t.Errorf("failed run modified pom.xml for snippet %q", tc.snippet)
				}
			})
		}
	}
}

// TestInsertXMLTask_FragmentSnippetsAccepted verifies the rule does not reject
// legitimate fragments and that the resulting pom.xml is well-formed and still
// idempotent.
//
//nolint:cyclop // table-driven fragment acceptance cases
func TestInsertXMLTask_FragmentSnippetsAccepted(t *testing.T) {
	cases := []struct {
		name    string
		snippet string
	}{
		{"bound prefix", `<x:plugin xmlns:x="urn:x"><x:id>one</x:id></x:plugin>`},
		{"default namespace", `<plugin xmlns="urn:plugin"><id>one</id></plugin>`},
		{
			"default namespace with duplicate-URI prefixes and a namespace-less attribute",
			`<plugin xmlns="urn:u" xmlns:a="urn:u" xmlns:b="urn:u" a:one="1" b:two="2" one="3"/>`,
		},
		{"comment", `<!-- scbake snippet -->`},
		{"cdata", `<![CDATA[raw <data> & more]]>`},
		{"ordinary processing instruction", `<?scbake generated?>`},
		{"multiple siblings", `<plugin><id>a</id></plugin><plugin><id>b</id></plugin>`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHelper(t)
			before, err := h.readPom()
			if err != nil {
				t.Fatalf("reading fixture: %v", err)
			}

			// The snippet is element content by the strict fragment rules.
			if err := validateXMLFragment(tc.snippet); err != nil {
				t.Fatalf("valid snippet rejected by validateXMLFragment: %v", err)
			}

			task := &InsertXMLTask{
				FilePath:    "pom.xml",
				ElementPath: "/project/build/plugins",
				XMLContent:  tc.snippet,
				Desc:        "accept fragment snippet",
				TaskPrio:    1201,
			}
			tcCtx := h.taskContext(false, false)

			if err := task.Execute(tcCtx); err != nil {
				t.Fatalf("Execute() = %v, want nil", err)
			}

			after, err := h.readPom()
			if err != nil {
				t.Fatalf("re-reading fixture: %v", err)
			}
			if after == before {
				t.Fatalf("pom.xml unchanged after inserting %q", tc.snippet)
			}
			if !strings.Contains(after, strings.TrimSpace(tc.snippet)) {
				t.Errorf("inserted snippet %q not found in pom.xml", tc.snippet)
			}

			// The written document must satisfy both the plain well-formedness
			// check and the strict declaration/namespace rules.
			if err := validateXML(after); err != nil {
				t.Errorf("resulting pom.xml is malformed: %v", err)
			}
			if err := validateXMLDocument(after); err != nil {
				t.Errorf("resulting pom.xml is invalid element content: %v", err)
			}

			// A second run is a no-op.
			if err := task.Execute(tcCtx); err != nil {
				t.Fatalf("second Execute() = %v, want nil", err)
			}
			again, err := h.readPom()
			if err != nil {
				t.Fatalf("re-reading fixture: %v", err)
			}
			if again != after {
				t.Error("second execution modified pom.xml (idempotency violation)")
			}
		})
	}
}

// TestInsertXMLTask_FragmentValidationUsesInsertionScope is a regression for
// validating a snippet against document-wide declarations. Here p is rebound by
// a non-ancestor sibling to urn:B, while the insertion point still sees
// p=urn:A. The snippet uses p:id and declares q=urn:B for q:id. A document-wide
// map would expand both attributes to urn:B:id and reject the valid snippet;
// the actual insertion scope keeps them in different namespaces.
//
//nolint:cyclop // Regression checks each stage of the validation path.
func TestInsertXMLTask_FragmentValidationUsesInsertionScope(t *testing.T) {
	h := newTestHelper(t)
	doc := `<root xmlns:p="urn:A">
	<target></target>
	<other xmlns:p="urn:B"><p:id>sibling</p:id></other>
</root>`
	snippet := `<plugin p:id="one" xmlns:q="urn:B" q:id="two"/>`

	// A document-wide declaration map takes the last p declaration anywhere in
	// the file, which is the non-ancestor sibling's binding.
	if err := validateXMLFragment(snippet, xmlNamespaceDeclarations(doc)); err == nil {
		t.Fatal("document-wide declarations unexpectedly accepted the snippet; regression fixture is not meaningful")
	}

	segments, err := parseElementPath("/root/target")
	if err != nil {
		t.Fatalf("parseElementPath() failed: %v", err)
	}
	_, scope, err := locateXMLElementWithScope(doc, segments)
	if err != nil {
		t.Fatalf("locateXMLElementWithScope() failed: %v", err)
	}
	if scope["p"] != "urn:A" {
		t.Fatalf("insertion scope p = %q, want %q", scope["p"], "urn:A")
	}

	targetFile := filepath.Join(h.tmpDir, "scope.xml")
	if err := os.WriteFile(targetFile, []byte(doc), fileutil.FilePerms); err != nil {
		t.Fatalf("writing fixture: %v", err)
	}

	task := &InsertXMLTask{
		FilePath:    "scope.xml",
		ElementPath: "/root/target",
		XMLContent:  snippet,
		Desc:        "validate snippet in insertion scope",
		TaskPrio:    1201,
	}
	tcCtx := h.taskContext(false, false)

	// Fragment validation uses the actual insertion scope, so the valid snippet
	// is accepted; the output validator remains the authoritative check.
	if err := task.Execute(tcCtx); err != nil {
		t.Fatalf("Execute() = %v, want nil", err)
	}

	//nolint:gosec // Path is in t.TempDir()
	afterBytes, err := os.ReadFile(targetFile)
	if err != nil {
		t.Fatalf("re-reading fixture: %v", err)
	}
	after := string(afterBytes)
	if !strings.Contains(after, snippet) {
		t.Errorf("inserted snippet %q not found in file", snippet)
	}
	if err := validateXMLDocument(after); err != nil {
		t.Errorf("resulting document is invalid: %v", err)
	}

	// A second run is a no-op.
	if err := task.Execute(tcCtx); err != nil {
		t.Fatalf("second Execute() = %v, want nil", err)
	}
	//nolint:gosec // Path is in t.TempDir()
	again, err := os.ReadFile(targetFile)
	if err != nil {
		t.Fatalf("re-reading fixture after second run: %v", err)
	}
	if string(again) != after {
		t.Error("second execution modified the file (idempotency violation)")
	}
}

// TestInsertXMLElement_RejectsDocumentLevelOutput exercises the splice sink
// directly, bypassing the task's snippet validation.
func TestInsertXMLElement_RejectsDocumentLevelOutput(t *testing.T) {
	file := `<project><build><plugins></plugins></build></project>`

	bad := []string{
		`<?xml version="1.0"?>`,
		`<!DOCTYPE project>`,
		`<x:plugin/>`,
		`<plugin x:id="1"/>`,
		`<plugin xmlns:x=""/>`,
		`<plugin xmlns:xml="urn:x"/>`,
		`<plugin xmlns:y="http://www.w3.org/XML/1998/namespace"/>`,
		`<plugin xmlns="http://www.w3.org/2000/xmlns/"/>`,
		`<plugin :id="1"/>`,
		`<plugin id:="1"/>`,
		`<:plugin/>`,
		`<plugin a="1" a="2"/>`,
		`<plugin xmlns:a="urn:x" xmlns:b="urn:x" a:id="1" b:id="2"/>`,
		`<plugin xmlns:p="urn:a" xmlns:p="urn:b"/>`,
		`<plugin xmlns="urn:a" xmlns="urn:b"/>`,
	}

	for _, snippet := range bad {
		t.Run(snippet, func(t *testing.T) {
			if _, err := insertXMLElement(file, "/project/build/plugins", snippet); err == nil {
				t.Fatalf("insertXMLElement() accepted %q, want error", snippet)
			}
		})
	}
}

// TestXMLNamespaceScopesCopyOnWriteGuardrails pins copy-on-write scope
// isolation: parent/base maps are shared but never mutated, returned scopes
// are independent copies, and namespace errors leave inputs untouched.
func TestXMLNamespaceScopesCopyOnWriteGuardrails(t *testing.T) { //nolint:cyclop // Aliasing, rebinding, and namespace rule assertions.
	base := map[string]string{"p": "urn:base", "": "urn:default"}
	doc := `<root xmlns:p="urn:root"><child xmlns:p="urn:child" xmlns=""><p:item p:id="1"/></child></root>`
	if err := walkXMLDeclarations(doc, base, true); err != nil {
		t.Fatalf("walkXMLDeclarations() = %v", err)
	}
	if !maps.Equal(base, map[string]string{"p": "urn:base", "": "urn:default"}) {
		t.Fatalf("walkXMLDeclarations mutated base scope: %v", base)
	}
	if err := walkXMLPrefixes(doc, base); err != nil {
		t.Fatalf("walkXMLPrefixes() = %v", err)
	}
	if !maps.Equal(base, map[string]string{"p": "urn:base", "": "urn:default"}) {
		t.Fatalf("walkXMLPrefixes mutated base scope: %v", base)
	}
	if err := walkXMLNamespaces(`<root xmlns:p="urn:a"><p:item/></root>`, nil, true); err != nil {
		t.Fatalf("nil base walk failed: %v", err)
	}
	if err := walkXMLPrefixes(`<root/>`, nil); err != nil {
		t.Fatalf("nil base prefix walk failed: %v", err)
	}
	if got := copyXMLNS(nil); got == nil || len(got) != 0 {
		t.Fatalf("copyXMLNS(nil) = %#v, want non-nil empty", got)
	}
	if got := copyXMLNS(map[string]string{}); got == nil || len(got) != 0 {
		t.Fatalf("copyXMLNS(empty) = %#v, want non-nil empty", got)
	}

	invalid := []struct {
		name, content string
		want          error
	}{
		{"duplicate declarations", `<root xmlns:p="urn:a" xmlns:p="urn:b"/>`, errXMLDuplicateNamespaceDecl},
		{"duplicate expanded attributes", `<root xmlns:a="urn:x" xmlns:b="urn:x" a:id="1" b:id="2"/>`, errXMLDuplicateAttribute},
		{"reserved xml rebind", `<root xmlns:xml="urn:x"/>`, errXMLInvalidNamespaceDecl},
		{"reserved XML URI", `<root xmlns:p="http://www.w3.org/XML/1998/namespace"/>`, errXMLInvalidNamespaceDecl},
		{"reserved xmlns URI", `<root xmlns:p="http://www.w3.org/2000/xmlns/"/>`, errXMLInvalidNamespaceDecl},
		{"empty prefixed URI", `<root xmlns:p=""/>`, errXMLInvalidNamespaceDecl},
		{"clone then invalid declaration", `<root xmlns:p="urn:new" xmlns:xml="urn:x"/>`, errXMLInvalidNamespaceDecl},
		{"unbound attribute prefix", `<root x:id="1"/>`, errXMLUnboundPrefix},
		{"unbound element prefix", `<x:root/>`, errXMLUnboundPrefix},
		{"leading colon attribute", `<root :id="1"/>`, errXMLInvalidQName},
		{"trailing colon attribute", `<root id:="1"/>`, errXMLInvalidQName},
		{"leading colon element", `<:root/>`, errXMLInvalidQName},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			scope := maps.Clone(base)
			err := walkXMLPrefixes(tc.content, scope)
			if !errors.Is(err, tc.want) {
				t.Fatalf("walkXMLPrefixes(%q) = %v, want %v", tc.content, err, tc.want)
			}
			if !maps.Equal(scope, base) {
				t.Fatalf("walkXMLPrefixes(%q) mutated base scope: %v", tc.content, scope)
			}
		})
	}
	declScope := maps.Clone(base)
	if err := walkXMLDeclarations(`<root xmlns:p="urn:a"><child xmlns:xml="urn:x"/></root>`, declScope, true); !errors.Is(err, errXMLInvalidNamespaceDecl) {
		t.Fatalf("declaration walk error = %v, want invalid namespace declaration", err)
	}
	if !maps.Equal(declScope, base) {
		t.Fatalf("walkXMLDeclarations error mutated base scope: %v", declScope)
	}

	scopeDoc := `<root xmlns:p="urn:A"><target xmlns:q="urn:Q" xmlns="urn:D"><p:x/></target></root>`
	segments, err := parseElementPath("/root/target")
	if err != nil {
		t.Fatalf("parseElementPath() = %v", err)
	}
	_, scope, err := locateXMLElementWithScope(scopeDoc, segments)
	if err != nil {
		t.Fatalf("locateXMLElementWithScope() = %v", err)
	}
	wantScope := map[string]string{"p": "urn:A", "q": "urn:Q", "": "urn:D"}
	if !maps.Equal(scope, wantScope) {
		t.Fatalf("target scope = %v, want %v", scope, wantScope)
	}
	scope["p"] = "mutated"
	delete(scope, "q")
	scope["extra"] = "x"
	_, again, err := locateXMLElementWithScope(scopeDoc, segments)
	if err != nil {
		t.Fatalf("second locateXMLElementWithScope() = %v", err)
	}
	if !maps.Equal(again, wantScope) {
		t.Fatalf("returned scope aliased live frame: got %v, want %v", again, wantScope)
	}

	rebindDoc := `<root xmlns:p="urn:A"><sibling xmlns:p="urn:B"><p:x/></sibling><target p:id="1">ok</target></root>`
	siblingSegments, _ := parseElementPath("/root/sibling")
	_, siblingScope, err := locateXMLElementWithScope(rebindDoc, siblingSegments)
	if err != nil || !maps.Equal(siblingScope, map[string]string{"p": "urn:B"}) {
		t.Fatalf("sibling scope = %v, err = %v, want p=urn:B", siblingScope, err)
	}
	targetSegments, _ := parseElementPath("/root/target")
	_, targetScope, err := locateXMLElementWithScope(rebindDoc, targetSegments)
	if err != nil || !maps.Equal(targetScope, map[string]string{"p": "urn:A"}) {
		t.Fatalf("target scope after sibling rebind = %v, err = %v, want p=urn:A", targetScope, err)
	}

	undeclareDoc := `<root xmlns="urn:A"><mid xmlns=""><target xmlns:p="urn:P">ok</target></mid></root>`
	undeclareSegments, _ := parseElementPath("/root/mid/target")
	_, undeclaredScope, err := locateXMLElementWithScope(undeclareDoc, undeclareSegments)
	if err != nil || !maps.Equal(undeclaredScope, map[string]string{"p": "urn:P", "": ""}) {
		t.Fatalf("default-undeclared scope = %v, err = %v, want p=urn:P and default empty", undeclaredScope, err)
	}

	_, emptyScope, err := locateXMLElementWithScope(`<root></root>`, []string{"root"})
	if err != nil || emptyScope == nil || len(emptyScope) != 0 {
		t.Fatalf("empty scope = %#v, err = %v, want non-nil empty", emptyScope, err)
	}
	emptyScope["mutated"] = "x"
	_, emptyAgain, err := locateXMLElementWithScope(`<root></root>`, []string{"root"})
	if err != nil || len(emptyAgain) != 0 {
		t.Fatalf("empty scope aliased live frame: %#v, err = %v", emptyAgain, err)
	}
}

func TestInsertXMLTask_ValidateLocateHelperPrecedence(t *testing.T) { //nolint:cyclop // Precedence matrix with direct helper assertions.
	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), fileutil.FilePerms); err != nil {
			t.Fatalf("writing %s: %v", name, err)
		}
	}
	write("malformed.xml", `<root><unclosed>`)
	write("valid.xml", `<root><target>ok</target></root>`)
	write("selfclose.xml", `<root><target/></root>`)

	malformedPathTask := &InsertXMLTask{FilePath: "malformed.xml", ElementPath: "///", XMLContent: `<new/>`}
	_, _, err := malformedPathTask.readAndValidateXMLWithLimit(dir, fileutil.MaxInputBytes)
	if err == nil || !strings.Contains(err.Error(), "XML file malformed.xml is malformed:") ||
		strings.Contains(err.Error(), "invalid element path") {
		t.Fatalf("malformed file + invalid path error = %v, want malformed precedence", err)
	}

	invalidPathTask := &InsertXMLTask{FilePath: "valid.xml", ElementPath: "///", XMLContent: `<new/>`}
	_, _, err = invalidPathTask.readAndValidateXMLWithLimit(dir, fileutil.MaxInputBytes)
	if err == nil || err.Error() != `invalid element path: "///"` {
		t.Fatalf("valid file + invalid path error = %v, want exact path error", err)
	}

	locateBeforeSnippet := &InsertXMLTask{FilePath: "valid.xml", ElementPath: "/root/missing", XMLContent: `<unclosed>`}
	_, _, err = locateBeforeSnippet.readAndValidateXMLWithLimit(dir, fileutil.MaxInputBytes)
	if err == nil || !strings.Contains(err.Error(), "failed to insert XML into valid.xml: target element path /root/missing not found") ||
		strings.Contains(err.Error(), "XML content to insert is malformed") {
		t.Fatalf("missing target + invalid snippet error = %v, want locate precedence", err)
	}

	selfClosing := &InsertXMLTask{FilePath: "selfclose.xml", ElementPath: "/root/target", XMLContent: `<unclosed>`}
	_, _, err = selfClosing.readAndValidateXMLWithLimit(dir, fileutil.MaxInputBytes)
	if err == nil || !strings.Contains(err.Error(), "failed to insert XML into selfclose.xml: cannot insert into self-closing element <target>") ||
		strings.Contains(err.Error(), "XML content to insert is malformed") {
		t.Fatalf("self-closing target + invalid snippet error = %v, want self-closing precedence", err)
	}
}

func TestReadAndValidateXMLOffsetMatchesLocate(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name, file, path string
	}{
		{"text target", `<root><target>text</target></root>`, "/root/target"},
		{"empty target", `<root><target></target></root>`, "/root/target"},
		{"first of multiple targets", `<root><target>first</target><target>second</target></root>`, "/root/target"},
		{"target at EOF", `<root><target>end</target></root>`, "/root/target"},
		{"namespaced target", `<r xmlns="urn:d" xmlns:q="urn:q"><p><q:x>v</q:x></p></r>`, "/r/p/q:x"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(dir, "target.xml"), []byte(tc.file), fileutil.FilePerms); err != nil {
				t.Fatalf("write target: %v", err)
			}
			task := &InsertXMLTask{FilePath: "target.xml", ElementPath: tc.path, XMLContent: `<new/>`}
			content, got, err := task.readAndValidateXMLWithLimit(dir, fileutil.MaxInputBytes)
			if err != nil {
				t.Fatalf("readAndValidateXMLWithLimit() = %v", err)
			}
			if content != tc.file {
				t.Fatalf("content = %q, want %q", content, tc.file)
			}
			segments, err := parseElementPath(tc.path)
			if err != nil {
				t.Fatalf("parseElementPath() = %v", err)
			}
			want, _, err := locateXMLElementWithScope(tc.file, segments)
			if err != nil {
				t.Fatalf("locateXMLElementWithScope() = %v", err)
			}
			if got != want {
				t.Fatalf("cached offset = %d, locate offset = %d", got, want)
			}
		})
	}
}

func TestInsertXMLTask_DrainsMalformedTailBeforeOutcome(t *testing.T) { //nolint:cyclop // Table-driven precedence and no-write assertions.
	cases := []struct {
		name, content, path string
	}{
		{"after found target", `<root><target>ok</target><broken></root>`, "/root/target"},
		{"after self-closing target", `<root><target/><broken></root>`, "/root/target"},
		{"after missing target", `<root><other>ok</other><broken></root>`, "/root/missing"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHelper(t)
			targetPath := filepath.Join(h.tmpDir, "tail.xml")
			if err := os.WriteFile(targetPath, []byte(tc.content), fileutil.FilePerms); err != nil {
				t.Fatalf("write target: %v", err)
			}
			task := &InsertXMLTask{
				FilePath:    "tail.xml",
				ElementPath: tc.path,
				XMLContent:  `<plugin/>`,
				Desc:        "malformed tail precedence",
				TaskPrio:    1201,
			}
			for name, err := range map[string]error{
				"Validate": task.Validate(h.taskContext(true, false)),
				"Execute":  task.Execute(h.taskContext(false, false)),
			} {
				if err == nil || !strings.Contains(err.Error(), "XML file tail.xml is malformed:") {
					t.Fatalf("%s error = %v, want malformed file error", name, err)
				}
				if strings.Contains(err.Error(), "cannot insert into self-closing") ||
					strings.Contains(err.Error(), "target element path") ||
					strings.Contains(err.Error(), "not valid element content") {
					t.Fatalf("%s error = %v, malformed tail did not take precedence", name, err)
				}
			}
			after, err := os.ReadFile(targetPath) //nolint:gosec // Path is in t.TempDir()
			if err != nil {
				t.Fatalf("read target after failure: %v", err)
			}
			if string(after) != tc.content {
				t.Fatalf("failed run modified target: %q", after)
			}
		})
	}
}

func TestInsertXMLTask_StrictInvalidTargetRejectedWithoutWriteOrTrack(t *testing.T) { //nolint:cyclop // Strict target rejection, no-write, and no-track assertions.
	h := newTestHelper(t)
	invalidDoc := `<project><build xmlns:a="urn:x" xmlns:b="urn:x" a:id="1" b:id="2"><plugins></plugins></build></project>`
	targetPath := filepath.Join(h.tmpDir, "invalid.xml")
	if err := os.WriteFile(targetPath, []byte(invalidDoc), fileutil.FilePerms); err != nil {
		t.Fatalf("write invalid target: %v", err)
	}
	task := &InsertXMLTask{
		FilePath:    "invalid.xml",
		ElementPath: "/project/build/plugins",
		XMLContent:  `<plugin/>`,
		Desc:        "strict invalid target",
		TaskPrio:    1201,
	}

	validateErr := task.Validate(h.taskContext(true, false))
	if validateErr == nil || !errors.Is(validateErr, errXMLDuplicateAttribute) ||
		!strings.HasPrefix(validateErr.Error(), "failed to insert XML into invalid.xml: insertion would produce invalid element content:") {
		t.Fatalf("Validate error = %v, want wrapped duplicate-attribute output error", validateErr)
	}

	tx, err := transaction.New(h.tmpDir)
	if err != nil {
		t.Fatalf("transaction.New() = %v", err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	tc := h.taskContext(false, false)
	tc.Tx = tx
	executeErr := task.Execute(tc)
	if executeErr == nil || !errors.Is(executeErr, errXMLDuplicateAttribute) ||
		!strings.HasPrefix(executeErr.Error(), "failed to insert XML into invalid.xml: insertion would produce invalid element content:") {
		t.Fatalf("Execute error = %v, want wrapped duplicate-attribute output error", executeErr)
	}
	after, err := os.ReadFile(targetPath) //nolint:gosec // Path is in t.TempDir()
	if err != nil {
		t.Fatalf("read invalid target: %v", err)
	}
	if string(after) != invalidDoc {
		t.Fatalf("failed Execute modified target: %q", after)
	}
	if _, statErr := os.Stat(filepath.Join(h.tmpDir, ".scbake")); !os.IsNotExist(statErr) {
		t.Fatalf("failed Execute created transaction state (err=%v)", statErr)
	}

	directOut, directErr := insertXMLElement(invalidDoc, "/project/build/plugins", `<plugin/>`)
	if directErr == nil || directOut != "" || !errors.Is(directErr, errXMLDuplicateAttribute) ||
		strings.HasPrefix(directErr.Error(), "failed to insert XML") ||
		!strings.Contains(directErr.Error(), "insertion would produce invalid element content:") {
		t.Fatalf("direct sink = (%q, %v), want unwrapped invalid-content error", directOut, directErr)
	}
}

func TestInsertXMLElement_OutputValidationPrecedence(t *testing.T) {
	file := `<project><build><plugins></plugins></build></project>`
	cases := []struct {
		name, snippet, wantPrefix string
		wantErr                   error
	}{
		{"semantic declaration", `<?xml version="1.0"?>`, "insertion would produce invalid element content:", errXMLDeclarationInContent},
		{"semantic unbound prefix", `<x:plugin/>`, "insertion would produce invalid element content:", errXMLUnboundPrefix},
		{"semantic duplicate attribute", `<plugin a="1" a="2"/>`, "insertion would produce invalid element content:", errXMLDuplicateAttribute},
		{"syntax beats semantic", `<?xml version="1.0"?><broken>`, "insertion would produce malformed XML:", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := insertXMLElement(file, "/project/build/plugins", tc.snippet)
			if err == nil || out != "" || !strings.HasPrefix(err.Error(), tc.wantPrefix) {
				t.Fatalf("insertXMLElement() = (%q, %v), want prefix %q", out, err, tc.wantPrefix)
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("insertXMLElement() error = %v, want errors.Is %v", err, tc.wantErr)
			}
		})
	}
}

func TestSpliceXMLElementRejectsOutOfRangeOffsets(t *testing.T) {
	content := `<root><target></target></root>`
	for _, offset := range []int64{-1, int64(len(content)) + 1} {
		out, err := spliceXMLElement(content, "/root/target", `<new/>`, offset)
		want := fmt.Sprintf("invalid insertion offset %d for path /root/target", offset)
		if err == nil || out != "" || err.Error() != want {
			t.Fatalf("spliceXMLElement(offset=%d) = (%q, %v), want (%q, %q)", offset, out, err, "", want)
		}
	}
}
