// The contract of the command, from docs/design.md, as far as it is built:
// `anchorite check -offline`, `anchorite list` and `anchorite version`.
//
//   - U5: a link into the tree points at a file the tree has, by git's names
//     and with no network. A dead link is held, and the status is 1.
//   - check's report: one line for each place a dead link is written, with
//     the link as written and why; a note for each exclusion that matches no
//     link; two lines that count. Alive, excluded, not asked and skipped links
//     have no line. A link to a host is skipped.
//   - Commands: `list` reports what a check would ask and asks nothing. A path
//     is a file or a directory of the tree; with none, the whole tree is read.
//     `-config` is given several times and the files are merged in order;
//     `-format` is text or json. Reports go to standard output, and what
//     anchorite has to say about itself to standard error.
//   - Exit status: 0 when the run was complete and holds no link, 1 when it
//     holds one, 2 when it was not complete: a wrong flag, a configuration
//     that does not parse, a file that could not be read. What could be read
//     is still reported.
//   - tree: the checkout is the files git tracks and the untracked ones it
//     does not ignore; outside a repository the directory is walked as it is,
//     hidden files included. A file is read when its name ends in .md,
//     .markdown, .html or .htm, and no exclude_path pattern is found in its
//     path from the tree's root.
//   - resolve: a link is a web target, a tree target, not asked, or dead at
//     this stage. An exclude pattern is searched for in the link once
//     resolved, its query and fragment included; one that excluded nothing is
//     named in the report.
//   - Configuration: TOML; lists are joined, tables are merged, the later file
//     wins for a single value, and an unknown key is an error.
//   - list's report: one line for each place a link is written, with what the
//     link resolves to there, sorted by file and line; a note for each
//     exclusion that matches no link; a line that counts. Equal links are one
//     distinct link.
//
// The walk of what a document's links are and of what each resolves to is in
// bounded_test.go.

package main_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// built is the command, built once from this package.
//
//nolint:gochecknoglobals // Set by TestMain before any test runs, and only read after.
var built string

func TestMain(m *testing.M) {
	os.Exit(suite(m))
}

func suite(m *testing.M) int {
	dir, err := os.MkdirTemp("", "anchorite")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)

		return 1
	}

	// A directory left behind is the system's to clear.
	defer func() { _ = os.RemoveAll(dir) }()

	built = filepath.Join(dir, "anchorite")
	if runtime.GOOS == "windows" {
		built += ".exe"
	}

	build := exec.CommandContext(context.Background(), "go", "build", "-o", built, ".")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "building the command: %v\n%s", err, out)

		return 1
	}

	return m.Run()
}

// environment keeps the machine's git configuration out of a test: an ignore
// file of the user's would take files out of a tree.
func environment() []string {
	return append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
}

// directory makes a directory that holds the files, each named by its path.
func directory(t *testing.T, files map[string]string) string {
	t.Helper()

	dir := t.TempDir()

	for name, content := range files {
		at := filepath.Join(dir, filepath.FromSlash(name))

		if err := os.MkdirAll(filepath.Dir(at), 0o750); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(at, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	return dir
}

// repository makes a directory that holds the files and is a git repository,
// none of them committed.
func repository(t *testing.T, files map[string]string) string {
	t.Helper()

	dir := directory(t, files)
	git(t, dir, "init", "--quiet")

	return dir
}

func git(t *testing.T, dir string, arguments ...string) {
	t.Helper()

	command := exec.CommandContext(t.Context(), "git", arguments...)
	command.Dir = dir
	command.Env = environment()

	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(arguments, " "), err, out)
	}
}

// anchorite runs the command in a directory.
func anchorite(t *testing.T, dir string, arguments ...string) (status int, stdout, stderr string) {
	t.Helper()

	var out, said strings.Builder

	command := exec.CommandContext(t.Context(), built, arguments...)
	command.Dir = dir
	command.Env = environment()
	command.Stdout = &out
	command.Stderr = &said

	err := command.Run()

	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatalf("anchorite %s: %v", strings.Join(arguments, " "), err)
	}

	return command.ProcessState.ExitCode(), out.String(), said.String()
}

// listed runs `anchorite list` and returns its report, which it must give
// with status 0 and nothing on standard error.
func listed(t *testing.T, dir string, arguments ...string) string {
	t.Helper()

	status, stdout, stderr := anchorite(t, dir, append([]string{"list"}, arguments...)...)
	if status != 0 || stderr != "" {
		t.Fatalf("status %d, standard error %q, report:\n%s", status, stderr, stdout)
	}

	return stdout
}

