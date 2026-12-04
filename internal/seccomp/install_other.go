// SPDX-License-Identifier: Apache-2.0

//go:build !(linux && (amd64 || arm64))

package seccomp

import "errors"

// ErrUnsupported means that the system cannot get the filter.
var ErrUnsupported = errors.New("the seccomp filter needs Linux")

// Install returns ErrUnsupported on this system.
func Install() (mode string, err error) {
	return "", ErrUnsupported
}
