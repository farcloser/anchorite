//go:build unix

// What a run holds in memory, which only a system that accounts for it says.

package main_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
)

// unsaid is what a system that does not say what a live process holds gives
// for it.
const unsaid = -1

// A base is read one file at a time, and of what it writes only the targets
// are kept: a run holds less than its base weighs.
func TestABaseIsNotHeldWhole(t *testing.T) {
	t.Parallel()

	const (
		files  = 128
		weight = 1 << 20
	)

	// A run asks once its base is read: what it holds is taken then, where
	// the system says it of a live process.
	var (
		once   sync.Once
		pid    = make(chan int, 1)
		asking = make(chan int64, 1)
	)

	host := serve(t, func(nth int, w http.ResponseWriter, r *http.Request) {
		once.Do(func() { asking <- holds(t, <-pid) })

		byPath(nth, w, r)
	})
	dir := linking(t, quick)

	if err := os.Mkdir(filepath.Join(dir, "large"), 0o750); err != nil {
		t.Fatal(err)
	}

	for number := range files {
		paragraph := fmt.Sprintf(
			"Paragraph of file %d, which writes [a link](%s/403) and goes on.\n\n",
			number,
			host.URL,
		)
		content := strings.Repeat(paragraph, weight/len(paragraph)+1)

		if err := os.WriteFile(
			filepath.Join(dir, "large", fmt.Sprintf("%d.md", number)),
			[]byte(content),
			0o600,
		); err != nil {
			t.Fatal(err)
		}
	}

	base := committed(t, dir)

	// The checkout no longer has them: the base alone weighs.
	if err := os.RemoveAll(filepath.Join(dir, "large")); err != nil {
		t.Fatal(err)
	}

	writing(t, dir, "README.md", host.URL+"/403")

	run := start(t, dir, nil, "-base", base)
	pid <- run.command.Process.Pid

	code, report, stderr := run.ended(t)

	same(t, report, "README.md:1: "+host.URL+"/403: refused: 403 Forbidden\n"+
		"    let through: "+base+" has this link already\n\n"+
		"1 link in 1 file, 1 distinct: 0 alive, 0 dead, 1 refused, 0 unanswered, 0 excluded, 0 not asked\n"+
		"0 held, 1 let through\n")

	if code != 0 || stderr != "" {
		t.Fatalf("status %d, standard error %q", code, stderr)
	}

	held := <-asking
	if held == unsaid {
		usage, accounted := run.command.ProcessState.SysUsage().(*syscall.Rusage)
		if !accounted {
			t.Skip("the system does not say what the run used")
		}

		// The most the run held, to its end: in bytes on macOS, in
		// kilobytes elsewhere.
		held = usage.Maxrss
		if runtime.GOOS != "darwin" {
			held *= 1024
		}
	}

	if held >= files*weight {
		t.Fatalf("the run held %d MiB, and its base weighs %d MiB", held>>20, files*weight>>20)
	}
}
