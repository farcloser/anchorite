// Package resolve says what a link points at: an address on the web, a file
// of the tree, or nothing a run asks.
package resolve

import (
	"net"
	"net/netip"
	"net/url"
	"path"
	"strings"
)

// Kind is what a link resolves to.
type Kind uint8

const (
	// Web is an http or https address.
	Web Kind = iota + 1
	// Tree is a file or a directory of the tree.
	Tree
	// NotAsked is a link of a kind a run never asks.
	NotAsked
	// Dead is a link that cannot be followed.
	Dead
)

// Target is what a link resolves to.
type Target struct {
	Kind Kind
	// Link is the target itself. Two links with one Link are one target: a web
	// address in lower case where case does not count, without a default port
	// or a fragment, or a path from the tree's root. For NotAsked and Dead it is
	// the link as written.
	Link string
	// Full is Link with the query and the fragment the link carries: what an
	// exclusion is searched in.
	Full string
	// Detail says why, for NotAsked and Dead.
	Detail string
}

// The two schemes of a web target.
const (
	plain  = "http"
	secure = "https"
)

const (
	// WhyFragment is the detail of a link to a part of its own document.
	WhyFragment = "a fragment of the same document"
	// WhyReserved is the detail of a link to a name reserved for examples.
	WhyReserved = "a name reserved for examples"
	// WhyUnparsed is the detail of a link that is no address.
	WhyUnparsed = "does not parse"
	// WhyOutside is the detail of a path that leaves the tree.
	WhyOutside = "leaves the tree"
)

// Resolve says what a link points at. The link is written in the named file
// of the tree. base is the address of the file's base element, and empty for
// a file that has none.
func Resolve(file, base, link string) Target {
	dead := func(why string) Target {
		return Target{Kind: Dead, Link: link, Full: link, Detail: why}
	}

	address, err := url.Parse(link)
	if err != nil {
		return dead(WhyUnparsed)
	}

	address, start := from(file, base, address)

	switch {
	// net/url gives a scheme in lower case.
	case address.Scheme != "" && address.Scheme != plain && address.Scheme != secure:
		return Target{Kind: NotAsked, Link: link, Full: link, Detail: "the scheme " + address.Scheme}
	case address.Scheme != "" || address.Host != "":
		return web(address, dead)
	case !start.inTree:
		return dead(WhyOutside)
	case address.Path == "" && address.RawQuery == "" && start.self == file:
		return Target{Kind: NotAsked, Link: link, Full: link, Detail: WhyFragment}
	}

	name := start.self

	if address.Path != "" {
		var inTree bool
		if name, inTree = within(start.directory, address.Path); !inTree {
			return dead(WhyOutside)
		}
	}

	full := name

	if address.RawQuery != "" || address.ForceQuery {
		full += "?" + address.RawQuery
	}

	if address.Fragment != "" {
		full += "#" + address.EscapedFragment()
	}

	return Target{Kind: Tree, Link: name, Full: full}
}

// origin is what a relative link starts from.
type origin struct {
	// self is what a link with no path points at, and directory what a
	// relative path starts from: names in the tree.
	self, directory string
	// inTree is false when the file's base element left the tree.
	inTree bool
}

// from returns what a relative link starts from: the file and its directory,
// or what the file's base element names in their place. A base on the web is
// applied to the address at once.
func from(file, base string, address *url.URL) (*url.URL, origin) {
	start := origin{self: file, directory: path.Dir(file), inTree: true}

	against, err := url.Parse(base)
	if err != nil || base == "" {
		return address, start
	}

	switch {
	case against.Scheme != "" || against.Host != "":
		address = against.ResolveReference(address)
	case against.Path != "":
		start.self, start.inTree = within(start.directory, against.Path)
		start.directory = path.Dir(start.self)
		// A base that ends with a slash names a directory, and a name in
		// the tree does not keep the slash.
		if strings.HasSuffix(against.Path, "/") {
			start.directory = start.self
		}
	}

	return address, start
}

// web returns the target of an http or https address, or of one that names a
// host and no scheme, which is read as https.
func web(address *url.URL, dead func(string) Target) Target {
	host := strings.ToLower(address.Hostname())
	if host == "" {
		return dead(WhyUnparsed)
	}

	// net/url takes any text between the slashes and the last colon for a
	// host: one that holds a colon is an IPv6 address, or no host at all.
	if _, err := netip.ParseAddr(host); err != nil && strings.Contains(host, ":") {
		return dead(WhyUnparsed)
	}

	normal := *address
	if normal.Scheme == "" {
		normal.Scheme = secure
	}

	port := address.Port()
	if (normal.Scheme == plain && port == "80") || (normal.Scheme == secure && port == "443") {
		port = ""
	}

	switch {
	case port != "":
		normal.Host = net.JoinHostPort(host, port)
	case strings.Contains(host, ":"):
		normal.Host = "[" + host + "]"
	default:
		normal.Host = host
	}

	full := normal.String()

	normal.Fragment, normal.RawFragment = "", ""
	target := Target{Kind: Web, Link: normal.String(), Full: full}

	if reserved(host) {
		target.Kind, target.Detail = NotAsked, WhyReserved
	}

	return target
}

// reserved tells whether a host's name is one of those kept for examples and
// tests, which no link is written to be followed to.
func reserved(host string) bool {
	switch host {
	case "example.com", "example.net", "example.org":
		return true
	}

	for _, under := range []string{".example", ".test", ".invalid"} {
		if strings.HasSuffix(host, under) {
			return true
		}
	}

	return false
}

// within returns the name in the tree of a path written from a directory of
// it: from the tree's root when the path starts with a slash, from the
// directory otherwise. It reports false for a path that leaves the tree.
func within(directory, written string) (string, bool) {
	name := path.Join(directory, written)
	if strings.HasPrefix(written, "/") {
		name = path.Clean(strings.TrimLeft(written, "/"))
	}

	return name, name != ".." && !strings.HasPrefix(name, "../")
}
