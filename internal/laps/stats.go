// SPDX-License-Identifier: Apache-2.0

package laps

import "math"

// Percentile returns the nearest-rank percentile p of the sorted values.
// For n values the index is ceil(p / 100 * n) - 1. It returns false for an empty list.
func Percentile(sorted []float64, p float64) (float64, bool) {
	n := len(sorted)
	if n == 0 {
		return 0, false
	}
	i := int(math.Ceil(p/100*float64(n))) - 1
	if i < 0 {
		i = 0
	}
	if i > n-1 {
		i = n - 1
	}
	return sorted[i], true
}

// median returns the median of sorted values. The list must not be empty.
func median(sorted []float64) float64 {
	n := len(sorted)
	if n%2 == 1 {
		return sorted[n/2]
	}
	return (sorted[n/2-1] + sorted[n/2]) / 2
}
