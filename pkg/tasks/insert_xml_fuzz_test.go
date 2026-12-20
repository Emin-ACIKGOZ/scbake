// Copyright 2025 Emin Salih Açíkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build go1.18

package tasks

import (
	"errors"
	"strings"
	"testing"
)

// containsXMLSeed is a concrete snippet-detection expectation. Blank-line
// insertion/removal semantics are intentionally not asserted here: that is a
// separate XML whitespace defect/contract workstream tracked outside #241.
type containsXMLSeed struct {
	file, snippet string
	want          bool
}

// padLineEdges adds only leading/trailing spaces and tabs to non-empty lines
// so the metamorphic oracle can check that line-edge whitespace is ignored.
func padLineEdges(s string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		if line != "" {
			lines[i] = "\t " + line + " \t"
		}
	}
	return strings.Join(lines, "\n")
}

// FuzzContainsNormalizedXML tests snippet detection with random inputs. It
// checks concrete true/false seeds plus deterministic, line-edge whitespace,
// CRLF, and prefix/suffix metamorphic properties without mirroring the
// implementation's line scan. Blank-line insertion/removal behavior is not
// asserted or changed here; it belongs to the separate XML whitespace defect
// workstream (/tmp/opencode/debates/defect-xml-whitespace/frame.md).
//
//nolint:cyclop // Fuzz oracle intentionally checks several independent properties.
func FuzzContainsNormalizedXML(f *testing.F) {
	seeds := []containsXMLSeed{
		// Expected true.
		{file: `<root/>`, snippet: `<root/>`, want: true},
		{file: "<root>\n  <child/>\n</root>", snippet: "<root>\n<child/>\n</root>", want: true},
		{file: "<root>\r\n  <child/>\r\n</root>\r\n", snippet: "<root>\n<child/>\n</root>", want: true},
		{file: "<root>\n<child/>\n</root>", snippet: "<root>\n<child/>", want: true},
		{file: "line1\nline2\nline3", snippet: "line2", want: true},
		// Expected false.
		{file: `<root/>`, snippet: "", want: false},
		{file: `<root/>`, snippet: "  \t\n ", want: false},
		{file: "some-extra-content", snippet: "content", want: false},
		{file: "<root><child1/></root>", snippet: "<root><child2/></root>", want: false},
		{file: `<root/>`, snippet: `<other/>`, want: false},
		{file: "line1\nline2\nline3", snippet: "line2\nline4", want: false},
	}
	for _, seed := range seeds {
		if got := containsNormalizedXML(seed.file, seed.snippet); got != seed.want {
			f.Fatalf("containsNormalizedXML(%q, %q) = %v, want %v", seed.file, seed.snippet, got, seed.want)
		}
		f.Add(seed.file, seed.snippet)
	}

	f.Fuzz(func(t *testing.T, fileContent, snippet string) {
		result := containsNormalizedXML(fileContent, snippet)
		if again := containsNormalizedXML(fileContent, snippet); again != result {
			t.Fatalf("containsNormalizedXML is not deterministic: (%q,%q) = %v then %v",
				fileContent, snippet, result, again)
		}
		if strings.TrimSpace(snippet) == "" && result {
			t.Fatalf("empty or whitespace-only snippet matched: file=%q snippet=%q", fileContent, snippet)
		}

		// Metamorphic: adding line-edge spaces/tabs to both inputs and CRLF
		// normalization must not change the result.
		if got := containsNormalizedXML(padLineEdges(fileContent), padLineEdges(snippet)); got != result {
			t.Fatalf("line-edge whitespace changed result: file=%q snippet=%q orig=%v padded=%v",
				fileContent, snippet, result, got)
		}
		lfFile := strings.ReplaceAll(fileContent, "\r\n", "\n")
		lfSnippet := strings.ReplaceAll(snippet, "\r\n", "\n")
		if got := containsNormalizedXML(lfFile, lfSnippet); got != result {
			t.Fatalf("CRLF normalization changed result: file=%q snippet=%q orig=%v lf=%v",
				fileContent, snippet, result, got)
		}

		// Metamorphic: a true non-whitespace match must remain true after
		// adding unrelated prefix/suffix lines to the file.
		if result && strings.TrimSpace(snippet) != "" {
			augmented := "__unrelated_prefix__\n" + fileContent + "\n__unrelated_suffix__"
			if !containsNormalizedXML(augmented, snippet) {
				t.Fatalf("adding unrelated lines lost a true match: file=%q snippet=%q", fileContent, snippet)
			}
		}
	})
}

