// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package git

import (
	"fmt"
	"os"
	"path/filepath"
	"scbake/internal/preflight"
	"scbake/internal/types"
	"scbake/internal/util/fileutil"
	"scbake/pkg/tasks"
)

// Handler implements templates.Handler.
type Handler struct{}

var metadata = types.TemplateMetadata{
	Description:      "Initialize a Git repository and create the initial commit",
	RequiredBinaries: []string{"git"},
}

// TemplateMetadata implements templates.MetadataProvider.
func (h *Handler) TemplateMetadata() types.TemplateMetadata { return metadata }

// gitCmd is the Git executable invoked for repository setup tasks.
const gitCmd = "git"

// internalStateExclude is the pathspec magic that keeps scbake's private state
// directory out of the initial commit even when no language pack supplied a
// .gitignore. A committed journal can make a clone report drift and lets
// `scbake recover` replay stale filesystem operations against the checkout.
//
// The glob form matches descendants without naming a literal `.scbake` path.
// Naming `.scbake` itself makes Git complain when a generated .gitignore or a
// global excludesFile ignores that path; the glob is simply a non-matching
// exclude in that case instead of an error.
const internalStateExclude = ":(exclude,glob)**/.scbake/**"

// internalStateIgnore keeps scbake's private state out of the working tree even
// when no selected template provides a .gitignore. It is written to the
// repository-local exclude file, which is never committed.
const internalStateIgnore = ".scbake/\n"

// internalStateIgnorePath is repository-local. `git init` normally creates it,
// but a custom or empty template may omit the info directory; the init task
// creates that directory as tracked state. Predicting the file lets rollback
// remove it instead of trying to restore a backup inside a removed .git
// directory.
var internalStateIgnorePath = filepath.Join(fileutil.GitDir, "info", "exclude")

// GetTasks returns the plan to initialize a Git repository.
// It performs `git init`, `git add .`, and `git commit` for a fresh target.
//
// Security (SCB-037): a pre-existing `.git` entry is untrusted input. Even
// with hooks disabled via `-c core.hooksPath=<devnull>`, invoking Git inside an
// attacker-controlled repository still executes attacker code through
// `filter.*.clean` (run by `git add`) and `core.fsmonitor` (run by `git add`
// and `git status`), both read from the untrusted `.git/config`. Disabling hooks
// is therefore only a partial mitigation.
//
// To stay fail-closed we schedule NO Git tasks at all when the target already
// contains a `.git` entry: we never run `git init`, `git add`, or
// `git commit` inside a repository we did not create. A fresh target (no `.git`)
// is initialized and committed with hooks disabled, and we keep the transaction
// tracking that predicts creation of `.git`.
func (h *Handler) GetTasks(targetPath string, _ string, _ string) ([]types.Task, error) {
	// Determine whether the target is already a Git repository or inside a
	// work tree. If so, treat the repository as hostile and refuse to run any
	// Git command that mutates it.
	//
	// preflight.GitSkipReason uses os.Lstat, not os.Stat, for the `.git` entry:
	// Stat follows symlinks, so a `.git` that is a dangling symlink (or a
	// symlink whose chain dangles) would look absent and let us schedule
	// `git init`. Git would then follow that symlink and create the repository
	// outside the target, or a swapped symlink could point at an
	// attacker-controlled repo whose `filter.*.clean`/`core.fsmonitor` execute.
	// Lstat observes the link itself, so any `.git` entry (dangling symlink,
	// symlink to anywhere, regular file, or directory) is treated as a
	// pre-existing repository and no Git tasks are scheduled (fail closed).
	// Only after that short-circuit may the helper run read-only
	// `git rev-parse` (with a filesystem `.git` marker fallback) to discover an
	// ancestor work tree.
	if preflight.GitSkipReason(targetPath) != "" {
		return nil, nil
	}

	var plan []types.Task

	// Use PrioritySequence to avoid magic numbers and ensure strictly ordered execution
	// within the VersionControl band.
	seq, err := types.NewPrioritySequence(types.PrioVersionControl, types.MaxVersionControl)
	if err != nil {
		return nil, fmt.Errorf("failed to create priority sequence: %w", err)
	}

	// core.hooksPath points at a path that cannot contain hooks: os.DevNull is
	// "/dev/null" on Unix and "NUL" on Windows. Git then finds no hook to run,
	// so a planted pre-commit hook is ignored on every supported platform.
	noHooks := "core.hooksPath=" + os.DevNull

	// Task 1: Initialize Git repository (only for a fresh target).
	// We predict creation of GitDir so the transaction tracks it. Rollback
	// removes a created GitDir only when it is empty; a populated repository is
	// kept as conservative residue rather than deleted.
	prio, err := seq.Next()
	if err != nil {
		return nil, err
	}
	plan = append(plan, &tasks.ExecCommandTask{
		Cmd:              gitCmd,
		Args:             []string{"init"},
		Desc:             "Initialize Git repository",
		TaskPrio:         int(prio),
		RunInTarget:      true,
		PredictedCreated: []string{fileutil.GitDir, internalStateIgnorePath},
	})

	// Task 2: Ensure the repository metadata directory exists. A custom or
	// empty git template is not guaranteed to provide info/exclude, so create
	// the parent before appending to it. Tracking this path lets rollback remove
	// it when git init did not create it.
	prio, err = seq.Next()
	if err != nil {
		return nil, err
	}
	plan = append(plan, &tasks.CreateDirTask{
		Path:     filepath.Dir(internalStateIgnorePath),
		Desc:     "Create Git metadata directory",
		TaskPrio: int(prio),
	})

	// Task 3: Keep scbake's private state out of the worktree. The git-only
	// flow has no .gitignore, and tooling templates such as makefile do not
	// provide one either, so without this the private .scbake state leaves the
	// new repository dirty. The exclude file is repository-local and never part
	// of the scaffold.
	prio, err = seq.Next()
	if err != nil {
		return nil, err
	}
	plan = append(plan, &tasks.AppendFileTask{
		FilePath: internalStateIgnorePath,
		Content:  internalStateIgnore,
		Desc:     "Ignore scbake transaction state",
		TaskPrio: int(prio),
	})

	// Task 4: Stage all files with hooks disabled. `.scbake` holds transaction
	// backups and the recovery journal; it is local process state, never a
	// project artifact, so it must not enter the initial commit even when the
	// selected templates do not provide a .gitignore that excludes it.
	prio, err = seq.Next()
	if err != nil {
		return nil, err
	}
	plan = append(plan, &tasks.ExecCommandTask{
		Cmd:         gitCmd,
		Args:        []string{"-c", noHooks, "add", "--", ".", internalStateExclude},
		Desc:        "Stage files",
		TaskPrio:    int(prio),
		RunInTarget: true,
	})

	// Task 5: Create initial commit with hooks disabled.
	// We use "commit -m ..." to snapshot the scaffolding state.
	// Note: If 'git add' found nothing (e.g. empty dir), this might fail with "nothing to commit".
	// However, scbake always creates the manifest at minimum, so this should usually succeed.
	prio, err = seq.Next()
	if err != nil {
		return nil, err
	}
	plan = append(plan, &tasks.ExecCommandTask{
		Cmd:         gitCmd,
		Args:        []string{"-c", noHooks, "commit", "--allow-empty", "-m", "scbake: Apply templates"},
		Desc:        "Create initial commit",
		TaskPrio:    int(prio),
		RunInTarget: true,
		// Explicitly track internal mutations if they don't already exist.
		PredictedCreated: []string{fileutil.GitDir},
	})

	return plan, nil
}
