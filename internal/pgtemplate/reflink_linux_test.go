// SPDX-License-Identifier: Apache-2.0

//go:build linux

package pgtemplate

import (
	"errors"
	"testing"
)

func TestReflink(t *testing.T) {
	old := statfsType
	defer func() { statfsType = old }()
	for magic, want := range map[uint32]string{0x58465342: "yes", 0x9123683E: "yes", 0x2FC12FC1: "yes", 0xEF53: "no"} {
		statfsType = func(string) (uint32, error) { return magic, nil }
		if got := Reflink("/x"); got != want {
			t.Errorf("%#x: got %s", magic, got)
		}
	}
	statfsType = func(string) (uint32, error) { return 0, errors.New("x") }
	if got := Reflink("/x"); got != "unknown" {
		t.Errorf("error: got %s", got)
	}
}
