// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

// Package proc provides process liveness and start-token helpers so recovery
// and manifest temp ownership can avoid acting on a reused PID.
//
// Process start tokens are available from /proc on Linux, the kinfo_proc
// libSystem sysctl on Darwin, and process creation times on Windows. Other Unix
// platforms without a token fall back to a PID-only check, where a live but
// unverifiable PID is treated as unknown rather than dead.
package proc
