//go:build unix

// A git that is not the machine's own: a shell script before it on the PATH,
// where a file may be a command.

package main_test

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// before returns what puts a script before the machine's git in a run's
// environment. The script names the machine's git as $GIT.
func before(t *testing.T, script string) []string {
	t.Helper()

	actual, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}

	bin := t.TempDir()

	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\n"+script), 0o700); err != nil {
		t.Fatal(err)
	}

	return []string{"GIT=" + actual, "PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH")}
}

// git behind a launcher, as Git for Windows has it: a command that starts
// git and waits for it. Stopping the launcher does not stop what it started,
// which still writes to the run and holds its standard error: a run that
// reads no more of the base is not left waiting for it.
func TestAGitBehindALauncherIsNotWaitedFor(t *testing.T) {
	t.Parallel()

	// With no job control a shell gives a command it does not wait for no
	// standard input, and dash does so before it reads `<&0`: the input is
	// kept under another number.
	withoutAFileOfTheBase(t, before(t, "exec 3<&0\n\"$GIT\" \"$@\" <&3 &\nwait $!\n"))
}

// A git that no signal ends when what it writes to is closed, as on Windows,
// says that it could not write. That is said of the run's own stop, and is
// no part of why the base could not be read.
func TestWhatAStoppedGitSaysIsNotTheReason(t *testing.T) {
	t.Parallel()

	// git on Unix is ended by the signal and says nothing: the launcher
	// says it in its place.
	withoutAFileOfTheBase(t, before(t, "exec 3<&0\n"+
		"(\n\"$GIT\" \"$@\" <&3\nstatus=$?\n"+
		"[ \"$status\" -eq 0 ] || echo 'fatal: unable to stream an object to stdout' >&2\n"+
		"exit \"$status\"\n) &\nwait $!\n"))
}

// A git that answers for no object and then neither writes nor ends is
// stopped: closing what it writes to ends nothing.
func TestAGitThatGoesSilentIsStopped(t *testing.T) {
	t.Parallel()

	host := serve(t, byPath)
	dir := linking(t, quick, host.URL+"/403")
	base := committed(t, dir)

	silent := "case \" $* \" in\n" +
		"*\" cat-file --batch \"*) read -r object; echo \"$object missing\"; exec sleep 120 ;;\n" +
		"esac\nexec \"$GIT\" \"$@\"\n"

	code, report, stderr := endedInTime(t, start(t, dir, before(t, silent), "-base", base))

	same(t, report, "README.md:1: "+host.URL+"/403: refused: 403 Forbidden\n\n"+counted(1, 1, 0, 0, 1, 0))

	if code != 2 || !strings.HasPrefix(stderr, "anchorite: git cat-file: README.md: ") ||
		!strings.HasSuffix(stderr, " missing\": is no object: git failed\n") {
		t.Fatalf("status %d, standard error %q", code, stderr)
	}
}

// A git that ends before it has answered says why, and that is the reason.
func TestWhatAGitThatEndsSaysIsTheReason(t *testing.T) {
	t.Parallel()

	host := serve(t, byPath)
	dir := linking(t, quick, host.URL+"/403")
	base := committed(t, dir)

	ending := "case \" $* \" in\n" +
		"*\" cat-file --batch \"*) echo 'fatal: out of memory' >&2; exit 128 ;;\n" +
		"esac\nexec \"$GIT\" \"$@\"\n"

	code, report, stderr := endedInTime(t, start(t, dir, before(t, ending), "-base", base))

	same(t, report, "README.md:1: "+host.URL+"/403: refused: 403 Forbidden\n\n"+counted(1, 1, 0, 0, 1, 0))
	same(t, stderr,
		"anchorite: git cat-file: README.md: the line of an object: EOF: fatal: out of memory: git failed\n")

	if code != 2 {
		t.Fatalf("status %d", code)
	}
}

// A git that fails once it has answered for every file is said, with what it
// said, and its answers stand.
func TestAGitThatFailsAfterItAnsweredIsSaid(t *testing.T) {
	t.Parallel()

	host := serve(t, byPath)
	dir := linking(t, quick, host.URL+"/403")
	base := committed(t, dir)

	failing := "case \" $* \" in\n" +
		"*\" cat-file --batch \"*) \"$GIT\" \"$@\"; echo 'fatal: late' >&2; exit 1 ;;\n" +
		"esac\nexec \"$GIT\" \"$@\"\n"

	code, report, stderr := endedInTime(t, start(t, dir, before(t, failing), "-base", base))

	same(t, report, "README.md:1: "+host.URL+"/403: refused: 403 Forbidden\n"+
		"    let through: "+base+" has this link already\n\n"+
		"1 link in 1 file, 1 distinct: 0 alive, 0 dead, 1 refused, 0 unanswered, 0 excluded, 0 not asked\n"+
		"0 held, 1 let through\n")
	same(t, stderr, "anchorite: git cat-file: exit status 1: fatal: late: git failed\n")

	if code != 2 {
		t.Fatalf("status %d", code)
	}
}

// A git that fails on the name of a base, or is stopped there, is said as
// git failing: only a git that ends by itself and says nothing says that the
// name is none.
func TestAGitThatFailsOnTheBaseIsNotANameThatIsNone(t *testing.T) {
	t.Parallel()

	const fatal = "echo 'fatal: bad object HEAD' >&2; exit 128"

	for _, failing := range []struct{ when, how, said string }{
		{"--verify", fatal, "git rev-parse: exit status 128: fatal: bad object HEAD"},
		{"--verify", "echo 'error: bad object HEAD' >&2; exit 1", "git rev-parse: exit status 1: error: bad object HEAD"},
		{"--verify", "kill -KILL $$", "git rev-parse: signal: killed"},
		// The second time git is asked: for what a tag is of.
		{"^{}", fatal, "git rev-parse: exit status 128: fatal: bad object HEAD"},
		{"^{}", "kill -KILL $$", "git rev-parse: signal: killed"},
		// The third: for what the object is.
		{"cat-file -t", fatal + "\n", "git cat-file: exit status 128: fatal: bad object HEAD"},
		{"cat-file -t", "exit 1", "git cat-file: exit status 1"},
	} {
		host := serve(t, always(http.StatusForbidden))
		dir := linking(t, quick, host.URL+"/a")
		committed(t, dir)

		script := "case \" $* \" in\n*\"" + failing.when + " \"*) " + failing.how + " ;;\nesac\nexec \"$GIT\" \"$@\"\n"

		code, report, stderr := endedInTime(t, start(t, dir, before(t, script), "-base", "HEAD"))

		same(t, report, "README.md:1: "+host.URL+"/a: refused: 403 Forbidden\n\n"+counted(1, 1, 0, 0, 1, 0))
		same(t, stderr, "anchorite: -base "+failing.said+": git failed\n")

		if code != 2 {
			t.Fatalf("%+v: status %d", failing, code)
		}
	}
}
