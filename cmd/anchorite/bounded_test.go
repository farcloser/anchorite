// The walk within the bound: what the links of a document are (extract), and
// what each resolves to (resolve). The corpus under testdata holds documents
// with the links expected of each, written from the specifications and not
// from the code: CommonMark 0.31.2 and GitHub's autolinks for Markdown, the
// elements and attributes docs/design.md lists for HTML.

package main_test

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"
)

type place struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	Written string `json:"written"`
}

type link struct {
	Places []place `json:"places"`
}

type report struct {
	Links []link `json:"links"`
}

// written returns, for a file of a JSON report, each link as its document
// writes it, with its line: `3 "docs/a.md"`.
func written(t *testing.T, document, file string) []string {
	t.Helper()

	var read report
	if err := json.Unmarshal([]byte(document), &read); err != nil {
		t.Fatal(err)
	}

	var lines []string

	for _, link := range read.Links {
		for _, place := range link.Places {
			if place.File == file {
				lines = append(lines, fmt.Sprintf("%d %q", place.Line, place.Written))
			}
		}
	}

	return ordered(lines)
}

// ordered sorts `3 "docs/a.md"` lines by their number, then as text.
func ordered(lines []string) []string {
	slices.SortFunc(lines, func(a, b string) int {
		left, _, _ := strings.Cut(a, " ")
		right, _, _ := strings.Cut(b, " ")
		first, _ := strconv.Atoi(left)
		second, _ := strconv.Atoi(right)

		if first != second {
			return first - second
		}

		return strings.Compare(a, b)
	})

	if lines == nil {
		return []string{}
	}

	return lines
}

// extract: each document of the corpus has the links its .links file says,
// each on its line, and no other. The traps of F8 are in code.md.
func TestTheLinksOfEachDocumentOfTheCorpus(t *testing.T) {
	t.Parallel()

	documents, err := filepath.Glob(filepath.Join("testdata", "corpus", "*.links"))
	if err != nil || len(documents) == 0 {
		t.Fatalf("no corpus: %v", err)
	}

	for _, expected := range documents {
		name := strings.TrimSuffix(filepath.Base(expected), ".links")

		t.Run(name, func(t *testing.T) {
			t.Parallel()

			content, err := os.ReadFile(strings.TrimSuffix(expected, ".links"))
			if err != nil {
				t.Fatal(err)
			}

			links, err := os.ReadFile(expected)
			if err != nil {
				t.Fatal(err)
			}

			// A checkout on Windows may have rewritten the line ends.
			want := ordered(strings.Split(strings.TrimSpace(strings.ReplaceAll(string(links), "\r\n", "\n")), "\n"))

			dir := directory(t, map[string]string{name: string(content)})
			got := written(t, listed(t, dir, "-format", "json"), name)

			if !slices.Equal(got, want) {
				t.Fatalf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
		})
	}
}

// extract: the text above a table. goldmark's tree has such a table before
// the heading a line of `-` makes of the text, and with CR LF it leaves the
// `\r` on the line above the table: the links are in the order of their
// lines, and an address that ends that line is read as with LF.
func TestTheTextAboveATable(t *testing.T) {
	t.Parallel()

	dir := directory(t, map[string]string{
		"heading.md": "one [a](1.md)\n| two [b](2.md) |\n|---|\n---\n",
		"quoted.md":  "> one www.farcloser.world/1\n> two | www.farcloser.world/2\n> -|-\n> =\n",
		"ended.md":   "www.farcloser.world_\r\nt\r\n|-\r\n",
		"none.md":    "www.\r\n(\r\n|-\r\n",
	})

	same(t, listed(t, dir), ""+
		"ended.md:1: http://www.farcloser.world: web\n"+
		"heading.md:1: 1.md: tree\n"+
		"heading.md:2: 2.md: tree\n"+
		"quoted.md:1: http://www.farcloser.world/1: web\n"+
		"quoted.md:2: http://www.farcloser.world/2: web\n\n"+
		"5 links in 4 files, 5 distinct: 3 web, 2 tree, 0 excluded, 0 not asked, 0 dead\n")
}

// extract: a line that holds many addresses is read in the time its length
// takes, whatever writes them.
func TestALineOfManyAddressesIsReadInItsTime(t *testing.T) {
	t.Parallel()

	const many = 32000

	for name, one := range map[string]string{
		"with a scheme":    "word https://one.farcloser.world/p ",
		"with www":         "word www.farcloser.world/p ",
		"mail":             "word someone@farcloser.world ",
		"after a code":     "`c`www.farcloser.world/p ",
		"after an escape":  `\*www.farcloser.world/p `,
		"in angle bracket": "<https://one.farcloser.world/p> ",
		"a destination":    `[a](a\_b.md?c&amp;d) `,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			dir := directory(t, map[string]string{"long.md": strings.Repeat(one, many) + "\n"})

			// The time it took before a search was anchored was minutes.
			within, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()

			command := exec.CommandContext(within, built, "list", "-format", "json")
			command.Dir = dir
			command.Env = environment()

			out, err := command.Output()
			if err != nil {
				t.Fatalf("%v, after %s", err, command.ProcessState)
			}

			want := many
			if name == "after a code" {
				want = 0
			}

			if got := len(written(t, string(out), "long.md")); got != want {
				t.Fatalf("%d links", got)
			}
		})
	}
}

