// SPDX-License-Identifier: Apache-2.0

package seccomp

import "errors"

// The results of Install. They exist on all systems, so that callers
// compile on all systems.
var (
	// ErrUnsupported means that the system cannot get the filter.
	ErrUnsupported = errors.New("the seccomp filter needs Linux")
	// ErrRefused means that the kernel did not install the filter.
	ErrRefused = errors.New("the kernel refused the filter")
	// ErrProbe means that the filter is installed but does not work.
	ErrProbe = errors.New("the filter is installed, but fsync(-1) does not return 0")
)
