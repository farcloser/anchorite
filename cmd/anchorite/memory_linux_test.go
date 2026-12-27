package main_test

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

// holds returns the most a live process has held, in bytes. What Linux
// accounts to a process at its end is no measure of it: a program starts
// with the most that the process which started it had held.
func holds(t *testing.T, pid int) int64 {
	t.Helper()

	status, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		t.Error(err)

		return 0
	}

	// The high-water mark of the address space, which is the program's own:
	// `VmHWM:     51234 kB`.
	for line := range strings.Lines(string(status)) {
		most, found := strings.CutPrefix(line, "VmHWM:")
		if !found {
			continue
		}

		kilobytes, err := strconv.ParseInt(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(most), "kB")), 10, 64)
		if err != nil {
			t.Error(err)
		}

		return kilobytes << 10
	}

	t.Errorf("no VmHWM in:\n%s", status)

	return 0
}
