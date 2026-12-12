// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"scbake/internal/filesystem/transaction"
	"scbake/internal/manifest"
	"scbake/internal/util/fileutil"

	"github.com/spf13/cobra"
)

var recoverDiscardFlag bool

// maxPreviewFiles caps how many project files a recovery preview lists.
const maxPreviewFiles = 20

var recoverCmd = &cobra.Command{
	Use:   "recover [path]",
	Short: "Roll back an interrupted transaction",
	Long: `Finds a transaction left behind by a crash or SIGKILL and rolls it back from
its on-disk journal, restoring backed-up files and deleting paths the interrupted
run created.

Recovery refuses to touch a transaction whose process is still running. Use
--discard to delete an unrecoverable transaction directory without restoring
its backups. Recovering an interrupted 'new' removes the bootstrap project
directory as a whole, and needs --force. Use --dry-run to list what would be
deleted.`,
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
				if tx.Alive {
					return fmt.Errorf("transaction in %s is still running (pid %d)", tx.Dir, tx.PID)
				}
				action := "recover"
				if recoverDiscardFlag {
					action = "discard"
				}
				if tx.RemovesRoot && !recoverDiscardFlag {
					if err := printRootRemoval(rootPath, tx); err != nil {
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

		if !recoverDiscardFlag && !force {
			pending, err := transaction.ListPendingContext(ctx, rootPath)
			if err != nil {
				return err
			}
			for _, tx := range pending {
				if tx.RemovesRoot && !tx.Alive {
					return fmt.Errorf("recovering the interrupted 'new' in %s deletes project directory %s and every file in it; run 'scbake recover --dry-run' to review them, then rerun with --force", tx.Dir, rootPath)
				}
			}
		}

		recovered, err := transaction.RecoverContext(ctx, rootPath, recoverDiscardFlag)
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
// transaction created by an interrupted `new` performs. It lists the project
// files, excluding scbake's internal state directory, that would be removed.
func printRootRemoval(rootPath string, tx transaction.PendingTransaction) error {
	var files []string
	err := filepath.WalkDir(rootPath, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != rootPath && d.Name() == fileutil.InternalDir {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(rootPath, path)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return fmt.Errorf("listing project root %s: %w", rootPath, err)
	}

	fmt.Printf("Would recover transaction in %s (pid %d) by deleting project root %s and everything in it:\n", tx.Dir, tx.PID, rootPath)
	for i, file := range files {
		if i == maxPreviewFiles {
			fmt.Printf("  ... and %d more\n", len(files)-maxPreviewFiles)
			break
		}
		fmt.Printf("  %s\n", file)
	}
	fmt.Printf("%d file(s) would be deleted. Rerun with --force to delete them.\n", len(files))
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
