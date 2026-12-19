// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package provenance

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSourceRoundTrip(t *testing.T) {
	hash := strings.Repeat("a", 64)
	identity := strings.Repeat("b", 64)
	cases := []struct {
		name string
		src  Source
		want string
	}{
		{name: "builtin", src: Source{Kind: KindBuiltin, Version: "v0.16.32"}, want: "builtin@v0.16.32"},
		{name: "builtin dev", src: Source{Kind: KindBuiltin, Version: "dev"}, want: "builtin@dev"},
		{name: "builtin slash colon", src: Source{Kind: KindBuiltin, Version: "release/v1:beta"}, want: "builtin@release/v1:beta"},
		{name: "builtin encoded", src: Source{Kind: KindBuiltin, Version: "v1 beta"}, want: "builtin@v1%20beta"},
		{name: "override", src: Source{Kind: KindOverride, Hash: hash}, want: "override:" + hash},
		{name: "registry", src: Source{Kind: KindRegistry, Registry: "team", Version: "1.2.3"}, want: "registry:team@1.2.3"},
		{
			name: "registry with identity",
			src:  Source{Kind: KindRegistry, Registry: "team", Version: "v1", Identity: identity},
			want: "registry:team@v1#" + identity,
		},
		{
			name: "unversioned registry with identity",
			src:  Source{Kind: KindRegistry, Registry: "team", Identity: identity},
			want: "registry:team@#" + identity,
		},
		{
			name: "registry encoded name and version",
			src:  Source{Kind: KindRegistry, Registry: "team @ corp", Version: "rel/1:beta", Identity: identity},
			want: "registry:team%20%40%20corp@rel/1:beta#" + identity,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.src.String(); got != tc.want {
				t.Fatalf("String() = %q, want %q", got, tc.want)
			}
			parsed, err := Parse(tc.want)
			if err != nil {
				t.Fatalf("Parse(%q): %v", tc.want, err)
			}
			if parsed != tc.src {
				t.Errorf("Parse(%q) = %+v, want %+v", tc.want, parsed, tc.src)
			}
		})
	}
}

