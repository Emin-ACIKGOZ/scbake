// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"errors"

	"github.com/spf13/cobra"
)

// usageError marks an error as a genuine CLI usage error that should print
// command usage even when the command otherwise silences usage on runtime
// failures. Its Error text is exactly the underlying error's text.
type usageError struct {
	cmd *cobra.Command
	err error
}

func (e *usageError) Error() string {
	return e.err.Error()
}

func (e *usageError) Unwrap() error {
	return e.err
}

// wrapUsage classifies err as a CLI usage error for cmd.
func wrapUsage(cmd *cobra.Command, err error) error {
	if err == nil {
		return nil
	}
	var existing *usageError
	if errors.As(err, &existing) {
		return err
	}
	return &usageError{cmd: cmd, err: err}
}

// usageFlagError is installed as a per-command FlagErrorFunc.
func usageFlagError(cmd *cobra.Command, err error) error {
	return wrapUsage(cmd, err)
}

// usageArgs wraps an argument validator so its errors count as CLI usage
// errors while preserving the validator's exact error text.
func usageArgs(validate cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		return wrapUsage(cmd, validate(cmd, args))
	}
}

// setFlagSyntaxError distinguishes malformed --set key=value syntax, which is
// a CLI usage error, from semantic validation failures.
type setFlagSyntaxError struct {
	err error
}

func (e *setFlagSyntaxError) Error() string {
	return e.err.Error()
}

func (e *setFlagSyntaxError) Unwrap() error {
	return e.err
}

func isSetFlagSyntaxError(err error) bool {
	var target *setFlagSyntaxError
	return errors.As(err, &target)
}