// report: a control character in a link or in a name does not end the line
// of the text report that writes it, nor reach the terminal: it is written
// as its code. A program gets it as JSON writes one.
func TestAControlCharacterIsWrittenAsItsCode(t *testing.T) {
	t.Parallel()

	t.Run("in a link", func(t *testing.T) {
		t.Parallel()

		dir := directory(t, map[string]string{
			"page.html": "<a href=\"esc\x1b[31m.html\">a</a>\n<a href=\"bell\a%zz\">b</a>\n" +
				"<a href=\"c1\u0085.html\">c</a>\n<a href=\"raw\x9b31m\xff.html\">d</a>\n",
		})

		same(t, listed(t, dir), `page.html:1: esc\x1b[31m.html: dead: does not parse
page.html:2: bell\x07%zz: dead: does not parse
page.html:3: c1\x85.html: tree
page.html:4: raw\x9b31m\xff.html: tree

4 links in 1 file, 4 distinct: 0 web, 2 tree, 0 excluded, 0 not asked, 2 dead
`)

		if document := listed(t, dir, "-format", "json"); !strings.Contains(document, `esc\u001b[31m.html`) {
			t.Fatalf("report:\n%s", document)
		}
	})

	t.Run("in a name", func(t *testing.T) {
		t.Parallel()

		if runtime.GOOS == "windows" {
			t.Skip("Windows has no such name")
		}

		dir := directory(t, map[string]string{"line\nbreak.md": "[a](target.md)\n"})

		same(t, listed(t, dir), `line\x0abreak.md:1: target.md: tree

1 link in 1 file, 1 distinct: 0 web, 1 tree, 0 excluded, 0 not asked, 0 dead
`)
	})

	t.Run("in what is said of a path", func(t *testing.T) {
		t.Parallel()

		status, _, stderr := anchorite(t, repository(t, nil), "list", "no\x1b[31msuch.md")
		if status != 2 || !strings.Contains(stderr, `no\x1b[31msuch.md`) ||
			strings.ContainsFunc(strings.TrimSuffix(stderr, "\n"), unicode.IsControl) {
			t.Fatalf("status %d, standard error %q", status, stderr)
		}
	})
}

// links returns an HTML document that writes each link on a line of its own,
// the first on line 1.
func links(addresses []string) string {
	var document strings.Builder

	for _, address := range addresses {
		fmt.Fprintf(&document, "<a href=\"%s\">a</a>\n", html.EscapeString(address))
	}

	return document.String()
}

