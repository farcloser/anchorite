package extract

import (
	"bytes"
	"strings"

	"golang.org/x/net/html"
)

const (
	// space is HTML's ASCII whitespace.
	space      = " \t\n\f\r"
	baseTag    = "base"
	refreshTag = "meta"
)

// HTML returns the links of an HTML document, in the order it writes them,
// and the address of its base element when it has one.
func HTML(src []byte) (links []Link, base string, based bool) {
	where := index(src)

	scan(src, func(offset int) int { return where.at(offset) }, func(tag string, link Link) {
		if tag != baseTag {
			links = append(links, link)
		} else if !based {
			base, based = link.Text, true
		}
	})

	return links, base, based
}

// scan reads the tags of an HTML text and reports each address a tag links
// to, with the name of the tag.
func scan(src []byte, line func(offset int) int, found func(tag string, link Link)) {
	tokens := html.NewTokenizer(bytes.NewReader(src))

	for offset := 0; ; offset += len(tokens.Raw()) {
		kind := tokens.Next()
		if kind == html.ErrorToken {
			return
		}

		if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
			continue
		}

		name, more := tokens.TagName()
		tag := string(name)
		attributes := map[string]string{}

		for more {
			var key, value []byte

			key, value, more = tokens.TagAttr()
			attributes[string(key)] = string(value)
		}

		for _, address := range addresses(tag, attributes) {
			found(tag, Link{Text: read(address), Line: line(offset)})
		}

		// The tokenizer would give what a noscript holds as one text: it is
		// the HTML a reader with no scripts gets.
		if tag == "noscript" {
			tokens.NextIsNotRawText()
		}
	}
}

// read is an address as a browser reads the attribute that holds it: with
// no space or control character around it, and no tab or line break inside.
func read(address string) string {
	around := func(char rune) bool { return char <= ' ' }

	return strings.NewReplacer("\t", "", "\n", "", "\r", "").Replace(strings.TrimFunc(address, around))
}

// holding returns the attributes of an element that hold an address.
func holding(tag string) []string {
	switch tag {
	case "a", "area", "link", baseTag:
		return []string{"href"}
	case "img", "source":
		return []string{"src", "srcset"}
	case "script", "iframe", "audio", "video":
		return []string{"src"}
	case refreshTag:
		return []string{"content"}
	}

	return nil
}

// addresses returns what one element links to.
func addresses(tag string, attributes map[string]string) []string {
	switch tag {
	case "link":
		// A preconnect or a dns-prefetch names a host and no page.
		for relation := range strings.FieldsSeq(strings.ToLower(attributes["rel"])) {
			if relation == "preconnect" || relation == "dns-prefetch" {
				return nil
			}
		}
	case refreshTag:
		if !strings.EqualFold(strings.Trim(attributes["http-equiv"], space), "refresh") {
			return nil
		}
	}

	var written []string

	for _, key := range holding(tag) {
		value, has := attributes[key]

		switch {
		case !has:
		case key == "srcset":
			written = append(written, candidates(value)...)
		case key == "content":
			if address, names := refresh(value); names {
				written = append(written, address)
			}
		default:
			written = append(written, value)
		}
	}

	return written
}

// candidates returns every address of a srcset, which separates its
// candidates by commas and lets an address hold one.
func candidates(srcset string) []string {
	var found []string

	for {
		srcset = strings.TrimLeft(srcset, space+",")
		if srcset == "" {
			return found
		}

		end := strings.IndexAny(srcset, space)
		if end < 0 {
			end = len(srcset)
		}

		address := srcset[:end]
		srcset = srcset[end:]

		if trimmed := strings.TrimRight(address, ","); trimmed != address {
			// The commas that end an address end its candidate too.
			address = trimmed
		} else {
			srcset = afterDescriptors(srcset)
		}

		if address != "" {
			found = append(found, address)
		}
	}
}

// afterDescriptors skips a candidate's descriptors, up to the comma that ends
// them: one inside parentheses does not.
func afterDescriptors(srcset string) string {
	depth := 0

	for offset, char := range srcset {
		switch {
		case char == '(':
			depth++
		case char == ')' && depth > 0:
			depth--
		case char == ',' && depth == 0:
			return srcset[offset:]
		}
	}

	return ""
}

// refresh returns the address a meta refresh sends the reader to, when it
// names one: `5; url=/next`, with or without the `url=` and its quotes.
func refresh(content string) (string, bool) {
	content = strings.TrimLeft(content, space)

	after := strings.TrimLeft(content, "0123456789.")
	if after == content {
		return "", false
	}

	address := strings.TrimLeft(after, space)

	if strings.HasPrefix(address, ";") || strings.HasPrefix(address, ",") {
		address = strings.TrimLeft(address[1:], space)
	} else if address == after {
		return "", false
	}

	if len(address) >= len("url") && strings.EqualFold(address[:len("url")], "url") {
		if value, assigned := strings.CutPrefix(strings.TrimLeft(address[len("url"):], space), "="); assigned {
			address = strings.TrimLeft(value, space)
		}
	}

	if address != "" && (address[0] == '"' || address[0] == '\'') {
		quote := address[:1]
		address = address[1:]

		if end := strings.Index(address, quote); end >= 0 {
			address = address[:end]
		}
	}

	return address, address != ""
}
