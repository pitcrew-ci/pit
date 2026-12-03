// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bytes"
	"io"
	"testing"
)

func TestVersionCommand(t *testing.T) {
	cmd := NewRoot("1.2.3")
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"version"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	want := "pit 1.2.3\n"
	if out.String() != want {
		t.Fatalf("output = %q, want %q", out.String(), want)
	}
}

func TestUndercutUsageError(t *testing.T) {
	root := NewRoot("test")
	root.SetArgs([]string{"undercut", "--tmpfs", "/x"})
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	err := root.Execute()
	if err == nil || ExitCode(err) != 2 {
		t.Fatalf("err=%v code=%d", err, ExitCode(err))
	}
}