// resolve: what each link of docs/guide.html points at. Two web targets are
// equal when they differ only by the case of the scheme and host, a default
// port, or a fragment; a tree target is taken from the file's directory, or
// from the root when it starts with a slash (F15), without its query and
// fragment; another scheme, a fragment of the same document and a name
// reserved for examples (F19) are not asked; a link that does not parse and a
// path that leaves the tree are dead.
func TestWhatALinkResolvesTo(t *testing.T) {
	t.Parallel()

	cases := []struct{ link, want string }{
		// Web targets, shown with the fragment an exclusion would see.
		{"https://go.farcloser.world/x", "https://go.farcloser.world/x: web"},
		{"HTTPS://Go.Farcloser.World/x", "https://go.farcloser.world/x: web"},
		{"https://go.farcloser.world:443/x", "https://go.farcloser.world/x: web"},
		{"https://go.farcloser.world/x#part", "https://go.farcloser.world/x#part: web"},
		{"http://go.farcloser.world:80/x", "http://go.farcloser.world/x: web"},
		{"http://go.farcloser.world/x", "http://go.farcloser.world/x: web"},
		{"https://go.farcloser.world:80/x", "https://go.farcloser.world:80/x: web"},
		{"http://go.farcloser.world:443/x", "http://go.farcloser.world:443/x: web"},
		{"https://go.farcloser.world:8443/x", "https://go.farcloser.world:8443/x: web"},
		{"https://go.farcloser.world/x?q=1", "https://go.farcloser.world/x?q=1: web"},
		{"https://go.farcloser.world/X", "https://go.farcloser.world/X: web"},
		{"https://go.farcloser.world", "https://go.farcloser.world: web"},
		{"https://go.farcloser.world/", "https://go.farcloser.world/: web"},
		{"//go.farcloser.world/y", "https://go.farcloser.world/y: web"},
		{"//Go.Farcloser.World:443/y#part", "https://go.farcloser.world/y#part: web"},
		{"http://127.0.0.1:8080/z", "http://127.0.0.1:8080/z: web"},
		{"http://[::1]:8080/z", "http://[::1]:8080/z: web"},
		{"https://[::1]:443/z", "https://[::1]/z: web"},
		{"https://go.farcloser.world/a%20b?c=d%20e#f%20g", "https://go.farcloser.world/a%20b?c=d%20e#f%20g: web"},
		// Names that are near a reserved one, and are asked.
		{"https://www.example.com/", "https://www.example.com/: web"},
		{"https://example.edu/", "https://example.edu/: web"},
		{"https://test.farcloser.world/", "https://test.farcloser.world/: web"},
		{"https://contest/", "https://contest/: web"},
		{"https://example.com.farcloser.world/", "https://example.com.farcloser.world/: web"},
		// Not asked.
		{"https://example.com/", "https://example.com/: not asked: a name reserved for examples"},
		{"http://EXAMPLE.org:80/a#b", "http://example.org/a#b: not asked: a name reserved for examples"},
		{"//example.net", "https://example.net: not asked: a name reserved for examples"},
		{"https://www.example/", "https://www.example/: not asked: a name reserved for examples"},
		{"https://a.b.test:8443/x", "https://a.b.test:8443/x: not asked: a name reserved for examples"},
		{"https://gone.invalid", "https://gone.invalid: not asked: a name reserved for examples"},
		{"mailto:someone@farcloser.world", "mailto:someone@farcloser.world: not asked: the scheme mailto"},
		{"TEL:+15550100", "TEL:+15550100: not asked: the scheme tel"},
		{"ftp://ftp.farcloser.world/file", "ftp://ftp.farcloser.world/file: not asked: the scheme ftp"},
		{"javascript:void(0)", "javascript:void(0): not asked: the scheme javascript"},
		{"data:text/plain,x", "data:text/plain,x: not asked: the scheme data"},
		{"file:///etc/hosts", "file:///etc/hosts: not asked: the scheme file"},
		{"#part", "#part: not asked: a fragment of the same document"},
		{"", ": not asked: a fragment of the same document"},
		// Tree targets, named from the tree's root.
		{"sibling.md", "docs/sibling.md: tree"},
		{"./sibling.md#part", "docs/sibling.md#part: tree"},
		{"sub/deep.md", "docs/sub/deep.md: tree"},
		{"sub/", "docs/sub: tree"},
		{"../README.md", "README.md: tree"},
		{"../docs/./sub/../sibling.md", "docs/sibling.md: tree"},
		{"/LICENSE", "LICENSE: tree"},
		{"/docs/../docs/a.md?plain=1#L3", "docs/a.md?plain=1#L3: tree"},
		{"?plain=1", "docs/guide.html?plain=1: tree"},
		{"sibling.md?", "docs/sibling.md?: tree"},
		{"guide.html#part", "docs/guide.html#part: tree"},
		{"..", ".: tree"},
		{"/", ".: tree"},
		{"a%20b.md", "docs/a b.md: tree"},
		{"a b.md", "docs/a b.md: tree"},
		{"Sibling.MD", "docs/Sibling.MD: tree"},
		// Dead at this stage.
		{"../../outside.md", "../../outside.md: dead: leaves the tree"},
		{"/../outside.md", "/../outside.md: dead: leaves the tree"},
		{"../..", "../..: dead: leaves the tree"},
		{"sub/../../../outside.md", "sub/../../../outside.md: dead: leaves the tree"},
		{"http://[::1", "http://[::1: dead: does not parse"},
		{"https:///no-host", "https:///no-host: dead: does not parse"},
		{"https://:8443/no-name", "https://:8443/no-name: dead: does not parse"},
		{"http:opaque", "http:opaque: dead: does not parse"},
		{"%zz.md", "%zz.md: dead: does not parse"},
		{"1:2.md", "1:2.md: dead: does not parse"},
		{"https://go.farcloser.world:port/", "https://go.farcloser.world:port/: dead: does not parse"},
		{"//go.farcloser:world:80/", "//go.farcloser:world:80/: dead: does not parse"},
		{"https://[go.farcloser.world]/", "https://[go.farcloser.world]/: dead: does not parse"},
	}

	addresses := make([]string, 0, len(cases))

	var want strings.Builder

	for line, one := range cases {
		addresses = append(addresses, one.link)
		fmt.Fprintf(&want, "docs/guide.html:%d: %s\n", line+1, one.want)
	}

	dir := repository(t, map[string]string{"docs/guide.html": links(addresses)})

	got, _, _ := strings.Cut(listed(t, dir), "\n\n")
	same(t, got+"\n", want.String())
}

