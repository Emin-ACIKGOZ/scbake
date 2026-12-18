// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package filelock

import "syscall"

// syscallEINVAL is kept in one place so the Darwin retry classifier compiles on
// every platform, including Windows where syscall.EINVAL exists but is never
// matched because goos must be "darwin".
var syscallEINVAL = syscall.EINVAL