// FuzzInsertXMLElement tests insertion with random inputs. Whatever it accepts
// must be a well-formed document that obeys the element-content declaration and
// namespace rules (#219), and document-level snippets must always be rejected.
func FuzzInsertXMLElement(f *testing.F) {
	f.Add(`<root><target/></root>`, `/root/target`, `<new/>`)
	f.Add(`<a><b><c/></b></a>`, `/a/b`, `<d/>`)
	f.Add(`<project><build><plugins></plugins></build></project>`, `/project/build/plugins`, `<plugin><id>ok</id></plugin>`)
	f.Add(`<project><build><plugins></plugins></build></project>`, `/project/build/plugins`, `<x:foo/>`)
	f.Add(`<project><build><plugins></plugins></build></project>`, `/project/build/plugins`, `<?xml version="1.0"?>`)
	f.Add(`<project><build><plugins></plugins></build></project>`, `/project/build/plugins`, `<!DOCTYPE project>`)
	f.Add(`<project><build><plugins></plugins></build></project>`, `/project/build/plugins`, `<plugin xmlns:x=""/>`)
	f.Add(`<project><build><plugins></plugins></build></project>`, `/project/build/plugins`, `<plugin xmlns:xml="urn:x"/>`)
	f.Add(`<project><build><plugins></plugins></build></project>`, `/project/build/plugins`, `<plugin xmlns:y="http://www.w3.org/XML/1998/namespace"/>`)
	f.Add(`<project><build><plugins></plugins></build></project>`, `/project/build/plugins`, `<plugin xmlns="http://www.w3.org/2000/xmlns/"/>`)
	f.Add(`<project><build><plugins></plugins></build></project>`, `/project/build/plugins`, `<plugin :id="1"/>`)
	f.Add(`<project><build><plugins></plugins></build></project>`, `/project/build/plugins`, `<plugin id:="1"/>`)
	f.Add(`<project><build><plugins></plugins></build></project>`, `/project/build/plugins`, `<:plugin/>`)
	f.Add(`<project><build><plugins></plugins></build></project>`, `/project/build/plugins`, `<plugin a="1" a="2"/>`)
	f.Add(`<project><build><plugins></plugins></build></project>`, `/project/build/plugins`, `<plugin xmlns:a="urn:x" xmlns:b="urn:x" a:id="1" b:id="2"/>`)
	f.Add(`<project><build><plugins></plugins></build></project>`, `/project/build/plugins`, `<plugin xmlns:p="urn:a" xmlns:p="urn:b"/>`)
	f.Add(`<project><build><plugins></plugins></build></project>`, `/project/build/plugins`, `<plugin xmlns="urn:a" xmlns="urn:b"/>`)
	f.Add(`<project><build><plugins xmlns:a="urn:x" xmlns:b="urn:x" a:id="1" b:id="2"></plugins></build></project>`, `/project/build/plugins`, `<plugin/>`)

	f.Fuzz(func(t *testing.T, fileContent, path, insert string) {
		result, err := insertXMLElement(fileContent, path, insert)
		if err != nil {
			return
		}

		if verifyErr := validateXML(result); verifyErr != nil {
			t.Fatalf("insertXMLElement() returned success for malformed output: %v (file=%q path=%q insert=%q)",
				verifyErr, fileContent, path, insert)
		}
		if verifyErr := validateXMLDocument(result); verifyErr != nil {
			t.Fatalf("insertXMLElement() returned success for invalid element content: %v (file=%q path=%q insert=%q)",
				verifyErr, fileContent, path, insert)
		}

		// A declaration, directive, prefix unbound both in the snippet and
		// in the target document, or duplicate attribute/declaration is
		// document-level or otherwise invalid content: it must never be
		// accepted. Other fragment errors (for example a malformed snippet)
		// are already covered by the output checks above.
		if verifyErr := validateXMLFragment(insert, xmlNamespaceDeclarations(fileContent)); isStrictFragmentError(verifyErr) {
			t.Fatalf("insertXMLElement() accepted invalid element content: %v (file=%q path=%q insert=%q)",
				verifyErr, fileContent, path, insert)
		}
	})
}

