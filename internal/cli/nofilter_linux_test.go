// SPDX-License-Identifier: Apache-2.0

//go:build linux

package cli

import (
	"errors"
	"syscall"
	"testing"
)

// checkNoFilter fails the test when the test process has the no-sync
// filter: without the filter, fsync(-1) gives EBADF.
func checkNoFilter(t *testing.T) {
	t.Helper()
	if err := syscall.Fsync(-1); !errors.Is(err, syscall.EBADF) {
		t.Fatalf("fsync(-1) = %v, want EBADF: the test process has a filter", err)
	}
}
