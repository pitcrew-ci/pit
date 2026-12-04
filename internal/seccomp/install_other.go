// SPDX-License-Identifier: Apache-2.0

//go:build !(linux && (amd64 || arm64))

package seccomp

// Install returns ErrUnsupported on this system.
func Install() (mode string, err error) {
	return "", ErrUnsupported
}
