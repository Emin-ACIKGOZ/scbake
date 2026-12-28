// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package tasks

import (
	"context"
	"testing"

	"scbake/internal/types"
)

// TestExecCommandTaskValidateNoOpCharacterization pins the current Validate
// behavior at fd94173. Current limitation: Validate is
// a documented no-op and returns nil even when Execute fails for the same
// starting state because the command is missing. This characterizes the gap
// rather than endorsing Validate/Execute parity for opaque commands.
func TestExecCommandTaskValidateNoOpCharacterization(t *testing.T) {
	task := &ExecCommandTask{Cmd: "definitely-missing-command"}
	tc := types.TaskContext{Ctx: context.Background(), TargetPath: t.TempDir()}

	if err := task.Validate(tc); err != nil {
		t.Fatalf("Validate() = %v, want nil no-op", err)
	}
	if err := task.Execute(tc); err == nil {
		t.Fatal("Execute() of a missing command succeeded, want failure")
	}
}

// TestScaffoldTaskValidateNoOpCharacterization pins the current Validate
// behavior at fd94173. Current limitation: Validate is
// a documented no-op and returns nil even though Execute fails without an
// active transaction. This characterizes the gap without changing behavior.
func TestScaffoldTaskValidateNoOpCharacterization(t *testing.T) {
	task := &ScaffoldTask{Cmd: "definitely-missing-command", Sentinel: "package.json"}
	tc := types.TaskContext{Ctx: context.Background(), TargetPath: t.TempDir()}

	if err := task.Validate(tc); err != nil {
		t.Fatalf("Validate() = %v, want nil no-op", err)
	}
	if err := task.Execute(tc); err == nil {
		t.Fatal("Execute() without an active transaction succeeded, want failure")
	}
}
