//go:build unix && !linux

package main_test

import "testing"

// holds returns what a live process holds where the system says it, and
// here it does not: what it accounts to the process at its end is the
// measure.
func holds(*testing.T, int) int64 {
	return unsaid
}