// isStrictFragmentError reports whether err is one of the fragment violations
// that insertXMLElement must never accept, as opposed to a merely malformed
// snippet that the output checks already cover.
func isStrictFragmentError(err error) bool {
	for _, target := range []error{
		errXMLDeclarationInContent,
		errXMLDirectiveInContent,
		errXMLUnboundPrefix,
		errXMLInvalidNamespaceDecl,
		errXMLInvalidQName,
		errXMLDuplicateAttribute,
		errXMLDuplicateNamespaceDecl,
	} {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}

// TestContainsNormalizedXMLEdgeCases tests edge cases
func TestContainsNormalizedXMLEdgeCases(t *testing.T) {
	tests := []struct {
		name     string
		file     string
		snippet  string
		expected bool
	}{
		{"empty snippet", "<root/>", "", false},
		{"empty file", "", "<root/>", false},
		{"both empty", "", "", false},
		{"exact match", "<root/>", "<root/>", true},
		{"with whitespace variance", "<root>\n  <child/>\n</root>", "<root>\n<child/>\n</root>", true},
		{"multiline snippet at start", "<root>\n<child/>\n</root>", "<root>\n<child/>", true},
		{"multiline snippet at end", "<root>\n<child/>\n</root>", "<child/>\n</root>", true},
		{"similar but not matching", "<root><child1/></root>", "<root><child2/></root>", false},
		{"snippet with extra whitespace", "  <plugin>  \n  <id>test</id>  \n  </plugin>  ", "<plugin>\n<id>test</id>\n</plugin>", true},
		{"single line repeated", "<a/>\n<a/>\n<a/>", "<a/>", true},
		{"unicode content", "<root>你好</root>", "<root>你好</root>", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := containsNormalizedXML(tt.file, tt.snippet)
			if result != tt.expected {
				t.Errorf("containsNormalizedXML() = %v, want %v", result, tt.expected)
			}
		})
	}
}

// TestValidateXMLEdgeCases tests XML validation edge cases
func TestValidateXMLEdgeCases(t *testing.T) {
	tests := []struct {
		name    string
		xml     string
		wantErr bool
	}{
		{"empty string", "", false},               // XML decoder returns EOF on empty, not error
		{"whitespace only", "   \n  \t  ", false}, // Same - decoder returns EOF
		{"text only", "hello world", false},       // XML decoder returns EOF on text, not error
		{"valid simple", "<root/>", false},
		{"valid with namespace", "<root xmlns='http://example.com'/>", false},
		{"valid with declaration", "<?xml version='1.0'?><root/>", false},
		{"valid with cdata", "<root><![CDATA[content]]></root>", false},
		{"valid with comment", "<root><!-- comment --></root>", false},
		{"nested child self-closing", "<root><child/></root>", false},
		{"attribute with nested child", `<root attr="value"><child/></root>`, false},
		{"unclosed tag", "<root>", true},
		{"mismatched closing", "<root></other>", true},
		{"invalid attribute", "<root attr=>", true},
		{"valid complex", "<root><a><b><c/></b></a></root>", false},
		{"self-closing with attrs", "<root id='1' name='test'/>", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateXML(tt.xml)
			if (err != nil) != tt.wantErr {
				t.Errorf("validateXML() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

// TestInsertXMLElementEdgeCases tests insertion edge cases
func TestInsertXMLElementEdgeCases(t *testing.T) {
	tests := []struct {
		name    string
		file    string
		path    string
		insert  string
		wantErr bool
		check   func(string) bool
	}{
		{
			name:    "simple insertion",
			file:    "<root><target></target></root>",
			path:    "/root/target",
			insert:  "<new/>",
			wantErr: false,
			check:   func(r string) bool { return strings.Contains(r, "<new/>") },
		},
		{
			name:    "nested path",
			file:    "<a><b><c/></b></a>",
			path:    "/a/b",
			insert:  "<d/>",
			wantErr: false,
			check:   func(r string) bool { return strings.Contains(r, "<d/>") },
		},
		{
			name:    "path with attributes",
			file:    `<root><build id="1"><plugins></plugins></build></root>`,
			path:    "/root/build/plugins",
			insert:  "<plugin/>",
			wantErr: false,
			check:   func(r string) bool { return strings.Contains(r, "<plugin/>") },
		},
		{
			name:    "missing target element",
			file:    "<root/>",
			path:    "/root/missing",
			insert:  "<new/>",
			wantErr: true,
			check:   nil,
		},
		{
			name:    "invalid path",
			file:    "<root/>",
			path:    "invalid",
			insert:  "<new/>",
			wantErr: true,
			check:   nil,
		},
		{
			name:    "invalid insert XML",
			file:    "<root><target/></root>",
			path:    "/root/target",
			insert:  "<unclosed>",
			wantErr: true,
			check:   nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := insertXMLElement(tt.file, tt.path, tt.insert)
			if (err != nil) != tt.wantErr {
				t.Errorf("insertXMLElement() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !tt.wantErr && tt.check != nil {
				if !tt.check(result) {
					t.Errorf("insertXMLElement() result check failed: %s", result)
				}
			}
		})
	}
}
