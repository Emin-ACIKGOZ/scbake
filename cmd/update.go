// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"fmt"
	"path/filepath"
	"scbake/internal/core"
	"scbake/internal/templateregistry"
	"scbake/internal/types"
	"scbake/internal/ui"

	"github.com/spf13/cobra"
)

// runUpdateTotalSteps is the number of milestones an update run emits: load
// manifest, plan, execute, persist manifest, commit. Update reports the load
// step itself and then runs the shared apply phases without repeating it, so
// the total matches the apply run (#271).
const runUpdateTotalSteps = runApplyTotalSteps

var (
	updateConflictStrategyFlag    string
	updateResetTemplateSourceFlag bool
)

var updateCmd = &cobra.Command{
	Use:   "update [path]",
	Short: "Update a generated project from its recorded templates",
	Long: `Re-applies the language pack and tooling templates recorded in scbake.toml,
bringing a generated project up to date without clobbering local edits.

With no template change the command is a no-op, so it is safe to run repeatedly.
A managed LICENSE that already matches its recorded hash is not re-rendered; use
apply --with compliance to change license terms.

Each recorded template entry pins its source provenance: a built-in version,
an override directory hash, or a registry name and version. Update refuses when
the current resolution differs from that source, so a custom override cannot
silently revert to the built-in template. Supply the recorded --template-dir or
registry configuration, or pass --reset-template-source to accept the new
source explicitly.

Paths detached with 'scbake unmanage' stay unmanaged: update does not re-manage
them, not even with --force. Re-manage one by running 'scbake apply --force'
with the same language/template selection and path.`,
	Args:         usageArgs(cobra.MaximumNArgs(1)),
	SilenceUsage: true,
	PreRunE: func(cmd *cobra.Command, _ []string) error {
		return wrapUsage(cmd, types.ValidateConflictStrategy(updateConflictStrategyFlag))
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		manifestPathArg := "."
		targetPath := "."
		if len(args) > 0 {
			manifestPathArg = args[0]
			targetPath = args[0]
		}

		absPath, err := filepath.Abs(targetPath)
		if err != nil {
			return fmt.Errorf("resolving path: %w", err)
		}

		resolvedTemplateDir, err := resolveTemplateDir(templateDirFlag)
		if err != nil {
			return err
		}

		rc := core.RunContext{
			TargetPath:          absPath,
			ManifestPathArg:     manifestPathArg,
			DryRun:              dryRun,
			Force:               force,
			ConflictStrategy:    updateConflictStrategyFlag,
			ResetTemplateSource: updateResetTemplateSourceFlag,
			TemplateDir:         resolvedTemplateDir,
			Ctx:                 cmd.Context(),
			AllowAncestorSearch: allowAncestorSearch,
			ResolveRegistryPolicy: func(langName string, withTemplates []string) (string, []string, []templateregistry.RegistryPolicy, error) {
				return registryPolicy(langName, withTemplates)
			},
		}

		reporter := ui.NewReporter(runUpdateTotalSteps, dryRun)
		if err := core.RunUpdate(rc, reporter); err != nil {
			return err
		}
		if dryRun {
			fmt.Println("✅ Dry run complete; no changes written.")
			return nil
		}
		fmt.Println("✅ Success! 'update' command finished.")
		return nil
	},
}

func init() {
	updateCmd.SetFlagErrorFunc(usageFlagError)
	updateCmd.Flags().StringVar(
		&updateConflictStrategyFlag,
		"conflict-strategy",
		types.ConflictMerge,
		"Conflict resolution strategy: merge, fail, overwrite, artifact, keep-local",
	)
	updateCmd.Flags().BoolVar(
		&updateResetTemplateSourceFlag,
		"reset-template-source",
		false,
		"Accept a template source that differs from the recorded provenance",
	)
}
