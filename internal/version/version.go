// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

// Package version holds the scbake build version used for provenance metadata.
package version

// Version is the scbake release version. Release builds set it at link time;
// local builds use "dev". The cmd package copies its -X target into this value
// at startup so existing release builds keep working unchanged.
var Version = "dev"