// resolve: equal targets are one distinct link, and are told apart by nothing
// but what the design names.
func TestEqualTargetsAreOneDistinctLink(t *testing.T) {
	t.Parallel()

	for _, run := range []struct {
		links    []string
		distinct int
	}{
		{[]string{"https://go.farcloser.world/x", "HTTPS://GO.FARCLOSER.WORLD/x"}, 1},
		{[]string{"https://go.farcloser.world/x", "https://go.farcloser.world:443/x"}, 1},
		{[]string{"http://go.farcloser.world/x", "http://go.farcloser.world:80/x"}, 1},
		{[]string{"https://go.farcloser.world/x", "https://go.farcloser.world/x#part", "//go.farcloser.world/x#other"}, 1},
		{[]string{"https://go.farcloser.world/x", "http://go.farcloser.world/x"}, 2},
		{[]string{"https://go.farcloser.world/x", "https://go.farcloser.world/X"}, 2},
		{[]string{"https://go.farcloser.world/x", "https://go.farcloser.world/x/"}, 2},
		{[]string{"https://go.farcloser.world/x", "https://go.farcloser.world/x?"}, 2},
		{[]string{"https://go.farcloser.world/x", "https://go.farcloser.world/x?q=1"}, 2},
		{[]string{"https://go.farcloser.world/x", "https://go.farcloser.world:8443/x"}, 2},
		{[]string{"https://go.farcloser.world", "https://go.farcloser.world/"}, 2},
		{[]string{"a.md", "./a.md", "a.md#part", "a.md?plain=1", "/docs/a.md", "../docs/a.md"}, 1},
		{[]string{"a.md", "A.md"}, 2},
		{[]string{"#one", "#two"}, 2},
	} {
		dir := repository(t, map[string]string{"docs/guide.html": links(run.links)})

		want := fmt.Sprintf("%d links in 1 file, %d distinct: ", len(run.links), run.distinct)
		if got := listed(t, dir); !strings.Contains(got, "\n"+want) {
			t.Errorf("%q: got:\n%s\nwant: %s", run.links, got, want)
		}
	}
}

