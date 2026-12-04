// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package cli

import "testing"

// checkNoFilter does nothing: only Linux has the filter.
func checkNoFilter(t *testing.T) {}
