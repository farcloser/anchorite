package extract

import (
	"bytes"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/parser"
	"github.com/yuin/goldmark/v2/text"
)

const (
	plain       = "http"
	secure      = "https"
	afterScheme = "://"
	www         = "www."
	// opening is what may come before `www.`, with a space.
	opening = "*_~("
	// writtenBare marks the autolink of an address written bare.
	writtenBare = "bare"
	// As many labels as this, and an underscore in the last two is let through.
	manyLabels = 10
)

// bare reads the addresses a Markdown text writes with nothing around them,
// by the rules of cmark-gfm's autolink extension: goldmark's own Linkify
// starts fewer of them and ends them elsewhere.
type bare struct{}

// Trigger names where an address may start: the colon of a scheme, and what
// may come before `www.`. goldmark gives as a space the start of a line and
// what follows another inline, a `*` or a `_` of emphasis among them, and
// gives no parser the character a backslash escapes.
func (bare) Trigger() []byte {
	return []byte{':', ' ', '~', '(', '\\'}
}

// Parse returns the address written at the reader's position, or nil.
func (bare) Parse(parent ast.Node, block text.Reader, context parser.Context) ast.Node {
	if context.IsInLinkLabel() {
		return nil
	}

	line, segment := block.PeekLine()
	// Of a CR LF, goldmark leaves the `\r` on the line above a table.
	line = bytes.TrimSuffix(line, []byte{'\r'})

	if len(line) == 0 {
		return nil
	}

	switch line[0] {
	case ':':
		return withScheme(block, line, segment)
	case '\\':
		return escaped(block, line, segment)
	}

	return withWWW(parent, block, line, segment)
}

// escaped reads the character a backslash escapes before `www.` as the text
// it is, so that the address after it is read next.
func escaped(block text.Reader, line []byte, segment text.Segment) ast.Node {
	const pair = 2

	if len(line) < pair || !bytes.HasPrefix(line[pair:], []byte(www)) {
		return nil
	}

	block.Advance(pair)

	return ast.NewText(
		text.NewSingleLineValueFromIndex(text.NewIndex(segment.Start+1, segment.Start+pair), block.Decoder()),
	)
}

// withScheme reads `http://…` or `https://…` from the colon the line starts
// with: the scheme is the letters written just before it.
func withScheme(block text.Reader, line []byte, segment text.Segment) ast.Node {
	if !bytes.HasPrefix(line, []byte(afterScheme)) || !hostCharacter(line[len(afterScheme):]) {
		return nil
	}

	source := block.Source()
	start := segment.Start

	for start > 0 && letter(source[start-1]) {
		start--
	}

	scheme := source[start:segment.Start]
	if !bytes.EqualFold(scheme, []byte(plain)) && !bytes.EqualFold(scheme, []byte(secure)) {
		return nil
	}

	host := domain(line[len(afterScheme):], true)
	if host == 0 {
		return nil
	}

	end := whole(line, len(afterScheme)+host)
	block.Advance(end)

	written := text.NewSingleLineValueFromIndex(text.NewIndex(start, segment.Start+end), text.IdentityDecoder)

	return address(written, written)
}

// withWWW reads `www.…` at the start of the line, or after the one character
// that may come before it.
func withWWW(parent ast.Node, block text.Reader, line []byte, segment text.Segment) ast.Node {
	before := 0
	if blank(line[0]) || strings.IndexByte("~(", line[0]) >= 0 {
		before = 1
	}

	written := line[before:]
	if !bytes.HasPrefix(written, []byte(www)) || before == 0 && !opens(parent, block, segment.Start) {
		return nil
	}

	host := domain(written, false)
	if host == 0 {
		return nil
	}

	end := whole(written, host)
	block.Advance(before + end)

	start := segment.Start + before

	return address(
		text.NewSingleLineValueFromString(plain+afterScheme+string(written[:end]), text.IdentityDecoder),
		text.NewSingleLineValueFromIndex(text.NewIndex(start, start+end), text.IdentityDecoder),
	)
}

