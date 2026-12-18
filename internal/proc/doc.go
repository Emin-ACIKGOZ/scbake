// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

// Package proc provides process liveness and start-token helpers so recovery
// and manifest temp ownership can avoid acting on a reused PID.
//
// Start tokens come from /proc on Linux. Darwin, BSD, and Windows have no
// token here, so liveness falls back to a PID-only check: a recycled PID can be
// treated as a live owner until that process exits. This is a conservative
// retention limitation (it never deletes a live owner's files), shared by
// transaction journal recovery and manifest temp cleanup.
package proc
