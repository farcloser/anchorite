package extract

import (
	"regexp"
	"sort"

	"github.com/yuin/goldmark/v2"
	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/extension"
	"github.com/yuin/goldmark/v2/parser"
	"github.com/yuin/goldmark/v2/text"
	"github.com/yuin/goldmark/v2/util"
)

// beforeLinkify is a priority goldmark's Linkify comes after: it would take
// `www.a.b/c@d.e` for a mail address.
const beforeLinkify = 500

// nothing matches no text: goldmark's Linkify is kept for the mail addresses
// alone, and bare reads the rest. Linkify searches for it wherever a word
// starts like an address: with no anchor each search reads to the end of
// the line.
var nothing = regexp.MustCompile(`\A[^\x00-\x{10FFFF}]`)

// entity matches what may be an entity, a name or a number.
var entity = regexp.MustCompile(`&#?[0-9A-Za-z]+;`)

// Markdown returns the links of a Markdown document, in the order it writes
// them. The document is read whole, as CommonMark with GitHub's tables and
// autolinks: what sits in code is no link, a reference is one where its label
// is defined, and the HTML it holds is read as HTML.
func Markdown(src []byte) []Link {
	where := index(src)
	reader := goldmark.New(
		goldmark.WithExtensions(
			extension.Table,
			extension.NewLinkify(extension.WithLinkifyURLRegexp(nothing), extension.WithLinkifyWWWRegexp(nothing)),
		),
		goldmark.WithParserOptions(parser.WithInlineParsers(util.Prioritized(bare{}, beforeLinkify))),
	).Parser()

	var links []Link

	// Walk's error is the visitor's, and this one returns none.
	_ = ast.Walk(reader.Parse(text.NewReader(src)), func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}

		line := where.at(max(position(node), 0))

		switch node := node.(type) {
		case *ast.Link:
			links = append(links, Link{Text: destination(node.Destination), Line: line})
		case *ast.Image:
			links = append(links, Link{Text: destination(node.Destination), Line: line})
		case *ast.AutoLink:
			links = append(links, Link{Text: autolink(src, node), Line: line})
		case *ast.RawHTML:
			links = append(links, embedded(src, where, pieces(node.Segments))...)
		case *ast.HTMLBlock:
			held := pieces(node.Lines())
			if node.HasClosure() {
				held = append(held, node.ClosureLine)
			}

			links = append(links, embedded(src, where, held)...)
		}

		return ast.WalkContinue, nil
	})

	return links
}

// destination is the address of a link or an image as GitHub reads it: an
// entity is the character it names, and then a backslash before punctuation
// is the punctuation. cmark reads them in that order, so `\&amp;` is `&`.
func destination(written []byte) string {
	return string(util.UnescapePunctuations(entities(written)))
}

// entities reads each entity of a text, once: what an entity names is not
// read again, so `&#38;amp;` is `&amp;`.
func entities(written []byte) []byte {
	return entity.ReplaceAllFunc(written, func(one []byte) []byte {
		return util.ResolveEntityNames(util.ResolveNumericReferences(one))
	})
}

// autolink is the address of an autolink. Between angle brackets an entity
// is read and a backslash is itself; an address written bare is as written.
func autolink(src []byte, node *ast.AutoLink) string {
	address := node.URL(src)

	switch _, asWritten := node.AttributeString(writtenBare); {
	case node.AutoLinkType == ast.AutoLinkEmail:
		return "mailto:" + string(address)
	case !asWritten:
		address = entities(address)
	}

	return string(address)
}

// position returns where a node starts in its document: its own position, or
// that of the nearest node around it that has one.
func position(node ast.Node) int {
	for ; node != nil; node = node.Parent() {
		if at := node.Pos(); at >= 0 {
			return at
		}
	}

	return -1
}

func pieces(segments *text.Segments) []text.Segment {
	if segments == nil {
		return nil
	}

	return segments.Sliced(0, segments.Len())
}

// embedded returns the links of the HTML a Markdown document holds in the
// given pieces of it, each on its line of the document.
func embedded(src []byte, where lines, held []text.Segment) []Link {
	var (
		joined []byte
		// starts[i] is where piece i begins in joined.
		starts []int
		links  []Link
	)

	for _, piece := range held {
		starts = append(starts, len(joined))
		joined = append(joined, src[piece.Start:piece.Stop]...)
	}

	line := func(offset int) int {
		piece := sort.SearchInts(starts, offset+1) - 1

		// A piece is one line of the document, or the end of one.
		return where.at(held[piece].Start)
	}

	scan(joined, line, func(tag string, link Link) {
		// A base element is a document's, and GitHub renders none of Markdown's.
		if tag != baseTag {
			links = append(links, link)
		}
	})

	return links
}