func TestCompositeSourcesRoundTrip(t *testing.T) {
	overrideHash := strings.Repeat("a", 64)
	identity := strings.Repeat("c", 64)
	builtin, err := Builtin("v1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	override, err := Override(overrideHash)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := RegistryWithIdentity("team", "v1", identity)
	if err != nil {
		t.Fatal(err)
	}

	got := FormatAll([]Source{registry, override, builtin, override})
	want := "builtin@v1.0.0;override:" + overrideHash + ";registry:team@v1#" + identity
	if got != want {
		t.Fatalf("FormatAll = %q, want %q", got, want)
	}
	parsed, err := ParseAll(got)
	if err != nil {
		t.Fatalf("ParseAll(%q): %v", got, err)
	}
	if len(parsed) != 3 {
		t.Fatalf("ParseAll returned %d sources, want 3: %+v", len(parsed), parsed)
	}
	if _, err := Parse(got); err == nil {
		t.Error("Parse accepted a composite source; want single-descriptor error")
	}
	if err := Validate(got); err != nil {
		t.Errorf("Validate(composite) = %v, want nil", err)
	}
}

func TestConstructorsValidate(t *testing.T) { //nolint:cyclop // assertion-heavy constructor matrix
	if _, err := Builtin(""); err == nil {
		t.Error("Builtin accepted an empty version")
	}
	if _, err := Builtin("release/v1:beta"); err != nil {
		t.Errorf("Builtin rejected slash/colon version: %v", err)
	}
	if _, err := RegistryWithIdentity("team", "", ""); err == nil {
		t.Error("RegistryWithIdentity accepted neither version nor identity")
	}
	src, err := RegistryWithIdentity("team", "", strings.Repeat("d", 64))
	if err != nil {
		t.Fatalf("RegistryWithIdentity unversioned: %v", err)
	}
	if src.Version != "" || src.Identity == "" || strings.Contains(src.String(), "latest") {
		t.Errorf("unversioned source = %q, want empty version with identity", src.String())
	}
	literal, err := RegistryWithIdentity("team", "latest", strings.Repeat("d", 64))
	if err != nil {
		t.Fatal(err)
	}
	if literal.String() == src.String() {
		t.Errorf("literal version latest collided with unversioned source %q", src.String())
	}
	if _, err := RegistryWithIdentity("team", "v1", "short"); err == nil {
		t.Error("RegistryWithIdentity accepted a malformed identity")
	}
	if _, err := Override("abc"); err == nil {
		t.Error("Override accepted a short hash")
	}
	if _, err := RegistryWithIdentity("bad\xff", "v1", ""); err == nil {
		t.Error("RegistryWithIdentity accepted an invalid UTF-8 name")
	}
	for _, name := range []string{"bad\u009bname", "bad\u202ename", "bad\u2066name"} {
		if _, err := RegistryWithIdentity(name, "v1", ""); err == nil {
			t.Errorf("RegistryWithIdentity accepted unsafe name %q", name)
		}
		if _, err := Parse("registry:" + strings.ReplaceAll(name, "\u009b", "%C2%9B") + "@v1"); err == nil {
			t.Errorf("Parse accepted unsafe encoded name %q", name)
		}
	}
	for _, version := range []string{"v\u009b31m", "v\u202e", "v1\x01", string([]byte{0xff})} {
		if _, err := RegistryWithIdentity("team", version, ""); err == nil {
			t.Errorf("RegistryWithIdentity accepted unsafe version %q", version)
		}
		if _, err := Builtin(version); err == nil {
			t.Errorf("Builtin accepted unsafe version %q", version)
		}
	}
}

func TestValidateEnforcesCanonicalComposites(t *testing.T) {
	identity := strings.Repeat("d", 64)
	valid := "builtin@v1;registry:team@v1#" + identity
	if err := Validate(valid); err != nil {
		t.Fatalf("Validate(%q) = %v, want nil", valid, err)
	}
	invalid := []string{
		"registry:team@v1#" + identity + ";builtin@v1",
		"builtin@v1;builtin@v1",
		"builtin@v%31",
		"registry:te%61m@v1#" + identity,
		"builtin@v1;",
		";builtin@v1",
	}
	for _, raw := range invalid {
		t.Run(raw, func(t *testing.T) {
			if err := Validate(raw); err == nil {
				t.Fatalf("Validate(%q) = nil, want non-canonical error", raw)
			}
		})
	}
}

func TestParseRejectsMalformedSources(t *testing.T) {
	cases := []string{
		"",
		"builtin",
		"builtin@",
		"builtin@v1 v2",
		"builtin@v1\x01",
		"override",
		"override:",
		"override:abc",
		"override:" + strings.Repeat("A", 64),
		"override:" + strings.Repeat("g", 64),
		"registry",
		"registry:",
		"registry:team",
		"registry:team@",
		"registry:@v1",
		"registry:a@b@v1",
		"registry:te am@v1",
		"registry:team@v 1",
		"registry:../team@v1",
		"registry:team@v1#",
		"registry:team@v1#short",
		"registry:team@v1#x#y",
		"registry:team@v1;",
		";registry:team@v1",
		"builtin@%FF",
		"builtin@%1B",
		"registry:bad%FF@v1",
		"registry:team@%C2%9B31m",
		"registry:bad%C2%9Bname@v1",
		"registry:bad%E2%80%AEname@v1",
		"unknown:x",
	}
	for _, raw := range cases {
		t.Run(raw, func(t *testing.T) {
			if _, err := Parse(raw); err == nil {
				t.Fatalf("Parse(%q) = nil error, want malformed-source error", raw)
			}
			if err := Validate(raw); err == nil && raw != "" {
				t.Fatalf("Validate(%q) = nil error, want malformed-source error", raw)
			}
		})
	}
}

func TestValidateAllowsLegacyEmptySource(t *testing.T) {
	if err := Validate(""); err != nil {
		t.Fatalf("Validate(empty) = %v, want nil for legacy manifests", err)
	}
	if err := Validate("builtin@dev"); err != nil {
		t.Fatalf("Validate(valid) = %v, want nil", err)
	}
	if err := Validate("nonsense"); err == nil {
		t.Fatal("Validate(nonsense) = nil, want error")
	}
}

func TestOverrideHashIsCanonicalAndPortable(t *testing.T) { //nolint:cyclop // assertion-heavy portability matrix
	base := t.TempDir()
	dir := filepath.Join(base, "tpl")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	hash1, err := OverrideHash(dir)
	if err != nil {
		t.Fatalf("OverrideHash: %v", err)
	}
	hash2, err := OverrideHash(filepath.Join(dir, "."))
	if err != nil {
		t.Fatalf("OverrideHash(cleaned spelling): %v", err)
	}
	if hash1 != hash2 {
		t.Errorf("hash differs for equivalent spellings: %q != %q", hash1, hash2)
	}
	other, err := OverrideHash(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if hash1 == other {
		t.Error("different override directories produced the same hash")
	}
	if _, err := OverrideHash(""); err == nil {
		t.Error("OverrideHash accepted an empty directory")
	}

	// Relative-to-root identities match across clone roots with the same layout.
	rootA := filepath.Join(base, "clone-a", "repo")
	rootB := filepath.Join(base, "clone-b", "repo")
	overrideA := filepath.Join(base, "clone-a", "tpl")
	overrideB := filepath.Join(base, "clone-b", "tpl")
	for _, d := range []string{rootA, rootB, overrideA, overrideB} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	relA, err := OverrideHashForRoot(rootA, overrideA)
	if err != nil {
		t.Fatal(err)
	}
	relB, err := OverrideHashForRoot(rootB, overrideB)
	if err != nil {
		t.Fatal(err)
	}
	if relA != relB {
		t.Errorf("relative override identity not portable: %q != %q", relA, relB)
	}

	// Symlink aliases canonicalize to the same identity.
	link := filepath.Join(base, "tpl-link")
	if err := os.Symlink(dir, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	linked, err := OverrideHash(link)
	if err != nil {
		t.Fatalf("OverrideHash(symlink): %v", err)
	}
	if linked != hash1 {
		t.Errorf("symlink identity = %q, want %q", linked, hash1)
	}
}
