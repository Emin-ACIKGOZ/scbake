// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// TestIssue256ConcurrentCLIAdds is the cross-process acceptance test: 32
// parallel `template registry add` processes leave all 32 entries in valid JSON,
// while a concurrent `registry list` reader never fails on a partial file.
//
//nolint:cyclop // end-to-end concurrent process orchestration and assertions
func TestIssue256ConcurrentCLIAdds(t *testing.T) {
	isolateUserDirs(t)
	configDir, err := os.UserConfigDir()
	if err != nil {
		t.Fatalf("cannot determine user config dir: %v", err)
	}
	configFile := filepath.Join(configDir, "scbake", "registries.json")

	const n = 32
	type result struct {
		i   int
		out string
		err error
	}
	var writers sync.WaitGroup
	start := make(chan struct{})
	results := make(chan result, n)
	for i := 0; i < n; i++ {
		writers.Add(1)
		go func(i int) {
			defer writers.Done()
			<-start
			//nolint:gosec // binaryPath is built by this test package's TestMain
			cmd := exec.CommandContext(context.Background(), binaryPath,
				"template", "registry", "add",
				fmt.Sprintf("r%d", i), fmt.Sprintf("https://example.com/%d", i),
			)
			cmd.Env = os.Environ()
			var out bytes.Buffer
			cmd.Stdout = &out
			cmd.Stderr = &out
			err := cmd.Run()
			results <- result{i: i, out: out.String(), err: err}
		}(i)
	}

	var done atomic.Bool
	readerErr := make(chan error, 1)
	go func() {
		for {
			cmd := exec.CommandContext(context.Background(), binaryPath, "template", "registry", "list")
			cmd.Env = os.Environ()
			out, err := cmd.CombinedOutput()
			if err != nil {
				readerErr <- fmt.Errorf("registry list failed: %v\n%s", err, out)
				return
			}
			if done.Load() {
				readerErr <- nil
				return
			}
		}
	}()

	close(start)
	writers.Wait()
	done.Store(true)
	close(results)
	for res := range results {
		if res.err != nil {
			t.Fatalf("concurrent add r%d failed: %v\n%s", res.i, res.err, res.out)
		}
	}
	if err := <-readerErr; err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(filepath.Clean(configFile))
	if err != nil {
		t.Fatalf("reading registry config: %v", err)
	}
	var cfg struct {
		Registries []struct {
			Name string `json:"name"`
		} `json:"registries"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("registry config is not valid JSON: %v\n%s", err, data)
	}
	if len(cfg.Registries) != n {
		t.Fatalf("expected %d registries after concurrent adds, got %d", n, len(cfg.Registries))
	}
	seen := make(map[string]bool, n)
	for _, r := range cfg.Registries {
		seen[r.Name] = true
	}
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("r%d", i)
		if !seen[name] {
			t.Errorf("registry %q is missing after concurrent adds", name)
		}
	}
	if _, err := os.Lstat(configFile + ".lock"); !os.IsNotExist(err) {
		t.Errorf("registry lock file was left behind: %v", err)
	}
	tempMatches, err := filepath.Glob(filepath.Join(filepath.Dir(configFile), ".registries.json.tmp-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(tempMatches) != 0 {
		t.Errorf("registry temp files were left behind: %s", strings.Join(tempMatches, ", "))
	}
}