// extract and resolve: a base element is honoured. It moves where the
// relative links of its document start, to an address on the web or to
// another place of the tree; the first one is the document's.
func TestABaseElementMovesWhereRelativeLinksStart(t *testing.T) {
	t.Parallel()

	const body = `<a href="page.html#part">a</a>
<a href="/rooted.html">a</a>
<a href="../up.html">a</a>
<a href="#part">a</a>
<a href="https://go.farcloser.world/absolute">a</a>
<a href="mailto:someone@farcloser.world">a</a>
`

	for _, run := range []struct{ base, want string }{
		{`<base href="https://site.farcloser.world/docs/index.html">`, `docs/page.html:2: https://site.farcloser.world/docs/page.html#part: web
docs/page.html:3: https://site.farcloser.world/rooted.html: web
docs/page.html:4: https://site.farcloser.world/up.html: web
docs/page.html:5: https://site.farcloser.world/docs/index.html#part: web
docs/page.html:6: https://go.farcloser.world/absolute: web
docs/page.html:7: mailto:someone@farcloser.world: not asked: the scheme mailto
`},
		{`<base href="//site.farcloser.world">`, `docs/page.html:2: https://site.farcloser.world/page.html#part: web
docs/page.html:3: https://site.farcloser.world/rooted.html: web
docs/page.html:4: https://site.farcloser.world/up.html: web
docs/page.html:5: https://site.farcloser.world#part: web
docs/page.html:6: https://go.farcloser.world/absolute: web
docs/page.html:7: mailto:someone@farcloser.world: not asked: the scheme mailto
`},
		{`<base href="sub/">`, `docs/page.html:2: docs/sub/page.html#part: tree
docs/page.html:3: rooted.html: tree
docs/page.html:4: docs/up.html: tree
docs/page.html:5: docs/sub#part: tree
docs/page.html:6: https://go.farcloser.world/absolute: web
docs/page.html:7: mailto:someone@farcloser.world: not asked: the scheme mailto
`},
		{`<base href="sub/index.html">`, `docs/page.html:2: docs/sub/page.html#part: tree
docs/page.html:3: rooted.html: tree
docs/page.html:4: docs/up.html: tree
docs/page.html:5: docs/sub/index.html#part: tree
docs/page.html:6: https://go.farcloser.world/absolute: web
docs/page.html:7: mailto:someone@farcloser.world: not asked: the scheme mailto
`},
		{`<base href="/">`, `docs/page.html:2: page.html#part: tree
docs/page.html:3: rooted.html: tree
docs/page.html:4: ../up.html: dead: leaves the tree
docs/page.html:5: .#part: tree
docs/page.html:6: https://go.farcloser.world/absolute: web
docs/page.html:7: mailto:someone@farcloser.world: not asked: the scheme mailto
`},
		{`<base href="../../elsewhere/">`, `docs/page.html:2: page.html#part: dead: leaves the tree
docs/page.html:3: /rooted.html: dead: leaves the tree
docs/page.html:4: ../up.html: dead: leaves the tree
docs/page.html:5: #part: dead: leaves the tree
docs/page.html:6: https://go.farcloser.world/absolute: web
docs/page.html:7: mailto:someone@farcloser.world: not asked: the scheme mailto
`},
		{`<base target="_blank">`, `docs/page.html:2: docs/page.html#part: tree
docs/page.html:3: rooted.html: tree
docs/page.html:4: up.html: tree
docs/page.html:5: #part: not asked: a fragment of the same document
docs/page.html:6: https://go.farcloser.world/absolute: web
docs/page.html:7: mailto:someone@farcloser.world: not asked: the scheme mailto
`},
		{`<base href="first/"><base href="second/">`, `docs/page.html:2: docs/first/page.html#part: tree
docs/page.html:3: rooted.html: tree
docs/page.html:4: docs/up.html: tree
docs/page.html:5: docs/first#part: tree
docs/page.html:6: https://go.farcloser.world/absolute: web
docs/page.html:7: mailto:someone@farcloser.world: not asked: the scheme mailto
`},
	} {
		dir := repository(t, map[string]string{"docs/page.html": run.base + "\n" + body})

		got, _, _ := strings.Cut(listed(t, dir), "\n\n")
		if got+"\n" != run.want {
			t.Errorf("%s: got:\n%s\nwant:\n%s", run.base, got, run.want)
		}
	}
}

// attribute returns the links a document writes whose one element is an img
// with the given srcset, or a meta refresh with the given content.
func attribute(t *testing.T, element, value string) []string {
	t.Helper()

	dir := directory(t, map[string]string{
		"a.html": fmt.Sprintf(element, html.EscapeString(value)) + "\n",
	})

	lines := written(t, listed(t, dir, "-format", "json"), "a.html")
	for at, line := range lines {
		text, err := strconv.Unquote(strings.TrimPrefix(line, "1 "))
		if err != nil {
			t.Fatalf("%s: %v", line, err)
		}

		lines[at] = text
	}

	return lines
}

