// SPDX-License-Identifier: Apache-2.0

package sectors

import (
	"testing"
	"time"
)

func mk(i int) Sample { return Sample{Time: time.Unix(int64(i), 0)} }

func TestSeriesDownsample(t *testing.T) {
	s := &Series{Max: 600, Stride: 1}
	for i := 0; i < 1500; i++ {
		s.Add(mk(i))
	}
	s.Close(mk(1499))
	got := s.Samples()
	if len(got) > 600 {
		t.Fatalf("kept %d", len(got))
	}
	if !got[0].Time.Equal(mk(0).Time) || !got[len(got)-1].Time.Equal(mk(1499).Time) {
		t.Fatalf("first or last lost: %v %v", got[0].Time, got[len(got)-1].Time)
	}
	for i := 1; i < len(got); i++ {
		if !got[i].Time.After(got[i-1].Time) {
			t.Fatalf("times do not increase at %d", i)
		}
	}
}

func TestSeriesSmall(t *testing.T) {
	s := &Series{Max: 600, Stride: 1}
	for i := 0; i < 10; i++ {
		s.Add(mk(i))
	}
	s.Close(mk(9))
	if len(s.Samples()) != 10 {
		t.Fatalf("kept %d", len(s.Samples()))
	}
}