// address is the autolink of an address written bare: where it points, and
// what the document writes of it.
func address(destination, written text.SingleLineValue) ast.Node {
	link := ast.NewAutoLink(destination, written, ast.WithAutoLinkText(written))
	link.SetAttribute(writtenBare, text.MultiLineValue{})

	return link
}

// opens says whether `www.` starts an address at the reader's position in
// the document: where a line of the text starts, or after a space, a
// `*`, a `_`, a `~` or a `(`. cmark-gfm looks at the byte before, whatever
// wrote it: the end of a code span or of a link is none of these.
func opens(parent ast.Node, block text.Reader, position int) bool {
	if strings.ContainsRune(" \t\n\v\f\r"+opening, block.PrecedingCharacter()) {
		return true
	}

	around, isBlock := parent.(ast.BlockNode)
	if !isBlock {
		return false
	}

	// A line of a quote may start right after its mark.
	lines := around.Source()
	line := sort.Search(len(lines), func(line int) bool { return lines[line].Start >= position })

	return line < len(lines) && lines[line].Start == position
}

// domain returns how many bytes of data are a host's name, or 0 when it is
// none: one with an underscore in either of its last two labels, or, unless
// short, one with no dot. The first byte is the caller's to judge, and the
// last one is not looked at: cmark-gfm's check_domain, as it is.
func domain(data []byte, short bool) int {
	var dots, underscoresBefore, underscoresLast int

	scanned := 1

scan:
	for ; scanned < len(data)-1; scanned++ {
		if data[scanned] == '\\' && scanned < len(data)-2 {
			scanned++
		}

		switch {
		case data[scanned] == '_':
			underscoresLast++
		case data[scanned] == '.':
			underscoresBefore, underscoresLast = underscoresLast, 0
			dots++
		case data[scanned] != '-' && !hostCharacter(data[scanned:]):
			break scan
		}
	}

	if (underscoresBefore > 0 || underscoresLast > 0) && dots <= manyLabels {
		return 0
	}

	if short || dots > 0 {
		return scanned
	}

	return 0
}

// whole returns where the address that starts data ends, given where its
// host does: at a space or a `<`, less the punctuation that closes a
// sentence around it. cmark-gfm's autolink_delim, as it is.
func whole(data []byte, end int) int {
	for end < len(data) && !blank(data[end]) && data[end] != '<' {
		end++
	}

	opening := bytes.Count(data[:end], []byte{'('})
	closing := bytes.Count(data[:end], []byte{')'})

	for end > 0 {
		switch data[end-1] {
		case ')':
			if closing <= opening {
				return end
			}

			closing--
			end--
		case '?', '!', '.', ',', ':', '*', '_', '~', '\'', '"':
			end--
		case ';':
			end = beforeSemicolon(data, end)
		default:
			return end
		}
	}

	return end
}

// beforeSemicolon returns where data ends without the semicolon that is its
// last byte: an entity written last goes whole, `&amp;`, and of anything else
// the semicolon alone.
func beforeSemicolon(data []byte, end int) int {
	entity := end - 2
	for entity > 0 && letter(data[entity]) {
		entity--
	}

	if entity < end-2 && data[entity] == '&' {
		return entity
	}

	return end - 1
}

// hostCharacter says whether data starts with a character a host's name may
// hold: none that is a space or punctuation.
func hostCharacter(data []byte) bool {
	character, size := utf8.DecodeRune(data)
	if character == utf8.RuneError && size <= 1 {
		return false
	}

	// What C calls punctuation in ASCII, Unicode parts into punctuation and
	// symbols.
	if character < utf8.RuneSelf {
		return !strings.ContainsRune(" \t\n\f\r", character) && !unicode.IsPunct(character) &&
			!unicode.IsSymbol(character)
	}

	return !unicode.Is(unicode.Zs, character) && !unicode.IsPunct(character)
}

func letter(character byte) bool {
	return character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z'
}

func blank(character byte) bool {
	return character == ' ' || character >= '\t' && character <= '\r'
}
