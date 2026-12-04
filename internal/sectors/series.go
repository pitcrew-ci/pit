// SPDX-License-Identifier: Apache-2.0

// A/B scaffold: a one-line change, as in a small pull request.
package sectors

// Series keeps at most Max samples. When it is full, it drops every second
// sample and doubles Stride.
type Series struct {
	Max    int
	Stride int // starts at 1

	kept  []Sample
	index int
}

// Add keeps x when its index is a multiple of Stride.
func (s *Series) Add(x Sample) {
	if s.Stride < 1 {
		s.Stride = 1
	}
	if s.index%s.Stride == 0 {
		s.kept = append(s.kept, x)
		if s.Max > 1 && len(s.kept) >= s.Max {
			var half []Sample
			for i := 0; i < len(s.kept); i += 2 {
				half = append(half, s.kept[i])
			}
			s.kept = half
			s.Stride *= 2
		}
	}
	s.index++
}

// Close keeps last, the final sample, when Add did not keep it.
func (s *Series) Close(last Sample) {
	if n := len(s.kept); n > 0 && s.kept[n-1].Time.Equal(last.Time) {
		return
	}
	s.kept = append(s.kept, last)
}

// Samples returns the kept samples.
func (s *Series) Samples() []Sample { return s.kept }
