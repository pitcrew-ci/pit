// SPDX-License-Identifier: Apache-2.0

//go:build !linux && !darwin

package pgtemplate

// Reflink returns unknown: pit does not check the file system on this system.
func Reflink(string) string { return "unknown" }
