// SPDX-License-Identifier: Apache-2.0

package sectors

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMarksRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "m")
	t1, t2 := time.Unix(10, 5), time.Unix(20, 0)
	if err := AppendMark(p, "build", t1); err != nil {
		t.Fatal(err)
	}
	if err := AppendMark(p, strings.Repeat("x", 100), t2); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(p)
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
	got := ReadMarks(p)
	if len(got) != 2 || got[0].Name != "build" || !got[0].Time.Equal(t1) || len(got[1].Name) != 64 {
		t.Fatalf("got %+v", got)
	}
}

func TestMarksBadLines(t *testing.T) {
	p := filepath.Join(t.TempDir(), "m")
	os.WriteFile(p, []byte("junk\nabc name\n5000000000\n7000000000 ok\n"), 0o600)
	got := ReadMarks(p)
	if len(got) != 1 || got[0].Name != "ok" {
		t.Fatalf("got %+v", got)
	}
	if ReadMarks(filepath.Join(t.TempDir(), "none")) != nil {
		t.Fatal("want nil")
	}
}

func TestPhases(t *testing.T) {
	s, e := time.Unix(0, 0), time.Unix(10, 0)
	got := Phases(s, e, []Mark{{time.Unix(2, 0), "build"}, {time.Unix(6, 0), "test"}, {time.Unix(99, 0), "late"}})
	want := []Phase{{"start", s, time.Unix(2, 0)}, {"build", time.Unix(2, 0), time.Unix(6, 0)}, {"test", time.Unix(6, 0), e}}
	if len(got) != 3 {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i].Name != want[i].Name || !got[i].Start.Equal(want[i].Start) || !got[i].End.Equal(want[i].End) {
			t.Fatalf("phase %d: %+v", i, got[i])
		}
	}
}

func TestPhasesNoMarks(t *testing.T) {
	if Phases(time.Unix(0, 0), time.Unix(1, 0), nil) != nil {
		t.Fatal("want nil")
	}
}

func TestMarksCapped(t *testing.T) {
	p := filepath.Join(t.TempDir(), "m")
	var sb strings.Builder
	for i := 0; i < MaxMarks+50; i++ {
		sb.WriteString("1000000000 m\n")
	}
	os.WriteFile(p, []byte(sb.String()), 0o600)
	got, capped := ReadMarksCapped(p)
	if len(got) != MaxMarks || !capped {
		t.Fatalf("got %d capped %v", len(got), capped)
	}
	big := strings.Repeat("1000000000 x\n", MaxMarkFile/13+100)
	os.WriteFile(p, []byte(big), 0o600)
	if _, capped := ReadMarksCapped(p); !capped {
		t.Fatal("big file not capped")
	}
	os.WriteFile(p, []byte("1000000000 a\n"), 0o600)
	if _, capped := ReadMarksCapped(p); capped {
		t.Fatal("small file capped")
	}
}
