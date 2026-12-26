package extract_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"go.farcloser.world/anchorite/internal/extract"
)

// seeds are the documents of the command's corpus.
func seeds(f *testing.F, pattern string) {
	f.Helper()

	documents, err := filepath.Glob(filepath.Join("..", "..", "cmd", "anchorite", "testdata", "corpus", pattern))
	if err != nil || len(documents) == 0 {
		f.Fatalf("no corpus: %v", err)
	}

	for _, name := range documents {
		content, err := os.ReadFile(name)
		if err != nil {
			f.Fatal(err)
		}

		f.Add(content)
	}
}

// placed holds every link to a line the document has, and the links to the
// order the document writes them in: a report goes by line.
func placed(t *testing.T, src []byte, links []extract.Link) {
	t.Helper()

	before, last := 1, bytes.Count(src, []byte("\n"))+1

	for _, link := range links {
		if link.Line < before || link.Line > last {
			t.Fatalf("%q is on line %d, after line %d, of a document of %d", link.Text, link.Line, before, last)
		}

		before = link.Line
	}
}

// Any bytes are a Markdown document: it is read without a panic, and each of
// its links is on one of its lines.
func FuzzMarkdown(f *testing.F) {
	seeds(f, "*.md")
	f.Add([]byte("[a](b)\r\n<a href=c>\n\n    [d](e)\n<!--"))
	f.Add([]byte("- <img srcset='a 1x,\n  b 2x'\n\n> <a\n> href=x>"))

	f.Fuzz(func(t *testing.T, src []byte) {
		placed(t, src, extract.Markdown(src))
	})
}

// Any bytes are an HTML document: it is read without a panic, each of its
// links is on one of its lines, and it has a base only when it says it has.
func FuzzHTML(f *testing.F) {
	seeds(f, "*.html")
	f.Add([]byte("<base href=x><a href=y><meta http-equiv=refresh content='0;url=z'>"))
	f.Add([]byte("<img srcset=', a 1x (b, c), d,e'><script><a href=f></script"))

	f.Fuzz(func(t *testing.T, src []byte) {
		links, base, based := extract.HTML(src)
		placed(t, src, links)

		if !based && base != "" {
			t.Fatalf("a base %q the document does not have", base)
		}
	})
}
