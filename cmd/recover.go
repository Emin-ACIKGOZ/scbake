// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"scbake/internal/filesystem/transaction"
	"scbake/internal/manifest"
	"scbake/internal/util"

	"github.com/spf13/cobra"
)

var recoverDiscardFlag bool

// maxPreviewFiles caps how many project files a root-removal preview collects
// and lists. The preview stops walking once it has seen one file beyond this cap.
const maxPreviewFiles = 20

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
'new' removes the bootstrap project directory as a whole, so it also needs
--force. Use --dry-run to list the files that would be deleted.`,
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
		// Recovery deletes the symlink-resolved directory, so preview and force
		// checks must describe that same path, not an alias to it.
		rootPath, err = transaction.CanonicalRoot(rootPath)
		if err != nil {
			return fmt.Errorf("resolving project root: %w", err)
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
				if tx.RemovesRoot && !recoverDiscardFlag {
					if err := printRootRemoval(ctx, rootPath, tx); err != nil {
						return err
					}
					continue
				}
				fmt.Printf("Would %s transaction in %s (pid %d).\n", action, tx.Dir, tx.PID)
			}
			if len(pending) == 0 {
				fmt.Println("No interrupted transaction found.")
			}
			return nil
		}

		recovered, err := transaction.RecoverContextWithOptions(ctx, rootPath, transaction.RecoverOptions{
			Discard:          recoverDiscardFlag,
			Force:            force,
			ForceRootRemoval: force,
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

// printRootRemoval previews the project root deletion that recovering a
// transaction created by an interrupted `new` performs. Recovery removes the
// whole root, including scbake's state directory, so every file is counted.
// Directories are removed too but are not counted. The walk honors ctx and
// stops after maxPreviewFiles files, reporting a lower bound when more exist.
func printRootRemoval(ctx context.Context, rootPath string, tx transaction.PendingTransaction) error {
	var files []string
	truncated := false
	err := filepath.WalkDir(rootPath, func(path string, d fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		if len(files) == maxPreviewFiles {
			truncated = true
			return fs.SkipAll
		}
		rel, err := filepath.Rel(rootPath, path)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return fmt.Errorf("listing project root %q: %w", rootPath, util.SanitizeError(err))
	}

	fmt.Printf("Would recover transaction in %q (pid %d) by deleting project root %q and everything in it:\n", tx.Dir, tx.PID, rootPath)
	for _, file := range files {
		fmt.Printf("  %q\n", file)
	}
	next := "Rerun the same command with --force to delete them."
	if force {
		next = "Rerun the same command without --dry-run to delete them."
	}
	if truncated {
		fmt.Printf("Preview stopped after %d file(s); at least %d file(s) would be deleted. %s\n", len(files), len(files)+1, next)
		return nil
	}
	fmt.Printf("%d file(s) would be deleted; the count excludes directories, which are removed too. %s\n", len(files), next)
	return nil
}

func init() {
	recoverCmd.Flags().BoolVar(
		&recoverDiscardFlag,
		"discard",
		false,
		"Delete an unrecoverable transaction without restoring its backups",
	)
}