func same(t *testing.T, got, want string) {
	t.Helper()

	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

const readme = `# Project

See [the guide](docs/guide.md#install), [the same guide](./docs/guide.md),
the [site](HTTPS://Go.Farcloser.World/anchorite#top) and
[again](https://go.farcloser.world/anchorite).
Write to <mailto:someone@farcloser.world>, read [above](#project),
the [wiki](https://wiki.farcloser.world/setup) and [nothing](../outside.md).
`

const page = `<a href="/README.md">home</a>
<a href="https://example.com/">example</a>
`

const exclusions = `exclude = [
  # Behind the organization's single sign-on.
  '^https://wiki\.farcloser\.world/',
  '^https://gone\.farcloser\.world/',
]
`

func project(t *testing.T) string {
	t.Helper()

	return repository(t, map[string]string{
		"README.md":        readme,
		"docs/page.html":   page,
		".lint-links.toml": exclusions,
	})
}

// U4: every link with its file and line, what it resolves to, and whether it
// would be asked, is excluded (by which pattern, from which file) or is not
// asked.
func TestListSaysWhatEveryLinkResolvesTo(t *testing.T) {
	t.Parallel()

	same(t, listed(t, project(t), "-config", ".lint-links.toml"), `README.md:3: docs/guide.md#install: tree
README.md:3: docs/guide.md: tree
README.md:4: https://go.farcloser.world/anchorite#top: web
README.md:5: https://go.farcloser.world/anchorite: web
README.md:6: mailto:someone@farcloser.world: not asked: the scheme mailto
README.md:6: #project: not asked: a fragment of the same document
README.md:7: https://wiki.farcloser.world/setup: excluded: '^https://wiki\.farcloser\.world/' (.lint-links.toml)
README.md:7: ../outside.md: dead: leaves the tree
docs/page.html:1: README.md: tree
docs/page.html:2: https://example.com/: not asked: a name reserved for examples
note: exclude '^https://gone\.farcloser\.world/' matches no link (.lint-links.toml)

10 links in 2 files, 8 distinct: 1 web, 2 tree, 1 excluded, 3 not asked, 1 dead
`)
}

// U10: the same report for a program, with the places of each distinct link.
func TestListForAProgram(t *testing.T) {
	t.Parallel()

	dir := repository(t, map[string]string{
		"README.md": "[a](HTTPS://Go.Farcloser.World/a#top) [b](https://go.farcloser.world/a)\n" +
			"[c](docs/c.md?a=1&b=<2>) [d](https://wiki.farcloser.world/d) [e](#e) [f](../f.md)\n",
		"links.toml": "exclude = ['wiki', 'gone']\n",
	})

	same(t, listed(t, dir, "-config", "links.toml", "-format", "json"), `{
  "schema": 1,
  "links": [
    {
      "link": "https://go.farcloser.world/a",
      "kind": "web",
      "places": [
        {
          "file": "README.md",
          "line": 1,
          "written": "HTTPS://Go.Farcloser.World/a#top"
        },
        {
          "file": "README.md",
          "line": 1,
          "written": "https://go.farcloser.world/a"
        }
      ]
    },
    {
      "link": "docs/c.md",
      "kind": "tree",
      "places": [
        {
          "file": "README.md",
          "line": 2,
          "written": "docs/c.md?a=1&b=<2>"
        }
      ]
    },
    {
      "link": "https://wiki.farcloser.world/d",
      "kind": "excluded",
      "pattern": "wiki",
      "config": "links.toml",
      "places": [
        {
          "file": "README.md",
          "line": 2,
          "written": "https://wiki.farcloser.world/d"
        }
      ]
    },
    {
      "link": "#e",
      "kind": "not asked",
      "detail": "a fragment of the same document",
      "places": [
        {
          "file": "README.md",
          "line": 2,
          "written": "#e"
        }
      ]
    },
    {
      "link": "../f.md",
      "kind": "dead",
      "detail": "leaves the tree",
      "places": [
        {
          "file": "README.md",
          "line": 2,
          "written": "../f.md"
        }
      ]
    }
  ],
  "notes": [
    {
      "exclude": "gone",
      "config": "links.toml"
    }
  ],
  "count": {
    "written": 6,
    "files": 1,
    "distinct": 5,
    "web": 1,
    "tree": 1,
    "excluded": 1,
    "not_asked": 1,
    "dead": 1
  }
}
`)
}

// tree: the files git tracks and the untracked ones it does not ignore. A file
// the disk no longer has is not in the checkout, whatever the index says, and
// neither is one under what is now a file.
func TestTheCheckoutIsWhatGitTracksAndWhatItDoesNotIgnore(t *testing.T) {
	t.Parallel()

	dir := repository(t, map[string]string{
		".gitignore":      "ignored/\n*.ignored.md\n",
		"tracked.md":      "[a](tracked)\n",
		"deleted.md":      "[a](deleted)\n",
		"under/file.md":   "[a](under)\n",
		"untracked.md":    "[a](untracked)\n",
		"ignored/file.md": "[a](ignored-directory)\n",
		"an.ignored.md":   "[a](ignored-name)\n",
		".hidden/file.md": "[a](hidden)\n",
	})

	git(t, dir, "add", "tracked.md", "deleted.md", "under")

	if err := os.Remove(filepath.Join(dir, "deleted.md")); err != nil {
		t.Fatal(err)
	}

	if err := os.RemoveAll(filepath.Join(dir, "under")); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "under"), []byte("a file\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	same(t, listed(t, dir), `.hidden/file.md:1: .hidden/hidden: tree
tracked.md:1: tracked: tree
untracked.md:1: untracked: tree

3 links in 3 files, 3 distinct: 0 web, 3 tree, 0 excluded, 0 not asked, 0 dead
`)
}

// tree: a file a sparse checkout leaves out is git's and is not in the
// checkout: it is not read, and the run is complete.
func TestAFileASparseCheckoutLeavesOutIsNotRead(t *testing.T) {
	t.Parallel()

	dir := repository(t, map[string]string{
		"kept/a.md":    "[a](../left/b.md)\n",
		"left/b.md":    "[a](left)\n",
		"untracked.md": "[a](untracked)\n",
	})

	git(t, dir, "add", "kept", "left")
	git(t, dir, "sparse-checkout", "set", "--no-cone", "/*", "!/left/")

	if _, err := os.Lstat(filepath.Join(dir, "left", "b.md")); err == nil {
		t.Fatal("git left the file in the checkout")
	}

	same(t, listed(t, dir), `kept/a.md:1: left/b.md: tree
untracked.md:1: untracked: tree

2 links in 2 files, 2 distinct: 0 web, 2 tree, 0 excluded, 0 not asked, 0 dead
`)
}

// tree: a file git is told to skip is in the checkout when the disk has it,
// and a sparse checkout is not the only way to be skipped.
func TestAFileGitIsToldToSkipIsReadWhenTheDiskHasIt(t *testing.T) {
	t.Parallel()

	dir := repository(t, map[string]string{
		"a.md":        "[a](sub/b.md)\n",
		"sub/b.md":    "[a](here)\n",
		"sub/gone.md": "[a](gone)\n",
	})

	git(t, dir, "add", "a.md", "sub")
	git(t, dir, "update-index", "--skip-worktree", "sub/b.md", "sub/gone.md")

	if err := os.Remove(filepath.Join(dir, "sub", "gone.md")); err != nil {
		t.Fatal(err)
	}

	same(t, listed(t, dir), `a.md:1: sub/b.md: tree
sub/b.md:1: sub/here: tree

2 links in 2 files, 2 distinct: 0 web, 2 tree, 0 excluded, 0 not asked, 0 dead
`)
}

// tree: in a repository, a file git tracks under a directory that cannot be
// opened is said, and the rest is reported.
func TestATrackedFileThatCannotBeLookedAtIsSaidAndTheRestIsReported(t *testing.T) {
	t.Parallel()

	dir := repository(t, map[string]string{
		"closed/inside.md": "[a](inside)\n",
		"open/guide.md":    "[a](guide)\n",
	})

	git(t, dir, "add", "closed", "open")

	closed := filepath.Join(dir, "closed")
	if err := os.Chmod(closed, 0); err != nil {
		t.Fatal(err)
	}

	// The directory is the test's to remove.
	t.Cleanup(func() { _ = os.Chmod(closed, 0o700) })

	if _, err := os.ReadDir(closed); err == nil {
		t.Skip("the host opens a directory whatever its mode")
	}

	status, stdout, stderr := anchorite(t, dir, "list")

	same(t, stdout, `open/guide.md:1: open/guide: tree

1 link in 1 file, 1 distinct: 0 web, 1 tree, 0 excluded, 0 not asked, 0 dead
`)

	if status != 2 || !strings.HasPrefix(stderr, "anchorite: reading a file of the tree: ") ||
		!strings.Contains(stderr, "inside.md") || strings.Count(stderr, "\n") != 1 {
		t.Fatalf("status %d, standard error %q", status, stderr)
	}
}

// tree: a file that is a link to another has no content of its own, in a
// commit as on the disk, and is not read.
func TestASymbolicLinkIsNotRead(t *testing.T) {
	t.Parallel()

	dir := repository(t, map[string]string{"real.md": "[a](real)\n"})

	if err := os.Symlink("real.md", filepath.Join(dir, "link.md")); err != nil {
		t.Skipf("the host makes no symbolic link: %v", err)
	}

	same(t, listed(t, dir), `real.md:1: real: tree

1 link in 1 file, 1 distinct: 0 web, 1 tree, 0 excluded, 0 not asked, 0 dead
`)
}

// tree: a repository inside the tree is another tree, a worktree of this one
// as any other: git names it and lists none of its files.
func TestARepositoryInsideTheTreeIsNotRead(t *testing.T) {
	t.Parallel()

	dir := repository(t, map[string]string{
		"outer.md":       "[a](inner)\n",
		"inner/inner.md": "[a](inside)\n",
	})

	git(t, filepath.Join(dir, "inner"), "init", "--quiet")
	git(t, filepath.Join(dir, "inner"), "add", "inner.md")

	same(t, listed(t, dir), `outer.md:1: inner: tree

1 link in 1 file, 1 distinct: 0 web, 1 tree, 0 excluded, 0 not asked, 0 dead
`)
}

// tree: outside a repository the directory is walked as it is, hidden files
// included.
func TestADirectoryOutsideARepositoryIsReadAsItIs(t *testing.T) {
	t.Parallel()

	dir := directory(t, map[string]string{
		".gitignore":      "ignored.md\n",
		"ignored.md":      "[a](ignored)\n",
		".hidden/file.md": "[a](hidden)\n",
		"docs/guide.md":   "[a](/root.md)\n",
	})

	for above := dir; above != filepath.Dir(above); above = filepath.Dir(above) {
		if _, err := os.Lstat(filepath.Join(above, ".git")); err == nil {
			t.Skipf("the host's temporary directory is in a repository: %s", above)
		}
	}

	same(t, listed(t, dir), `.hidden/file.md:1: .hidden/hidden: tree
docs/guide.md:1: root.md: tree
ignored.md:1: ignored: tree

3 links in 3 files, 3 distinct: 0 web, 3 tree, 0 excluded, 0 not asked, 0 dead
`)
}

// tree: outside a repository, a directory that cannot be opened is said, the
// rest is read, and the run is not complete.
func TestADirectoryThatCannotBeOpenedIsSaidAndTheRestIsReported(t *testing.T) {
	t.Parallel()

	dir := directory(t, map[string]string{
		"closed/inside.md": "[a](inside)\n",
		"open/guide.md":    "[a](guide)\n",
		"z.md":             "[a](after)\n",
	})

	for above := dir; above != filepath.Dir(above); above = filepath.Dir(above) {
		if _, err := os.Lstat(filepath.Join(above, ".git")); err == nil {
			t.Skipf("the host's temporary directory is in a repository: %s", above)
		}
	}

	closed := filepath.Join(dir, "closed")
	if err := os.Chmod(closed, 0); err != nil {
		t.Fatal(err)
	}

	// The directory is the test's to remove.
	t.Cleanup(func() { _ = os.Chmod(closed, 0o700) })

	if _, err := os.ReadDir(closed); err == nil {
		t.Skip("the host opens a directory whatever its mode")
	}

	status, stdout, stderr := anchorite(t, dir, "list")

	same(t, stdout, `open/guide.md:1: open/guide: tree
z.md:1: after: tree

2 links in 2 files, 2 distinct: 0 web, 2 tree, 0 excluded, 0 not asked, 0 dead
`)

	if status != 2 || !strings.HasPrefix(stderr, "anchorite: reading a directory of the tree: ") ||
		!strings.Contains(stderr, "closed") || strings.Count(stderr, "\n") != 1 {
		t.Fatalf("status %d, standard error %q", status, stderr)
	}
}

// tree: a file is read when its name ends in .md, .markdown, .html or .htm,
// in any case.
func TestOnlyMarkdownAndHTMLAreRead(t *testing.T) {
	t.Parallel()

	dir := repository(t, map[string]string{
		"a.md":       "[a](md)\n",
		"b.markdown": "[a](markdown)\n",
		"c.html":     `<a href="html">a</a>` + "\n",
		"d.htm":      `<a href="htm">a</a>` + "\n",
		"E.MD":       "[a](upper)\n",
		"f.txt":      "[a](txt) https://txt.farcloser.world/\n",
		"LICENSE":    "https://license.farcloser.world/\n",
		"g.md.orig":  "[a](orig)\n",
		"md":         "[a](no-extension)\n",
		"h.go":       "// https://go.farcloser.world/\n",
	})

	same(t, listed(t, dir), `E.MD:1: upper: tree
a.md:1: md: tree
b.markdown:1: markdown: tree
c.html:1: html: tree
d.htm:1: htm: tree

5 links in 5 files, 5 distinct: 0 web, 5 tree, 0 excluded, 0 not asked, 0 dead
`)
}

// Configuration: exclude_path is searched for in the file's path from the
// tree's root, and the file is never read.
func TestAnExcludedPathIsNotRead(t *testing.T) {
	t.Parallel()

	dir := repository(t, map[string]string{
		"docs/guide.md":           "[a](guide)\n",
		"docs/third_party/lib.md": "[a](third-party)\n",
		"third_party.md":          "[a](a-name-not-a-directory)\n",
		"vendor/x.md":             "[a](vendor)\n",
		"links.toml":              "exclude_path = ['third_party/', '^vendor/']\n",
	})

	same(t, listed(t, dir, "-config", "links.toml"), `docs/guide.md:1: docs/guide: tree
third_party.md:1: a-name-not-a-directory: tree

2 links in 2 files, 2 distinct: 0 web, 2 tree, 0 excluded, 0 not asked, 0 dead
`)

	// The path is the tree's, wherever the run starts.
	same(t, listed(t, filepath.Join(dir, "docs"), "-config", "../links.toml"), `docs/guide.md:1: docs/guide: tree
third_party.md:1: a-name-not-a-directory: tree

2 links in 2 files, 2 distinct: 0 web, 2 tree, 0 excluded, 0 not asked, 0 dead
`)
}

// resolve: an exclusion is searched for in the link as resolved, with its
// query and its fragment (F18), and the first pattern that matches is the one
// named.
func TestAnExclusionIsSearchedForInTheResolvedLink(t *testing.T) {
	t.Parallel()

	dir := repository(t, map[string]string{
		"docs/a.md": strings.Join([]string{
			"[a](https://go.farcloser.world/page)",
			"[a](https://go.farcloser.world/page#part)",
			"[a](https://go.farcloser.world/page?x=1)",
			"[a](HTTPS://GO.farcloser.world:443/other)",
			"[a](//go.farcloser.world/third)",
			"[a](../README.md#usage)",
			"[a](sibling.md)",
			"[a](mailto:someone@farcloser.world)",
			"[a](https://example.com/excluded)",
			"",
		}, "\n"),
		"links.toml": `exclude = [
  'page$',
  '^https://go\.farcloser\.world/(other|third)$',
  '^https://go\.farcloser\.world/',
  '^README\.md#usage$',
  '^mailto:',
  'example\.com/excluded',
]
`,
	})

	same(
		t,
		listed(t, dir, "-config", "links.toml"),
		`docs/a.md:1: https://go.farcloser.world/page: excluded: 'page$' (links.toml)
docs/a.md:2: https://go.farcloser.world/page#part: excluded: '^https://go\.farcloser\.world/' (links.toml)
docs/a.md:3: https://go.farcloser.world/page?x=1: excluded: '^https://go\.farcloser\.world/' (links.toml)
docs/a.md:4: https://go.farcloser.world/other: excluded: '^https://go\.farcloser\.world/(other|third)$' (links.toml)
docs/a.md:5: https://go.farcloser.world/third: excluded: '^https://go\.farcloser\.world/(other|third)$' (links.toml)
docs/a.md:6: README.md#usage: excluded: '^README\.md#usage$' (links.toml)
docs/a.md:7: docs/sibling.md: tree
docs/a.md:8: mailto:someone@farcloser.world: excluded: '^mailto:' (links.toml)
docs/a.md:9: https://example.com/excluded: excluded: 'example\.com/excluded' (links.toml)

9 links in 1 file, 9 distinct: 0 web, 1 tree, 8 excluded, 0 not asked, 0 dead
`,
	)
}

// resolve: equal targets are asked once, and an exclusion is searched for in
// the link with its fragment: of two links that are one target, one may be
// excluded and the other asked, and they are two lines of the count.
func TestAnExclusionPartsTwoLinksThatAreOneTarget(t *testing.T) {
	t.Parallel()

	dir := repository(t, map[string]string{
		"a.md":       "[a](https://go.farcloser.world/page) [a](https://go.farcloser.world/page#part)\n",
		"links.toml": "exclude = ['page$']\n",
	})

	same(
		t,
		listed(t, dir, "-config", "links.toml"),
		`a.md:1: https://go.farcloser.world/page: excluded: 'page$' (links.toml)
a.md:1: https://go.farcloser.world/page#part: web

2 links in 1 file, 2 distinct: 1 web, 0 tree, 1 excluded, 0 not asked, 0 dead
`,
	)
}

// Commands and Configuration: the files are merged in order, lists joined,
// and each pattern is named with the file it came from.
func TestConfigurationsAreMergedInOrder(t *testing.T) {
	t.Parallel()

	dir := repository(t, map[string]string{
		"a.md": "[a](https://one.farcloser.world/) [a](https://two.farcloser.world/) [a](https://both.farcloser.world/)\n" +
			"[a](kept.md)\n",
		"skipped/b.md": "[a](skipped)\n",
		"base.toml": `exclude = ['^https://one\.', '^https://both\.']
again = "30s"
timeout = "5s"

[host."www.gnu.org"]
interval = "2s"
`,
		"own.toml": `exclude = ['^https://two\.', '^https://both\.']
exclude_path = ['^skipped/']
again = "1m"

[host."www.gnu.org"]
parallel = 1

[host."127.0.0.1:8443"]
interval = "10ms"
`,
	})

	same(
		t,
		listed(t, dir, "-config", "base.toml", "-config", "own.toml"),
		`a.md:1: https://one.farcloser.world/: excluded: '^https://one\.' (base.toml)
a.md:1: https://two.farcloser.world/: excluded: '^https://two\.' (own.toml)
a.md:1: https://both.farcloser.world/: excluded: '^https://both\.' (base.toml)
a.md:2: kept.md: tree
note: exclude '^https://both\.' matches no link (own.toml)

4 links in 1 file, 4 distinct: 0 web, 1 tree, 3 excluded, 0 not asked, 0 dead
`,
	)
}

// U7: the day a pattern matches nothing any more, the run says so. A run on a
// part of the tree does not: the rest was not read.
func TestAnExclusionThatMatchesNothingIsNamedOnAWholeTree(t *testing.T) {
	t.Parallel()

	dir := repository(t, map[string]string{
		"a.md":       "[a](https://wiki.farcloser.world/a)\n",
		"b.md":       "[a](b)\n",
		"links.toml": "exclude = ['^https://wiki\\.', '^https://gone\\.']\n",
	})

	same(
		t,
		listed(t, dir, "-config", "links.toml"),
		`a.md:1: https://wiki.farcloser.world/a: excluded: '^https://wiki\.' (links.toml)
b.md:1: b: tree
note: exclude '^https://gone\.' matches no link (links.toml)

2 links in 2 files, 2 distinct: 0 web, 1 tree, 1 excluded, 0 not asked, 0 dead
`,
	)

	same(t, listed(t, dir, "-config", "links.toml", "b.md"), `b.md:1: b: tree

1 link in 1 file, 1 distinct: 0 web, 1 tree, 0 excluded, 0 not asked, 0 dead
`)
}

// Exit status 2: a configuration that does not parse, an unknown key, a value
// its key cannot take. Nothing is reported: nothing could be read under it.
func TestAConfigurationThatCannotBeUsedEndsTheRun(t *testing.T) {
	t.Parallel()

	for name, content := range map[string]string{
		"not TOML":               "exclude = [",
		"an unknown key":         "excludes = ['a']\n",
		"an unknown host key":    "[host.\"a.farcloser.world\"]\npace = \"2s\"\n",
		"a misspelt table":       "[hosts.\"a.farcloser.world\"]\ninterval = \"2s\"\n",
		"a string for a list":    "exclude = 'a'\n",
		"a bad pattern":          "exclude = ['(']\n",
		"a bad path pattern":     "exclude_path = ['[']\n",
		"a number for again":     "again = 60\n",
		"a bad duration":         "again = \"a minute\"\n",
		"a negative again":       "again = \"-1s\"\n",
		"no time for a request":  "timeout = \"0s\"\n",
		"a negative interval":    "[host.\"a.farcloser.world\"]\ninterval = \"-1s\"\n",
		"nothing at once":        "[host.\"a.farcloser.world\"]\nparallel = 0\n",
		"a host in upper case":   "[host.\"A.farcloser.world\"]\nparallel = 1\n",
		"a host with a scheme":   "[host.\"https://a.farcloser.world\"]\nparallel = 1\n",
		"a host with a path":     "[host.\"a.farcloser.world/x\"]\nparallel = 1\n",
		"a host with a bad port": "[host.\"a.farcloser.world:http\"]\nparallel = 1\n",
		"a host with port zero":  "[host.\"a.farcloser.world:0\"]\nparallel = 1\n",
		"a host with port 65536": "[host.\"a.farcloser.world:65536\"]\nparallel = 1\n",
		"a host with no port":    "[host.\"a.farcloser.world:\"]\nparallel = 1\n",
		"a host with no name":    "[host.\":8443\"]\nparallel = 1\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			dir := repository(t, map[string]string{"a.md": "[a](b)\n", "links.toml": content})

			status, stdout, stderr := anchorite(t, dir, "list", "-config", "links.toml")
			if status != 2 || stdout != "" || !strings.HasPrefix(stderr, "anchorite: links.toml: ") {
				t.Fatalf("status %d, report %q, standard error %q", status, stdout, stderr)
			}
		})
	}

	t.Run("a file that is not there", func(t *testing.T) {
		t.Parallel()

		status, stdout, stderr := anchorite(t, repository(t, nil), "list", "-config", "missing.toml")
		if status != 2 || stdout != "" || !strings.Contains(stderr, "missing.toml") {
			t.Fatalf("status %d, report %q, standard error %q", status, stdout, stderr)
		}
	})
}

// Configuration: every key of the design is one a file may hold, and a host
// is named alone or with its port.
func TestEveryKeyOfTheConfigurationIsRead(t *testing.T) {
	t.Parallel()

	dir := repository(t, map[string]string{
		"a.md": "[a](b)\n",
		"links.toml": `exclude = []
exclude_path = []
again = "0s"
timeout = "1ms"

[host."www.gnu.org"]
interval = "0s"
parallel = 1

[host."127.0.0.1:8443"]
interval = "1h2m3s"

[host."[::1]:65535"]
parallel = 16
`,
	})

	same(t, listed(t, dir, "-config", "links.toml"), `a.md:1: b: tree

1 link in 1 file, 1 distinct: 0 web, 1 tree, 0 excluded, 0 not asked, 0 dead
`)
}

// Commands: a path is a file or a directory of the tree, given from where the
// run starts; a link is still resolved from the tree's root.
func TestAPathChoosesWhatIsRead(t *testing.T) {
	t.Parallel()

	dir := repository(t, map[string]string{
		"README.md":         "[a](docs/guide.md)\n",
		"docs/guide.md":     "[a](/README.md) [a](sub/deep.md)\n",
		"docs/sub/deep.md":  "[a](../../README.md)\n",
		"docs-more/else.md": "[a](else)\n",
	})

	const (
		guide = "docs/guide.md:1: README.md: tree\ndocs/guide.md:1: docs/sub/deep.md: tree\n"
		deep  = "docs/sub/deep.md:1: README.md: tree\n"
		// Files are sorted by name, byte by byte, as git sorts them.
		whole = "README.md:1: docs/guide.md: tree\ndocs-more/else.md:1: docs-more/else: tree\n" + guide + deep +
			"\n5 links in 4 files, 4 distinct"
	)

	for _, run := range []struct {
		from  string
		paths []string
		want  string
	}{
		{".", []string{"docs/guide.md"}, guide + "\n2 links in 1 file, 2 distinct"},
		{".", []string{"docs"}, guide + deep + "\n3 links in 2 files, 2 distinct"},
		{".", []string{"docs/"}, guide + deep + "\n3 links in 2 files, 2 distinct"},
		{".", []string{"./docs/sub/../sub"}, deep + "\n1 link in 1 file, 1 distinct"},
		{".", []string{"docs/sub", "docs/guide.md"}, guide + deep + "\n3 links in 2 files, 2 distinct"},
		{"docs", []string{"guide.md"}, guide + "\n2 links in 1 file, 2 distinct"},
		{"docs", []string{"sub"}, deep + "\n1 link in 1 file, 1 distinct"},
		{"docs", []string{"."}, guide + deep + "\n3 links in 2 files, 2 distinct"},
		{"docs/sub", []string{"../guide.md"}, guide + "\n2 links in 1 file, 2 distinct"},
		{"docs/sub", []string{"../.."}, whole},
		{"docs/sub", nil, whole},
		{".", []string{filepath.Join("docs", "sub", "deep.md")}, deep + "\n1 link in 1 file, 1 distinct"},
	} {
		got := listed(t, filepath.Join(dir, filepath.FromSlash(run.from)), run.paths...)
		if !strings.HasPrefix(got, run.want+": ") {
			t.Errorf("from %s, paths %q, got:\n%s\nwant it to start with:\n%s", run.from, run.paths, got, run.want)
		}
	}

	// An absolute path names the same file.
	got := listed(t, dir, filepath.Join(dir, "docs", "guide.md"))
	if !strings.HasPrefix(got, guide) {
		t.Errorf("an absolute path, got:\n%s", got)
	}
}

// Exit status 2: a file that could not be read. What could be is reported.
func TestAPathThatNamesNothingIsSaidAndTheRestIsReported(t *testing.T) {
	t.Parallel()

	dir := repository(t, map[string]string{
		".gitignore":     "ignored.md\n",
		"a.md":           "[a](b)\n",
		"ignored.md":     "[a](ignored)\n",
		"docs/guide.md":  "[a](guide)\n",
		"docs-more/x.md": "[a](x)\n",
	})

	const report = "a.md:1: b: tree\n\n1 link in 1 file, 1 distinct: 0 web, 1 tree, 0 excluded, 0 not asked, 0 dead\n"

	for _, missing := range []string{"missing.md", "doc", "docs/guide", "a.md/", "ignored.md"} {
		status, stdout, stderr := anchorite(t, dir, "list", "a.md", missing)
		if status != 2 || stdout != report || stderr != "anchorite: "+missing+": no such file in the tree\n" {
			t.Errorf("%s: status %d, standard error %q, report:\n%s", missing, status, stderr, stdout)
		}
	}

	status, stdout, stderr := anchorite(t, dir, "list", "a.md", "..")
	if status != 2 || stdout != report || stderr != "anchorite: ..: outside the tree\n" {
		t.Errorf("status %d, standard error %q, report:\n%s", status, stderr, stdout)
	}
}

// Exit status 2: a wrong flag, and a command there is not. Nothing is
// reported, and the usage is on standard error.
func TestAWrongCommandOrFlagEndsTheRun(t *testing.T) {
	t.Parallel()

	dir := repository(t, map[string]string{"a.md": "[a](b)\n"})

	for _, arguments := range [][]string{
		{},
		{"lists"},
		{"check"},
		{"-format", "json", "list"},
		{"list", "-format", "yaml"},
		{"list", "-format"},
		{"list", "-config"},
		{"list", "-base", "HEAD"},
		{"list", "-unknown"},
		{"list", "-offline"},
		{"check", "-offline", "-format", "yaml"},
		{"check", "-offline", "-unknown"},
		{"version", "extra"},
	} {
		status, stdout, stderr := anchorite(t, dir, arguments...)
		if status != 2 || stdout != "" || !strings.Contains(stderr, "usage:\n  anchorite check ") {
			t.Errorf("%q: status %d, report %q, standard error %q", arguments, status, stdout, stderr)
		}
	}
}

// checked runs `anchorite check -offline` and returns its status and its
// report, which it must give with nothing on standard error.
func checked(t *testing.T, dir string, arguments ...string) (status int, report string) {
	t.Helper()

	status, stdout, stderr := anchorite(t, dir, append([]string{"check", "-offline"}, arguments...)...)
	if stderr != "" {
		t.Fatalf("status %d, standard error %q, report:\n%s", status, stderr, stdout)
	}

	return status, stdout
}

// U5, and the report: a line for each place a dead link is written, with the
// link as written. A link to a host is skipped, and nothing else has a line.
func TestCheckHoldsALinkTheTreeHasNoFileFor(t *testing.T) {
	t.Parallel()

	dir := repository(t, map[string]string{
		"README.md": "[guide](docs/guide.md#install) [docs](docs/) [root](/) [self](README.md?plain=1)\n" +
			"[gone](docs/gone.md) [again](./docs/gone.md#part)\n" +
			"[out](../outside.md) [web](https://go.farcloser.world/a) [mail](mailto:a@farcloser.world)\n" +
			"[wiki](docs/wiki.md) [top](#top)\n",
		"docs/guide.md": "[up](../README.md) [gone](gone.md) [root](/docs/guide.md) [no root](/guide.md)\n",
		"links.toml":    "exclude = ['wiki', 'never']\n",
	})

	status, report := checked(t, dir, "-config", "links.toml")

	same(t, report, `README.md:2: docs/gone.md: dead: no such file in the tree
README.md:2: ./docs/gone.md#part: dead: no such file in the tree
README.md:3: ../outside.md: dead: leaves the tree
docs/guide.md:1: gone.md: dead: no such file in the tree
docs/guide.md:1: /guide.md: dead: no such file in the tree
note: exclude 'never' matches no link (links.toml)

15 links in 2 files, 11 distinct: 4 alive, 3 dead, 0 refused, 0 unanswered, 1 excluded, 2 not asked, 1 skipped
3 held, 0 let through
`)

	if status != 1 {
		t.Fatalf("status %d", status)
	}
}

// U10: the same for a program, alive links included.
func TestCheckForAProgram(t *testing.T) {
	t.Parallel()

	dir := repository(t, map[string]string{
		"README.md": "[a](docs/a.md#one) [b](docs/a.md) [c](docs/Gone.md) [d](<docs/g&ne.md>)\n" +
			"[e](https://go.farcloser.world/e) [f](docs/a.md?wiki) [g](#g) [h](../h.md)\n",
		"docs/a.md":  "text\n",
		"links.toml": "exclude = ['wiki', 'never']\n",
	})

	status, stdout, stderr := anchorite(t, dir, "check", "-offline", "-format", "json", "-config", "links.toml")
	if status != 1 || stderr != "" {
		t.Fatalf("status %d, standard error %q", status, stderr)
	}

	same(t, stdout, `{
  "schema": 1,
  "links": [
    {
      "link": "docs/a.md",
      "places": [
        {
          "file": "README.md",
          "line": 1,
          "written": "docs/a.md#one"
        },
        {
          "file": "README.md",
          "line": 1,
          "written": "docs/a.md"
        }
      ],
      "answer": "alive"
    },
    {
      "link": "docs/Gone.md",
      "places": [
        {
          "file": "README.md",
          "line": 1,
          "written": "docs/Gone.md"
        }
      ],
      "answer": "dead",
      "detail": "no such file in the tree",
      "outcome": "held"
    },
    {
      "link": "docs/g&ne.md",
      "places": [
        {
          "file": "README.md",
          "line": 1,
          "written": "docs/g&ne.md"
        }
      ],
      "answer": "dead",
      "detail": "no such file in the tree",
      "outcome": "held"
    },
    {
      "link": "https://go.farcloser.world/e",
      "places": [
        {
          "file": "README.md",
          "line": 2,
          "written": "https://go.farcloser.world/e"
        }
      ],
      "unasked": "skipped"
    },
    {
      "link": "docs/a.md?wiki",
      "places": [
        {
          "file": "README.md",
          "line": 2,
          "written": "docs/a.md?wiki"
        }
      ],
      "unasked": "excluded",
      "pattern": "wiki",
      "config": "links.toml"
    },
    {
      "link": "#g",
      "places": [
        {
          "file": "README.md",
          "line": 2,
          "written": "#g"
        }
      ],
      "unasked": "not asked",
      "detail": "a fragment of the same document"
    },
    {
      "link": "../h.md",
      "places": [
        {
          "file": "README.md",
          "line": 2,
          "written": "../h.md"
        }
      ],
      "answer": "dead",
      "detail": "leaves the tree",
      "outcome": "held"
    }
  ],
  "notes": [
    {
      "exclude": "never",
      "config": "links.toml"
    }
  ],
  "count": {
    "written": 8,
    "files": 2,
    "distinct": 7,
    "alive": 1,
    "dead": 3,
    "refused": 0,
    "unanswered": 0,
    "excluded": 1,
    "not_asked": 1,
    "skipped": 1,
    "held": 3,
    "let_through": 0
  }
}
`)
}

// Exit status 0: the run was complete, and no link is held. An excluded link
// is not, whatever the tree has.
func TestCheckWithNoLinkHeld(t *testing.T) {
	t.Parallel()

	dir := repository(t, map[string]string{
		"README.md": "[a](docs/a.md) [gone](docs/gone.md) [web](https://go.farcloser.world/a)\n" +
			"[mail](mailto:a@farcloser.world) [part](docs/a.md#part)\n",
		"docs/a.md":  "text\n",
		"links.toml": "exclude = ['gone', 'a\\.md$']\n",
	})

	status, report := checked(t, dir, "-config", "links.toml")

	// A link that is excluded where it is written whole is still asked where
	// it is written with a fragment: one target, and two links of the report.
	same(
		t,
		report,
		`5 links in 2 files, 5 distinct: 1 alive, 0 dead, 0 refused, 0 unanswered, 2 excluded, 1 not asked, 1 skipped
0 held, 0 let through
`,
	)

	if status != 0 {
		t.Fatalf("status %d", status)
	}
}

// The first number counts places, the others distinct links: a dead link
// written in three places is one dead link and three lines.
func TestCheckCountsADeadLinkOnceAndNamesEachPlace(t *testing.T) {
	t.Parallel()

	dir := repository(t, map[string]string{
		"a.md":      "[x](gone.md) [y](./gone.md#part)\n",
		"docs/b.md": "[z](../gone.md?plain=1)\n",
	})

	status, report := checked(t, dir)

	same(t, report, `a.md:1: gone.md: dead: no such file in the tree
a.md:1: ./gone.md#part: dead: no such file in the tree
docs/b.md:1: ../gone.md?plain=1: dead: no such file in the tree

3 links in 2 files, 1 distinct: 0 alive, 1 dead, 0 refused, 0 unanswered, 0 excluded, 0 not asked, 0 skipped
1 held, 0 let through
`)

	if status != 1 {
		t.Fatalf("status %d", status)
	}
}

// U5, F13: a name that differs from the tree's by case is dead, on a Mac
// too, where the file system would open it. The report names the tree's.
func TestCheckNamesTheFileThatDiffersByCase(t *testing.T) {
	t.Parallel()

	dir := repository(t, map[string]string{
		"README.md":     "[a](docs/Setup.md) [b](Docs/setup.md) [c](DOCS) [d](docs/setup.md) [e](docs/other.md)\n",
		"docs/setup.md": "[f](../license) [g](../LICENSE)\n",
		"LICENSE":       "text\n",
	})

	status, report := checked(t, dir)

	same(t, report, `README.md:1: docs/Setup.md: dead: no such file in the tree (docs/setup.md differs by case)
README.md:1: Docs/setup.md: dead: no such file in the tree (docs/setup.md differs by case)
README.md:1: DOCS: dead: no such file in the tree (docs differs by case)
README.md:1: docs/other.md: dead: no such file in the tree
docs/setup.md:1: ../license: dead: no such file in the tree (LICENSE differs by case)

7 links in 2 files, 7 distinct: 2 alive, 5 dead, 0 refused, 0 unanswered, 0 excluded, 0 not asked, 0 skipped
5 held, 0 let through
`)

	if status != 1 {
		t.Fatalf("status %d", status)
	}
}

// report: a control character is written as its code in what `check` prints
// too: in a name, in a link and in the detail of its answer.
func TestCheckWritesAControlCharacterAsItsCode(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("Windows has no such name")
	}

	dir := repository(t, map[string]string{
		"README.md":       "[a](line%0Abreak.md)\n",
		"Line\nBreak.md":  "[b](gone.md)\n",
		"docs/page.html":  "<a href=\"esc&#27;[31m.html\">c</a>\n",
		"docs/other.html": "<a href=\"bell&#7;%zz\">d</a>\n",
	})

	status, report := checked(t, dir)

	same(t, report, `Line\x0aBreak.md:1: gone.md: dead: no such file in the tree
README.md:1: line%0Abreak.md: dead: no such file in the tree (Line\x0aBreak.md differs by case)
docs/other.html:1: bell\x07%zz: dead: does not parse
docs/page.html:1: esc\x1b[31m.html: dead: does not parse

4 links in 4 files, 4 distinct: 0 alive, 4 dead, 0 refused, 0 unanswered, 0 excluded, 0 not asked, 0 skipped
4 held, 0 let through
`)

	if status != 1 {
		t.Fatalf("status %d", status)
	}
}

// ask: a repository inside the tree is one name, which a link may point at,
// and the tree has none of its files. The report names the repository.
func TestCheckNamesTheRepositoryALinkRunsInto(t *testing.T) {
	t.Parallel()

	dir := repository(t, map[string]string{
		"README.md":            "[a](vendor/lib) [b](vendor/lib/README.md) [c](vendor/lib/docs/a.md) [d](vendor/README.md)\n",
		"vendor/lib/README.md": "text\n",
		"file.md":              "[e](README.md/part)\n",
	})

	git(t, filepath.Join(dir, "vendor", "lib"), "init", "--quiet")
	git(t, filepath.Join(dir, "vendor", "lib"), "add", "README.md")

	status, report := checked(t, dir)

	same(
		t,
		report,
		`README.md:1: vendor/lib/README.md: dead: no such file in the tree (vendor/lib is a repository of its own)
README.md:1: vendor/lib/docs/a.md: dead: no such file in the tree (vendor/lib is a repository of its own)
README.md:1: vendor/README.md: dead: no such file in the tree
file.md:1: README.md/part: dead: no such file in the tree

5 links in 2 files, 5 distinct: 1 alive, 4 dead, 0 refused, 0 unanswered, 0 excluded, 0 not asked, 0 skipped
4 held, 0 let through
`,
	)

	if status != 1 {
		t.Fatalf("status %d", status)
	}
}

// tree: what a link may point at is what the checkout has. A file git
// ignores and one the disk no longer has are not there; an untracked file,
// a directory and a symbolic link are.
func TestCheckAsksTheCheckoutAsGitHasIt(t *testing.T) {
	t.Parallel()

	dir := repository(t, map[string]string{
		".gitignore":   "build/\n",
		"README.md":    "[a](tracked.md) [b](untracked.md) [c](deleted.md) [d](build/out.md) [e](docs) [f](link.md)\n",
		"tracked.md":   "text\n",
		"deleted.md":   "text\n",
		"untracked.md": "text\n",
		"build/out.md": "text\n",
		"docs/a.txt":   "text\n",
	})

	git(t, dir, "add", "tracked.md", "deleted.md")

	if err := os.Remove(filepath.Join(dir, "deleted.md")); err != nil {
		t.Fatal(err)
	}

	want := `README.md:1: deleted.md: dead: no such file in the tree
README.md:1: build/out.md: dead: no such file in the tree

6 links in 3 files, 6 distinct: 4 alive, 2 dead, 0 refused, 0 unanswered, 0 excluded, 0 not asked, 0 skipped
2 held, 0 let through
`

	if err := os.Symlink("tracked.md", filepath.Join(dir, "link.md")); err != nil {
		t.Logf("the host makes no symbolic link: %v", err)

		want = `README.md:1: deleted.md: dead: no such file in the tree
README.md:1: build/out.md: dead: no such file in the tree
README.md:1: link.md: dead: no such file in the tree

6 links in 3 files, 6 distinct: 3 alive, 3 dead, 0 refused, 0 unanswered, 0 excluded, 0 not asked, 0 skipped
3 held, 0 let through
`
	}

	status, report := checked(t, dir)

	same(t, report, want)

	if status != 1 {
		t.Fatalf("status %d", status)
	}
}

// tree: a file git is told to skip is a name of the tree when the disk has
// it, and a tracked file that cannot be looked at is one too: the run says
// that it could not read it, and no link to it is dead for that.
func TestCheckAsksTheDiskWhatGitCallsSkippedOrRemoved(t *testing.T) {
	t.Parallel()

	dir := repository(t, map[string]string{
		"a.md":             "[a](skipped.md) [b](left.md) [c](closed/inside.md)\n",
		"skipped.md":       "text\n",
		"left.md":          "text\n",
		"closed/inside.md": "text\n",
	})

	git(t, dir, "add", ".")
	git(t, dir, "update-index", "--skip-worktree", "skipped.md", "left.md")

	if err := os.Remove(filepath.Join(dir, "left.md")); err != nil {
		t.Fatal(err)
	}

	closed := filepath.Join(dir, "closed")
	if err := os.Chmod(closed, 0); err != nil {
		t.Fatal(err)
	}

	// The directory is the test's to remove.
	t.Cleanup(func() { _ = os.Chmod(closed, 0o700) })

	if _, err := os.ReadDir(closed); err == nil {
		t.Skip("the host opens a directory whatever its mode")
	}

	status, stdout, stderr := anchorite(t, dir, "check", "-offline")

	same(t, stdout, `a.md:1: left.md: dead: no such file in the tree

3 links in 2 files, 3 distinct: 2 alive, 1 dead, 0 refused, 0 unanswered, 0 excluded, 0 not asked, 0 skipped
1 held, 0 let through
`)

	if status != 2 || !strings.HasPrefix(stderr, "anchorite: reading a file of the tree: ") ||
		!strings.Contains(stderr, "inside.md") || strings.Count(stderr, "\n") != 1 {
		t.Fatalf("status %d, standard error %q", status, stderr)
	}
}

// tree: outside a repository the directory is asked as it is, a directory
// that holds no file included.
func TestCheckOutsideARepository(t *testing.T) {
	t.Parallel()

	dir := directory(t, map[string]string{
		"README.md":       "[a](.hidden/a.md) [b](gone.md) [c](Empty/Under/) [d](empty/)\n",
		".hidden/a.md":    "text\n",
		"docs/unread.txt": "text\n",
	})

	if err := os.MkdirAll(filepath.Join(dir, "Empty", "Under"), 0o750); err != nil {
		t.Fatal(err)
	}

	for above := dir; above != filepath.Dir(above); above = filepath.Dir(above) {
		if _, err := os.Lstat(filepath.Join(above, ".git")); err == nil {
			t.Skipf("the temporary directory is in a repository: %s", above)
		}
	}

	status, report := checked(t, dir)

	same(t, report, `README.md:1: gone.md: dead: no such file in the tree
README.md:1: empty/: dead: no such file in the tree (Empty differs by case)

4 links in 2 files, 4 distinct: 2 alive, 2 dead, 0 refused, 0 unanswered, 0 excluded, 0 not asked, 0 skipped
2 held, 0 let through
`)

	if status != 1 {
		t.Fatalf("status %d", status)
	}
}

// Exit status 2 comes before 1: a run that was not complete says so, and
// still reports what it could check.
func TestCheckThatIsNotCompleteStillReports(t *testing.T) {
	t.Parallel()

	dir := repository(t, map[string]string{"a.md": "[x](gone.md)\n"})

	status, stdout, stderr := anchorite(t, dir, "check", "-offline", "a.md", "missing.md")

	same(t, stdout, `a.md:1: gone.md: dead: no such file in the tree

1 link in 1 file, 1 distinct: 0 alive, 1 dead, 0 refused, 0 unanswered, 0 excluded, 0 not asked, 0 skipped
1 held, 0 let through
`)
	same(t, stderr, "anchorite: missing.md: no such file in the tree\n")

	if status != 2 {
		t.Fatalf("status %d", status)
	}
}

// check asks no host yet, and says so: nothing is reported as checked that
// was not.
func TestCheckWithoutOfflineIsNotWritten(t *testing.T) {
	t.Parallel()

	dir := repository(t, map[string]string{"a.md": "[x](gone.md)\n"})

	status, stdout, stderr := anchorite(t, dir, "check")
	if status != 2 || stdout != "" ||
		!strings.HasPrefix(stderr, "anchorite: check without -offline is not written yet\n") {
		t.Fatalf("status %d, report %q, standard error %q", status, stdout, stderr)
	}
}

func TestHelpIsTheUsage(t *testing.T) {
	t.Parallel()

	for _, arguments := range [][]string{{"help"}, {"-h"}, {"-help"}, {"--help"}} {
		status, stdout, stderr := anchorite(t, t.TempDir(), arguments...)
		if status != 0 || stderr != "" || !strings.HasPrefix(stdout, "usage:\n  anchorite check ") {
			t.Errorf("%q: status %d, standard output %q, standard error %q", arguments, status, stdout, stderr)
		}
	}
}

// A build that stamps no version is a development one.
func TestVersion(t *testing.T) {
	t.Parallel()

	status, stdout, stderr := anchorite(t, t.TempDir(), "version")
	if status != 0 || stdout != "dev\n" || stderr != "" {
		t.Fatalf("status %d, standard output %q, standard error %q", status, stdout, stderr)
	}
}