// extract: every address of a srcset. Its candidates are separated by commas,
// an address may hold one, and a descriptor in parentheses may too
// (https://html.spec.whatwg.org/multipage/images.html#parsing-a-srcset-attribute).
func TestEveryAddressOfASrcset(t *testing.T) {
	t.Parallel()

	for srcset, want := range map[string][]string{
		"":                            nil,
		" ":                           nil,
		",":                           nil,
		"a.png":                       {"a.png"},
		"a.png 1x":                    {"a.png"},
		"a.png 1x, b.png 2x":          {"a.png", "b.png"},
		"a.png 1x,b.png 2x":           {"a.png", "b.png"},
		"a.png, b.png":                {"a.png", "b.png"},
		"a.png,b.png":                 {"a.png,b.png"},
		"a.png,, b.png":               {"a.png", "b.png"},
		", a.png ,b.png":              {"a.png", "b.png"},
		"a,b.png 100w, c.png 200w":    {"a,b.png", "c.png"},
		"\n  a.png 1x,\n  b.png 2x\n": {"a.png", "b.png"},
		"a.png\t1.5x,\fb.png 2x":      {"a.png", "b.png"},
		"a.png (x, y), b.png":         {"a.png", "b.png"},
		"a.png 1x, a.png 2x":          {"a.png", "a.png"},
		"https://cdn.farcloser.world/a.png 640w, //cdn.farcloser.world/b.png 1280w": {
			"//cdn.farcloser.world/b.png", "https://cdn.farcloser.world/a.png",
		},
	} {
		got := attribute(t, `<img srcset="%s">`, srcset)
		if !slices.Equal(got, want) {
			t.Errorf("srcset %q: got %q, want %q", srcset, got, want)
		}
	}
}

// extract: the address in a meta refresh: a time, then the address, with or
// without `url=` and quotes
// (https://html.spec.whatwg.org/multipage/semantics.html#attr-meta-http-equiv-refresh).
func TestTheAddressOfARefresh(t *testing.T) {
	t.Parallel()

	for content, want := range map[string][]string{
		"":                         nil,
		"5":                        nil,
		"5;":                       nil,
		"5; ":                      nil,
		"5; url=":                  nil,
		"next.html":                nil,
		"url=next.html":            nil,
		"5next.html":               nil,
		"5; url=next.html":         {"next.html"},
		"5;url=next.html":          {"next.html"},
		"0;URL=next.html":          {"next.html"},
		"5, url=next.html":         {"next.html"},
		"5 url=next.html":          {"next.html"},
		"5; next.html":             {"next.html"},
		"5 next.html":              {"next.html"},
		" 5 ; url = next.html ":    {"next.html"},
		"0.5; url=next.html":       {"next.html"},
		".5; url=next.html":        {"next.html"},
		"5; url='next.html'":       {"next.html"},
		"5; url=\"next.html\"":     {"next.html"},
		"5; url='next.html' extra": {"next.html"},
		"5; url='next.html":        {"next.html"},
		"5; url=''":                nil,
		"5; url=\"\"":              nil,
		"5; url='":                 nil,
		"5; 'next.html'":           {"next.html"},
		"5; url=https://go.farcloser.world/next?a=1;b=2": {"https://go.farcloser.world/next?a=1;b=2"},
		"5; urls.html": {"urls.html"},
	} {
		got := attribute(t, `<meta http-equiv="refresh" content="%s">`, content)
		if !slices.Equal(got, want) {
			t.Errorf("content %q: got %q, want %q", content, got, want)
		}
	}
}

// extract: a link's line is the line its tag or its Markdown starts on,
// whatever ends the lines.
func TestALineIsCountedWhateverEndsIt(t *testing.T) {
	t.Parallel()

	dir := directory(t, map[string]string{
		"unix.md":      "one\n\n[a](three)\n\n\n[a](six)",
		"windows.md":   "one\r\n\r\n[a](three)\r\n\r\n\r\n[a](six)\r\n",
		"unix.html":    "<p>\n\n<a href=\"three\">a</a>\n<a\nhref=\"four\">a</a>",
		"windows.html": "<p>\r\n\r\n<a href=\"three\">a</a>\r\n<a\r\nhref=\"four\">a</a>\r\n",
		"empty.md":     "",
		"empty.html":   "",
	})

	report := listed(t, dir, "-format", "json")

	for file, want := range map[string][]string{
		"unix.md":      {`3 "three"`, `6 "six"`},
		"windows.md":   {`3 "three"`, `6 "six"`},
		"unix.html":    {`3 "three"`, `4 "four"`},
		"windows.html": {`3 "three"`, `4 "four"`},
		"empty.md":     {},
		"empty.html":   {},
	} {
		if got := written(t, report, file); !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", file, got, want)
		}
	}
}
