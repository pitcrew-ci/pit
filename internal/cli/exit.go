// SPDX-License-Identifier: Apache-2.0

package cli

import "errors"

// ExitError carries an exit code to main.
type ExitError struct {
	Code int
	Err  error
}

func (e *ExitError) Error() string { return e.Err.Error() }
func (e *ExitError) Unwrap() error { return e.Err }

// ExitCode returns the process exit code for an error from Execute.
func ExitCode(err error) int {
	var ee *ExitError
	if errors.As(err, &ee) {
		return ee.Code
	}
	return 1
}

func usageErr(err error) error { return &ExitError{Code: 2, Err: err} }
