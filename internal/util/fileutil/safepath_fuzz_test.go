// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package fileutil

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fuzzResolvePrefix resolves symlinks in the deepest existing ancestor and
// appends the remaining components. It is independent of production
// canonicalize so the oracle does not reuse the code under test.
func fuzzResolvePrefix(p string) (string, error) {
	p = filepath.Clean(p)
	existing := p
	var tail []string
	for {
		if _, err := os.Lstat(existing); err == nil {
			break
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			return "", os.ErrNotExist
		}
		tail = append(tail, filepath.Base(existing))
		existing = parent
	}
	resolved, err := filepath.EvalSymlinks(existing)
	if err != nil {
		return "", err
	}
	for i := len(tail) - 1; i >= 0; i-- {
		resolved = filepath.Join(resolved, tail[i])
	}
	return resolved, nil
}

// fuzzInsideOrEqual reports whether target is lexically at or inside base.
// Equality is intentional: SafePath accepts baseDir itself for targets such as
// "" and ".", matching the current production contract.
func fuzzInsideOrEqual(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// checkFuzzSafePath validates the SafePath postcondition for a successful
// return value: absolute, clean, lexically at/inside base, and symlink-resolved
// at/inside the resolved base.
func checkFuzzSafePath(baseAbs, got string) error {
	if !filepath.IsAbs(got) {
		return fmt.Errorf("result %q is not absolute", got)
	}
	if filepath.Clean(got) != got {
		return fmt.Errorf("result %q is not clean", got)
	}
	if !fuzzInsideOrEqual(baseAbs, got) {
		return fmt.Errorf("result %q escapes base %q lexically", got, baseAbs)
	}
	resolvedBase, err := fuzzResolvePrefix(baseAbs)
	if err != nil {
		return fmt.Errorf("resolve base %q: %w", baseAbs, err)
	}
	resolvedGot, err := fuzzResolvePrefix(got)
	if err != nil {
		return fmt.Errorf("resolve result %q: %w", got, err)
	}
	if !fuzzInsideOrEqual(resolvedBase, resolvedGot) {
		return fmt.Errorf("result %q resolves to %q outside %q", got, resolvedGot, resolvedBase)
	}
	return nil
}

// FuzzSafePath checks the containment contract for SafePath over arbitrary
// target strings against a temp fixture base/outside tree. Successful results
// must be absolute, clean paths lexically and symlink-resolved at or inside the
// base; traversal, foreign absolute paths, and escaping symlinks are rejected
// by the negative controls. Equality with baseDir is allowed for "" and "."
// per the current production contract.
func FuzzSafePath(f *testing.F) { //nolint:cyclop // fixture setup and invariant assertions are explicit
	parent := f.TempDir()
	base := filepath.Join(parent, "base")
	outside := filepath.Join(parent, "outside")
	if err := os.MkdirAll(filepath.Join(base, "sub"), DirPerms); err != nil {
		f.Fatal(err)
	}
	if err := os.MkdirAll(outside, DirPerms); err != nil {
		f.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "inside.txt"), []byte("x"), 0o600); err != nil {
		f.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("x"), 0o600); err != nil {
		f.Fatal(err)
	}

	// Symlink creation may be unavailable on unprivileged Windows runners.
	// Guard the negative fixture so seed/fuzz runtime stays cross-platform.
	escapeSymlink := os.Symlink(outside, filepath.Join(base, "escape")) == nil
	_ = os.Symlink(filepath.Join("..", "outside"), filepath.Join(base, "escape-rel"))
	_ = os.Symlink("inside.txt", filepath.Join(base, "oklink"))

	seeds := []string{
		"inside.txt", "sub/new.txt", ".", "", "..", "../outside/secret.txt",
		"/etc/passwd", `\windows\system32`, "escape/secret.txt",
		"escape-rel/secret.txt", "oklink", "sub/../../outside/secret.txt",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	baseAbs, err := filepath.Abs(base)
	if err != nil {
		f.Fatal(err)
	}
	baseAbs = filepath.Clean(baseAbs)

	f.Fuzz(func(t *testing.T, target string) {
		if len(target) > 1024 {
			t.Skip("bounded input size")
		}
		got, err := SafePath(base, target)
		if err != nil {
			return
		}
		if escapeSymlink && target == "escape/secret.txt" {
			t.Fatalf("SafePath(%q) unexpectedly succeeded with %q", target, got)
		}
		if err := checkFuzzSafePath(baseAbs, got); err != nil {
			t.Fatalf("SafePath(%q) = %q: %v", target, got, err)
		}
	})
}

func TestSafePathFuzzNegativeControl(t *testing.T) { //nolint:cyclop // negative controls cover traversal, symlink, and oracle mutation cases
	parent := t.TempDir()
	base := filepath.Join(parent, "base")
	outside := filepath.Join(parent, "outside")
	if err := os.MkdirAll(base, DirPerms); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, DirPerms); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"..", "../outside", "/etc/passwd"} {
		if got, err := SafePath(base, target); err == nil {
			t.Fatalf("SafePath(%q) unexpectedly accepted: %q", target, got)
		}
	}
	if err := os.Symlink(outside, filepath.Join(base, "escape")); err == nil {
		if got, err := SafePath(base, "escape/secret.txt"); err == nil {
			t.Fatalf("SafePath accepted escaping symlink path: %q", got)
		}
	}

	baseAbs, err := filepath.Abs(base)
	if err != nil {
		t.Fatal(err)
	}
	baseAbs = filepath.Clean(baseAbs)
	if err := checkFuzzSafePath(baseAbs, baseAbs); err != nil {
		t.Fatalf("base equality must be allowed for the current contract: %v", err)
	}
	if err := checkFuzzSafePath(baseAbs, filepath.Join(outside, "secret.txt")); err == nil {
		t.Fatal("oracle accepted a path outside the base")
	}
	if err := checkFuzzSafePath(baseAbs, "relative.txt"); err == nil {
		t.Fatal("oracle accepted a relative result")
	}
	if err := checkFuzzSafePath(baseAbs, baseAbs+string(filepath.Separator)+"sub"+string(filepath.Separator)+".."+string(filepath.Separator)+"inside.txt"); err == nil {
		t.Fatal("oracle accepted an unclean result")
	}
}
