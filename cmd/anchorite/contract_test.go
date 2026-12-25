// The contract of the command, from docs/design.md, as far as it is built:
// `anchorite list` and `anchorite version`.
//
//   - Commands: `list` reports what a check would ask and asks nothing. A path
//     is a file or a directory of the tree; with none, the whole tree is read.
//     `-config` is given several times and the files are merged in order;
//     `-format` is text or json. Reports go to standard output, and what
//     anchorite has to say about itself to standard error.
//   - Exit status: 0 when the run was complete, 2 when it was not: a wrong
//     flag, a configuration that does not parse, a file that could not be
//     read. What could be read is still reported.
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
		{"version", "extra"},
	} {
		status, stdout, stderr := anchorite(t, dir, arguments...)
		if status != 2 || stdout != "" || !strings.Contains(stderr, "usage:\n  anchorite list ") {
			t.Errorf("%q: status %d, report %q, standard error %q", arguments, status, stdout, stderr)
		}
	}
}

func TestHelpIsTheUsage(t *testing.T) {
	t.Parallel()

	for _, arguments := range [][]string{{"help"}, {"-h"}, {"-help"}, {"--help"}} {
		status, stdout, stderr := anchorite(t, t.TempDir(), arguments...)
		if status != 0 || stderr != "" || !strings.HasPrefix(stdout, "usage:\n  anchorite list ") {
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
