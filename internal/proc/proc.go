// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package proc

const maxStartTokenLen = 32

// ValidStartToken reports whether token is a syntactically valid process start
// token. Tokens are non-empty ASCII decimal integers bounded in length.
func ValidStartToken(token string) bool {
	if token == "" || len(token) > maxStartTokenLen {
		return false
	}
	for i := 0; i < len(token); i++ {
		if token[i] < '0' || token[i] > '9' {
			return false
		}
	}
	return true
}
