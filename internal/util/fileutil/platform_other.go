// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package fileutil

import "os"

// oNoFollow is unsupported on this platform. The value is intentionally zero so
// the safe open helpers still compile; write preflights reject symlinked final
// components explicitly, while read opens rely on the platform's native open
// semantics.
const oNoFollow = 0

// hardlinkCount is unavailable on this platform, so hard-link detection is a
// no-op.
func hardlinkCount(_ os.FileInfo) (uint64, bool) {
	return 0, false
}
