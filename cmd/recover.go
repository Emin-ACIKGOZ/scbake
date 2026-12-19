// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"fmt"
	"path/filepath"
	"scbake/internal/filesystem/transaction"
	"scbake/internal/manifest"

	"github.com/spf13/cobra"
)

var recoverDiscardFlag bool

var recoverCmd = &cobra.Command{
	Use:   "recover [path]",
	Short: "Roll back an interrupted transaction",
	Long: `Finds a transaction left behind by a crash or SIGKILL and rolls it back from
its on-disk journal, restoring backed-up files and deleting paths the interrupted
run created.

Recovery refuses to touch a transaction whose process is still running or
whose owner cannot be verified. Legacy journals without a process start token
are refused while their PID exists; pass --force to treat that PID as stale and
roll the transaction back, or --discard to delete it without restoring its
backups. A verified live owner is always refused. Recovering an interrupted
'new' removes the bootstrap project directory as a whole.`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		targetPath := "."
		if len(args) > 0 {
			targetPath = args[0]
		}

		absPath, err := filepath.Abs(targetPath)
		if err != nil {
			return fmt.Errorf("resolving path: %w", err)
		}

		rootPath, err := manifest.FindProjectRootWithOptions(absPath, manifest.DiscoveryOptions{
			AllowAncestorSearch: allowAncestorSearch,
		})
		if err != nil {
			return fmt.Errorf("finding project root: %w", err)
		}

		if dryRun {
			pending, err := transaction.ListPendingContext(ctx, rootPath)
			if err != nil {
				return err
			}
			for _, tx := range pending {
				if err := tx.LivenessError(); err != nil && (tx.Verified || (!recoverDiscardFlag && !force)) {
					return err
				}
				action := "recover"
				if recoverDiscardFlag {
					action = "discard"
				}
				fmt.Printf("Would %s transaction in %s (pid %d).\n", action, tx.Dir, tx.PID)
			}
			if len(pending) == 0 {
				fmt.Println("No interrupted transaction found.")
			}
			return nil
		}

		recovered, err := transaction.RecoverContextWithOptions(ctx, rootPath, transaction.RecoverOptions{
			Discard: recoverDiscardFlag,
			Force:   force,
		})
		if err != nil {
			return err
		}
		if recovered == 0 {
			fmt.Println("No interrupted transaction found.")
			return nil
		}
		if recoverDiscardFlag {
			fmt.Printf("Discarded %d interrupted transaction(s).\n", recovered)
			return nil
		}
		fmt.Printf("Recovered %d interrupted transaction(s).\n", recovered)
		return nil
	},
}

func init() {
	recoverCmd.Flags().BoolVar(
		&recoverDiscardFlag,
		"discard",
		false,
		"Delete an unrecoverable transaction without restoring its backups",
	)
}
