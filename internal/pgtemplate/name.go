// SPDX-License-Identifier: Apache-2.0

// Package pgtemplate makes a migrated PostgreSQL template database and fast
// clones of it. For CI only.
package pgtemplate

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
)

// UsageError marks an error in the input of the user. The command exits with
// code 2 for it, and no SQL runs.
type UsageError struct{ Err error }

func (e *UsageError) Error() string { return e.Err.Error() }
func (e *UsageError) Unwrap() error { return e.Err }

func usagef(format string, a ...any) error { return &UsageError{Err: fmt.Errorf(format, a...)} }

var nameRE = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

// ValidName checks a database name. Only a safe name goes into SQL.
func ValidName(s string) error {
	if !nameRE.MatchString(s) {
		return usagef("invalid database name %q: use 1 to 63 characters from a-z, 0-9 and _, and do not start with a digit", s)
	}
	return nil
}

// CloneName returns <template>_<12 hex characters of SHA-256(key)>. When the
// result is longer than 63 characters, the template part is cut.
func CloneName(template, key string) string {
	sum := sha256.Sum256([]byte(key))
	suffix := "_" + hex.EncodeToString(sum[:])[:12]
	if len(template)+len(suffix) > 63 {
		template = template[:63-len(suffix)]
	}
	return template + suffix
}
