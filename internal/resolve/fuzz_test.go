package resolve_test

import (
	"net/url"
	"path"
	"strings"
	"testing"

	"go.farcloser.world/anchorite/internal/resolve"
)

// Any text is a link, in any file, under any base: it resolves without a
// panic to one of the four kinds, and each kind keeps what it promises. A web
// target is an http or https address with a host, without a fragment, that
// resolves to itself; a tree target is a clean path inside the tree; what an
// exclusion is searched in starts with the target.
func FuzzResolve(f *testing.F) {
	for _, link := range []string{
		"https://go.farcloser.world/x#part", "HTTP://GO.Farcloser.World:80/", "//go.farcloser.world",
		"sibling.md", "../up.md?plain=1#L3", "/rooted.md", "../../outside.md", "#part", "",
		"mailto:someone@farcloser.world", "https://example.com/", "http://[::1]:8080/", "http://[::1",
		"a%20b.md", "%zz", "1:2", "https:///", "?query",
	} {
		f.Add("docs/guide.md", "", link)
		f.Add("README.md", "sub/", link)
		f.Add("docs/sub/page.html", "https://site.farcloser.world/docs/", link)
		f.Add("docs/page.html", "../../", link)
	}

	f.Fuzz(func(t *testing.T, file, base, link string) {
		// A file of the tree is named by a clean path inside it.
		if file != path.Clean(file) || file == "." || strings.HasPrefix(file, "/") || strings.HasPrefix(file, "../") ||
			file == ".." {
			t.Skip()
		}

		target := resolve.Resolve(file, base, link)

		switch target.Kind {
		case resolve.Web:
			address, err := url.Parse(target.Link)
			if err != nil {
				t.Fatalf("%q is no address: %v", target.Link, err)
			}

			if (address.Scheme != "http" && address.Scheme != "https") || address.Hostname() == "" ||
				address.Host != strings.ToLower(address.Host) || address.Fragment != "" {
				t.Fatalf("%q is no web target", target.Link)
			}

			if again := resolve.Resolve(file, "", target.Link); again.Kind != resolve.Web || again.Link != target.Link {
				t.Fatalf("%q resolves to %q", target.Link, again.Link)
			}
		case resolve.Tree:
			if target.Link != path.Clean(target.Link) || strings.HasPrefix(target.Link, "/") ||
				target.Link == ".." || strings.HasPrefix(target.Link, "../") {
				t.Fatalf("%q is no path inside the tree", target.Link)
			}
		case resolve.NotAsked, resolve.Dead:
			if target.Detail == "" {
				t.Fatalf("%q is not asked or dead for no reason", link)
			}
		default:
			t.Fatalf("%q resolves to no kind", link)
		}

		if !strings.HasPrefix(target.Full, target.Link) {
			t.Fatalf("%q does not start with %q", target.Full, target.Link)
		}
	})
}
