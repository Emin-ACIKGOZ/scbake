// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"errors"
	"fmt"
	"scbake/internal/templateregistry"
	"strings"
	"testing"
)

// TestReportRegistryWarnings checks that only errors consisting entirely of
// committed-mutation warnings are reported as warnings (success), while any
// mixed ordinary error still propagates as a failure.
func TestReportRegistryWarnings(t *testing.T) {
	durability := &templateregistry.DurabilityWarning{
		Path: "/tmp/registries.json",
		Err:  errors.New("sync boom"),
	}
	eviction := &templateregistry.EvictionWarning{
		Registry: "acme",
		Path:     "/tmp/.evict-123",
		Err:      errors.New("remove boom"),
	}
	ordinary := errors.New("ordinary failure")

	tests := []struct {
		name     string
		err      error
		want     bool
		wantSubs []string
	}{
		{
			name:     "durability only",
			err:      durability,
			want:     true,
			wantSubs: []string{"Warning:", "updated", "sync boom"},
		},
		{
			name:     "eviction only",
			err:      eviction,
			want:     true,
			wantSubs: []string{"Warning:", "removed", "remove boom"},
		},
		{
			name:     "combined warnings",
			err:      errors.Join(durability, eviction),
			want:     true,
			wantSubs: []string{"Warning:", "sync boom", "remove boom"},
		},
		{
			name:     "wrapped warning",
			err:      fmt.Errorf("context: %w", durability),
			want:     true,
			wantSubs: []string{"Warning:", "sync boom"},
		},
		{
			name:     "durability plus ordinary",
			err:      errors.Join(durability, ordinary),
			want:     false,
			wantSubs: []string{"Warning:", "sync boom"},
		},
		{
			name:     "nested mixed warnings and ordinary",
			err:      errors.Join(errors.Join(durability, eviction), ordinary),
			want:     false,
			wantSubs: []string{"Warning:", "sync boom", "remove boom"},
		},
		{
			name: "ordinary only",
			err:  ordinary,
			want: false,
		},
		{
			name: "nil",
			err:  nil,
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got bool
			stderr := captureStderr(t, func() {
				got = reportRegistryWarnings(tt.err)
			})
			if got != tt.want {
				t.Errorf("reportRegistryWarnings() = %v, want %v; stderr=%q", got, tt.want, stderr)
			}
			for _, sub := range tt.wantSubs {
				if !strings.Contains(stderr, sub) {
					t.Errorf("stderr missing %q: %q", sub, stderr)
				}
			}
		})
	}
}
