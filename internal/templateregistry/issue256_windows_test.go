// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build windows

package templateregistry

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

const (
	windowsStressConfigEnv  = "SCBAKE_REGISTRY_STRESS_CONFIG"
	windowsStressWorkerEnv  = "SCBAKE_REGISTRY_STRESS_WORKER"
	windowsStressIterations = 12
)

// TestIssue256WindowsConcurrentProcesses stresses lock release contention across
// multiple processes on Windows: each helper process repeatedly adds and
// removes its own registry while other processes contend for the same lock.
func TestIssue256WindowsConcurrentProcesses(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")

	const workers = 6
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			//nolint:gosec // re-exec the current test binary as a lock stress helper
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestIssue256WindowsStressHelper$")
			cmd.Env = append(os.Environ(),
				windowsStressConfigEnv+"="+configPath,
				fmt.Sprintf("%s=%d", windowsStressWorkerEnv, w),
			)
			if out, err := cmd.CombinedOutput(); err != nil {
				errs <- fmt.Errorf("worker %d failed: %v: %s", w, err, out)
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}

	data, err := readConfigFile(configPath)
	if err != nil {
		t.Fatalf("reading config after stress: %v", err)
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("config is not valid JSON after stress: %v\n%s", err, data)
	}
	if len(cfg.Registries) != 0 {
		t.Fatalf("expected all per-worker registries to be removed, got %d", len(cfg.Registries))
	}
	assertNoConfigResidue(t, dir)
}

// TestIssue256WindowsStressHelper is the child half of the Windows stress test.
func TestIssue256WindowsStressHelper(t *testing.T) {
	configPath := os.Getenv(windowsStressConfigEnv)
	if configPath == "" {
		t.Skip("helper process only")
	}
	worker := os.Getenv(windowsStressWorkerEnv)
	m := NewManagerWithPaths(configPath, "")
	for i := 0; i < windowsStressIterations; i++ {
		name := fmt.Sprintf("w%s-%d", worker, i)
		if err := m.Add(name, "https://example.com/"+name, "", "", ""); err != nil {
			fmt.Fprintf(os.Stderr, "helper add %s: %v\n", name, err)
			os.Exit(2)
		}
		if err := m.Remove(name); err != nil {
			fmt.Fprintf(os.Stderr, "helper remove %s: %v\n", name, err)
			os.Exit(3)
		}
	}
}
