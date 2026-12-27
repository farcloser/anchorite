// The contract of `anchorite check -base`, from docs/design.md:
//
//   - U2: a pull request answers only for the links it adds. A refused or an
//     unanswered link does not fail the run when the base commit already has
//     the same link; a dead link fails it either way.
//   - judge: whether the base has a link is decided by reading the base
//     commit with the stages that read the checkout, under the run's own
//     configuration, with nothing asked. A link the base has and the change
//     writes a second time is not an addition.
//   - tree: a commit's files are read from git, and nothing is checked out. A
//     symbolic link is a name, and is not read.
//   - The report: a second line under a link that is let through, which
//     names the base; `let through` as the outcome in JSON, and in the
//     counts.
//   - Exit status: a base that is no commit of the repository, or a base
//     outside a repository, ends the run with status 2, and what could be
//     checked is still reported, with no base.

package main_test

import (
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// committed commits everything the directory holds, and returns the short
// id of the commit.
func committed(t *testing.T, dir string) string {
	t.Helper()

	git(t, dir, "add", "--all")
	git(t, dir, "-c", "user.name=Someone", "-c", "user.email=someone@farcloser.world",
		"commit", "--quiet", "--message", "base")

	command := exec.CommandContext(t.Context(), "git", "rev-parse", "--short", "HEAD")
	command.Dir = dir
	command.Env = environment()

	out, err := command.Output()
	if err != nil {
		t.Fatal(err)
	}

	return strings.TrimSpace(string(out))
}

// writing writes a file of a tree with each link on a line of its own, as
// linking does.
func writing(t *testing.T, dir, name string, links ...string) {
	t.Helper()

	var content strings.Builder

	for _, link := range links {
		fmt.Fprintf(&content, "<%s>\n\n", link)
	}

	at := filepath.Join(dir, filepath.FromSlash(name))

	if err := os.MkdirAll(filepath.Dir(at), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(at, []byte(content.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

// U2: a refused or an unanswered link the base has is let through, one the
// change adds is held, and a dead link is held whatever the base.
func TestALinkTheBaseHasIsLetThrough(t *testing.T) {
	t.Parallel()

	host := serve(t, byPath)
	dir := linking(t, quick, host.URL+"/403", host.URL+"/503", host.URL+"/404")
	base := committed(t, dir)

	writing(t, dir, "README.md",
		host.URL+"/403", host.URL+"/503", host.URL+"/404", host.URL+"/401", host.URL+"/500")

	code, report := asked(t, dir, "-base", "HEAD")

	same(t, report, "README.md:1: "+host.URL+"/403: refused: 403 Forbidden\n"+
		"    let through: "+base+" has this link already\n"+
		"README.md:3: "+host.URL+"/503: unanswered: 503 at HH:MM:SS, 503 at HH:MM:SS\n"+
		"    let through: "+base+" has this link already\n"+
		"README.md:5: "+host.URL+"/404: dead: 404 Not Found\n"+
		"README.md:7: "+host.URL+"/401: refused: 401 Unauthorized\n"+
		"README.md:9: "+host.URL+"/500: unanswered: 500 at HH:MM:SS, 500 at HH:MM:SS\n\n"+
		"5 links in 1 file, 5 distinct: 0 alive, 1 dead, 2 refused, 2 unanswered, 0 excluded, 0 not asked\n"+
		"3 held, 2 let through\n")

	if code != 1 {
		t.Fatalf("status %d", code)
	}
}

// A run that lets through every link that is not alive holds nothing.
func TestARunThatLetsEverythingThroughHoldsNothing(t *testing.T) {
	t.Parallel()

	host := serve(t, byPath)
	dir := linking(t, quick, host.URL+"/403", host.URL+"/200")
	base := committed(t, dir)

	code, report := asked(t, dir, "-base", base)

	same(t, report, "README.md:1: "+host.URL+"/403: refused: 403 Forbidden\n"+
		"    let through: "+base+" has this link already\n\n"+
		"2 links in 1 file, 2 distinct: 1 alive, 0 dead, 1 refused, 0 unanswered, 0 excluded, 0 not asked\n"+
		"0 held, 1 let through\n")

	if code != 0 {
		t.Fatalf("status %d", code)
	}
}

// A link the base has and the change writes a second time, in another file
// or to a part of the page, is not an addition. The base is read from git:
// a file the change deleted is still the base's. U10: a program reads the
// outcome.
func TestALinkWrittenASecondTimeIsNotAnAddition(t *testing.T) {
	t.Parallel()

	host := serve(t, byPath)
	dir := linking(t, quick)
	writing(t, dir, "docs/old.md", host.URL+"/403")
	committed(t, dir)

	if err := os.Remove(filepath.Join(dir, "docs", "old.md")); err != nil {
		t.Fatal(err)
	}

	writing(t, dir, "README.md", host.URL+"/403#part", strings.ToUpper(host.URL)+"/403")
	writing(t, dir, "new.md", host.URL+"/403", host.URL+"/401")

	code, report, stderr := start(t, dir, nil, "-format", "json", "-base", "HEAD").ended(t)
	if code != 1 || stderr != "" {
		t.Fatalf("status %d, standard error %q", code, stderr)
	}

	for _, want := range []string{
		`"answer": "refused",` + "\n" + `      "detail": "403 Forbidden",` + "\n" + `      "outcome": "let through",`,
		`"answer": "refused",` + "\n" + `      "detail": "401 Unauthorized",` + "\n" + `      "outcome": "held",`,
		`"held": 1,` + "\n" + `    "let_through": 1`,
	} {
		if !strings.Contains(report, want) {
			t.Fatalf("no %s in:\n%s", want, report)
		}
	}
}

// The base is read under the run's own configuration: a file the run does
// not read is not read in the base either.
func TestTheBaseIsReadUnderTheRunsConfiguration(t *testing.T) {
	t.Parallel()

	host := serve(t, byPath)
	dir := linking(t, quick+"exclude_path = ['^vendored/']\n")
	writing(t, dir, "vendored/a.md", host.URL+"/403")
	base := committed(t, dir)

	writing(t, dir, "README.md", host.URL+"/403")

	code, report := asked(t, dir, "-base", base)

	same(t, report, "README.md:1: "+host.URL+"/403: refused: 403 Forbidden\n\n"+counted(1, 1, 0, 0, 1, 0))

	if code != 1 {
		t.Fatalf("status %d", code)
	}
}

// A link of the base that an exclusion takes is none of the base's: the one
// the change writes without it is an addition.
func TestALinkTheBaseHasExcludedIsNotTheBases(t *testing.T) {
	t.Parallel()

	host := serve(t, byPath)
	dir := linking(t, quick+"exclude = ['#skip$']\n", host.URL+"/403#skip")
	base := committed(t, dir)

	writing(t, dir, "README.md", host.URL+"/403#skip", host.URL+"/403")

	code, report := asked(t, dir, "-base", base)

	same(t, report, "README.md:3: "+host.URL+"/403: refused: 403 Forbidden\n\n"+
		"2 links in 1 file, 2 distinct: 0 alive, 0 dead, 1 refused, 0 unanswered, 1 excluded, 0 not asked\n"+
		"1 held, 0 let through\n")

	if code != 1 {
		t.Fatalf("status %d", code)
	}
}

// tree: in a commit a symbolic link's content is the path it points at, and
// it is not read.
func TestASymbolicLinkOfTheBaseIsNotRead(t *testing.T) {
	t.Parallel()

	host := serve(t, byPath)
	dir := linking(t, quick)

	// The path it points at reads as a link, were it read.
	if err := os.Symlink("<"+host.URL+"/403>", filepath.Join(dir, "link.md")); err != nil {
		t.Skipf("the host makes no such symbolic link: %v", err)
	}

	base := committed(t, dir)

	writing(t, dir, "README.md", host.URL+"/403")

	code, report := asked(t, dir, "-base", base)

	same(t, report, "README.md:1: "+host.URL+"/403: refused: 403 Forbidden\n\n"+counted(1, 1, 0, 0, 1, 0))

	if code != 1 {
		t.Fatalf("status %d", code)
	}
}

// tree: a file of the base that git no longer has is said, and the run is
// not complete. Nothing of the base comes after it: a link that only a later
// file of the base writes is held.
func TestAFileOfTheBaseThatGitDoesNotHave(t *testing.T) {
	t.Parallel()

	withoutAFileOfTheBase(t, nil)
}

// endedInTime is ended for a run that may wait on git for ever: it is ended
// then, and fails by what it prints.
func endedInTime(t *testing.T, run *started) (code int, report, stderr string) {
	t.Helper()

	late := time.AfterFunc(time.Minute, func() { _ = run.command.Process.Kill() })
	defer late.Stop()

	return run.ended(t)
}

// tree: of a file of the base that git has and cannot read, git says why
// before it answers, and that is given.
func TestAFileOfTheBaseThatGitCannotRead(t *testing.T) {
	t.Parallel()

	object, stderr := withAFileOfTheBase(t, nil, func(file string) error {
		if err := os.Chmod(file, 0o600); err != nil {
			return err
		}

		return os.Truncate(file, 0)
	})

	if !strings.HasPrefix(stderr,
		"anchorite: git cat-file: gone.md: \""+object+" missing\": is no object: error: object file ") ||
		!strings.HasSuffix(stderr, " is empty: git failed\n") {
		t.Fatalf("standard error %q", stderr)
	}
}

// withoutAFileOfTheBase runs a check whose base has lost a file, with more in
// the run's environment, and holds it to what such a run prints.
func withoutAFileOfTheBase(t *testing.T, env []string) {
	t.Helper()

	object, stderr := withAFileOfTheBase(t, env, os.Remove)

	same(t, stderr, "anchorite: git cat-file: gone.md: \""+object+" missing\": is no object: git failed\n")
}

// withAFileOfTheBase runs a check after undo was done to what git keeps of a
// file of its base, with more in the run's environment. It holds the run to
// its report and its status, and returns the file's object and what the run
// wrote on standard error.
func withAFileOfTheBase(t *testing.T, env []string, undo func(file string) error) (object, stderr string) {
	t.Helper()

	host := serve(t, byPath)
	dir := linking(t, quick, host.URL+"/403")
	writing(t, dir, "gone.md", host.URL+"/401")

	// More than git can write with nobody reading: it is not waited for.
	later := strings.Repeat("<"+host.URL+"/503>\n\n", 1<<15)
	if err := os.WriteFile(filepath.Join(dir, "later.md"), []byte(later), 0o600); err != nil {
		t.Fatal(err)
	}

	// And more names after it than a pipe takes: git, with answers nobody
	// reads, reads no more of what it is asked.
	if err := os.Mkdir(filepath.Join(dir, "more"), 0o700); err != nil {
		t.Fatal(err)
	}

	for number := range 1 << 13 {
		name := filepath.Join(dir, "more", strconv.Itoa(number)+".md")
		if err := os.WriteFile(name, []byte("More.\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	base := committed(t, dir)

	named := exec.CommandContext(t.Context(), "git", "rev-parse", "HEAD:gone.md")
	named.Dir = dir
	named.Env = environment()

	out, err := named.Output()
	if err != nil {
		t.Fatal(err)
	}

	object = strings.TrimSpace(string(out))

	if err := undo(filepath.Join(dir, ".git", "objects", object[:2], object[2:])); err != nil {
		t.Fatal(err)
	}

	for _, lost := range []string{"gone.md", "later.md", "more"} {
		if err := os.RemoveAll(filepath.Join(dir, lost)); err != nil {
			t.Fatal(err)
		}
	}

	writing(t, dir, "README.md", host.URL+"/403", host.URL+"/401", host.URL+"/503")

	code, report, stderr := endedInTime(t, start(t, dir, env, "-base", base))

	same(t, timeless(report), "README.md:1: "+host.URL+"/403: refused: 403 Forbidden\n"+
		"    let through: "+base+" has this link already\n"+
		"README.md:3: "+host.URL+"/401: refused: 401 Unauthorized\n"+
		"README.md:5: "+host.URL+"/503: unanswered: 503 at HH:MM:SS, 503 at HH:MM:SS\n\n"+
		"3 links in 1 file, 3 distinct: 0 alive, 0 dead, 2 refused, 1 unanswered, 0 excluded, 0 not asked\n"+
		"2 held, 1 let through\n")

	if code != 2 {
		t.Fatalf("status %d, standard error %q", code, stderr)
	}

	return object, stderr
}

// The base is the commit that was named, by any name git has for it, and
// not the one that is checked out.
func TestTheBaseIsTheCommitNamed(t *testing.T) {
	t.Parallel()

	host := serve(t, byPath)
	dir := linking(t, quick, host.URL+"/403")
	first := committed(t, dir)

	writing(t, dir, "README.md", host.URL+"/403", host.URL+"/401")

	second := committed(t, dir)

	for _, name := range []string{first, "HEAD~1", "HEAD^"} {
		code, report := asked(t, dir, "-base", name)

		same(t, report, "README.md:1: "+host.URL+"/403: refused: 403 Forbidden\n"+
			"    let through: "+first+" has this link already\n"+
			"README.md:3: "+host.URL+"/401: refused: 401 Unauthorized\n\n"+
			"2 links in 1 file, 2 distinct: 0 alive, 0 dead, 2 refused, 0 unanswered, 0 excluded, 0 not asked\n"+
			"1 held, 1 let through\n")

		if code != 1 {
			t.Fatalf("%s: status %d", name, code)
		}
	}

	// The last name is the youngest commit whose message holds the text.
	for _, name := range []string{"HEAD", ":/base"} {
		code, report := asked(t, dir, "-base", name)
		if code != 0 || strings.Count(report, "let through: "+second+" has this link already") != 2 {
			t.Fatalf("%s: status %d, report:\n%s", name, code, report)
		}
	}
}

// A run that is given a path reads the whole base: the link may come from
// any file of it.
func TestTheBaseIsReadWholeFromADirectoryOfTheTree(t *testing.T) {
	t.Parallel()

	host := serve(t, byPath)
	dir := linking(t, quick, host.URL+"/403")
	writing(t, dir, "docs/a.md", host.URL+"/200")
	base := committed(t, dir)

	writing(t, dir, "docs/a.md", host.URL+"/403")

	code, report, stderr := anchorite(t, filepath.Join(dir, "docs"),
		"check", "-config", "../anchorite.toml", "-base", base, "a.md")

	same(t, report, "docs/a.md:1: "+host.URL+"/403: refused: 403 Forbidden\n"+
		"    let through: "+base+" has this link already\n\n"+
		"1 link in 1 file, 1 distinct: 0 alive, 0 dead, 1 refused, 0 unanswered, 0 excluded, 0 not asked\n"+
		"0 held, 1 let through\n")

	if code != 0 || stderr != "" {
		t.Fatalf("status %d, standard error %q", code, stderr)
	}
}

// A short id is a commit's name where no other commit has it: a file whose
// id starts the same takes nothing from it.
func TestAShortIDThatAFileSharesIsTheCommits(t *testing.T) {
	t.Parallel()

	host := serve(t, byPath)
	dir := linking(t, quick, host.URL+"/403")
	base := committed(t, dir)

	named := exec.CommandContext(t.Context(), "git", "rev-parse", "HEAD")
	named.Dir = dir
	named.Env = environment()

	out, err := named.Output()
	if err != nil {
		t.Fatal(err)
	}

	// The shortest name git takes for an object.
	const shortest = 4

	whole := strings.TrimSpace(string(out))
	short := whole[:shortest]
	hash := sha1.New

	if len(whole) != sha1.Size*2 {
		hash = sha256.New
	}

	for number := 0; ; number++ {
		content := strconv.Itoa(number)

		object := hash()
		fmt.Fprintf(object, "blob %d\x00%s", len(content), content)

		if hex.EncodeToString(object.Sum(nil))[:shortest] != short {
			continue
		}

		if err := os.WriteFile(filepath.Join(dir, "shares.txt"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}

		break
	}

	// git holds the file from here on, with no commit of it.
	git(t, dir, "add", "shares.txt")

	code, report := asked(t, dir, "-base", short)

	same(t, report, "README.md:1: "+host.URL+"/403: refused: 403 Forbidden\n"+
		"    let through: "+base+" has this link already\n\n"+
		"1 link in 1 file, 1 distinct: 0 alive, 0 dead, 1 refused, 0 unanswered, 0 excluded, 0 not asked\n"+
		"0 held, 1 let through\n")

	if code != 0 {
		t.Fatalf("status %d", code)
	}
}

// A base that is no commit of the repository ends the run with status 2,
// and what could be checked is still reported, with no base.
func TestABaseThatIsNoCommit(t *testing.T) {
	t.Parallel()

	host := serve(t, always(http.StatusForbidden))
	dir := linking(t, quick, host.URL+"/a")
	committed(t, dir)

	// The last but one is past the end of what git has noted of HEAD: git
	// ends on it with another status than on the others, and says no more.
	// The last is an id the repository holds nothing of, as a shallow clone
	// holds nothing of the commits it left out.
	for _, base := range []string{
		"nothing", "HEAD:README.md", "HEAD^{tree}", "--all", "^HEAD", "HEAD@{99}", strings.Repeat("12", 20),
	} {
		code, report, stderr := start(t, dir, nil, "-base", base).ended(t)

		same(t, report, "README.md:1: "+host.URL+"/a: refused: 403 Forbidden\n\n"+counted(1, 1, 0, 0, 1, 0))
		same(t, stderr, "anchorite: -base "+base+": no such commit\n")

		if code != 2 {
			t.Fatalf("%s: status %d", base, code)
		}
	}
}

// A base that names a commit git has and cannot read is git failing, with
// what git says of it, and not a name that is none.
func TestABaseThatGitCannotRead(t *testing.T) {
	t.Parallel()

	host := serve(t, always(http.StatusForbidden))
	dir := linking(t, quick, host.URL+"/a")
	committed(t, dir)

	named := exec.CommandContext(t.Context(), "git", "rev-parse", "HEAD")
	named.Dir = dir
	named.Env = environment()

	out, err := named.Output()
	if err != nil {
		t.Fatal(err)
	}

	base := strings.TrimSpace(string(out))
	file := filepath.Join(dir, ".git", "objects", base[:2], base[2:])

	if err := os.Chmod(file, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.Truncate(file, 0); err != nil {
		t.Fatal(err)
	}

	code, report, stderr := start(t, dir, nil, "-base", base).ended(t)

	same(t, report, "README.md:1: "+host.URL+"/a: refused: 403 Forbidden\n\n"+counted(1, 1, 0, 0, 1, 0))

	if code != 2 || !strings.HasPrefix(stderr, "anchorite: -base git rev-parse: ") ||
		!strings.Contains(stderr, " is empty") || !strings.HasSuffix(stderr, ": git failed\n") {
		t.Fatalf("status %d, standard error %q", code, stderr)
	}
}

// Outside a repository -base is an error.
func TestABaseOutsideARepository(t *testing.T) {
	t.Parallel()

	host := serve(t, always(http.StatusForbidden))
	dir := directory(t, map[string]string{"README.md": "<" + host.URL + "/a>\n", "anchorite.toml": quick})

	code, report, stderr := start(t, dir, nil, "-base", "HEAD").ended(t)

	same(t, report, "README.md:1: "+host.URL+"/a: refused: 403 Forbidden\n\n"+counted(1, 1, 0, 0, 1, 0))

	if code != 2 || !strings.HasPrefix(stderr, "anchorite: -base ") ||
		!strings.HasSuffix(stderr, ": in no repository\n") {
		t.Fatalf("status %d, standard error %q", code, stderr)
	}
}

// -offline asks no host, so that no link is refused or unanswered and the
// base lets nothing through; a wrong base is an error all the same.
func TestOfflineWithABase(t *testing.T) {
	t.Parallel()

	dir := repository(t, map[string]string{"README.md": "<https://farcloser.world/>\n\n[gone](./gone.md)\n"})
	committed(t, dir)

	code, report, stderr := anchorite(t, dir, "check", "-offline", "-base", "HEAD")

	same(t, report, "README.md:3: ./gone.md: dead: no such file in the tree\n\n"+
		"2 links in 1 file, 2 distinct: 0 alive, 1 dead, 0 refused, 0 unanswered, 0 excluded, 0 not asked, 1 skipped\n"+
		"1 held, 0 let through\n")

	if code != 1 || stderr != "" {
		t.Fatalf("status %d, standard error %q", code, stderr)
	}

	code, again, stderr := anchorite(t, dir, "check", "-offline", "-base", "nothing")

	same(t, again, report)
	same(t, stderr, "anchorite: -base nothing: no such commit\n")

	if code != 2 {
		t.Fatalf("status %d", code)
	}
}
