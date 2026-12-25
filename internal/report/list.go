// Package report prints what a run found.
package report

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.farcloser.world/anchorite/internal/config"
	"go.farcloser.world/anchorite/internal/resolve"
)

// Format is how a report is written.
type Format string

const (
	// Text is the report a person reads.
	Text Format = "text"
	// JSON is the report a program reads.
	JSON Format = "json"
)

// schema is raised when a field of a JSON report changes meaning or goes.
const schema = 1

// Place is one place a link is written, and what the link resolves to there.
type Place struct {
	File    string
	Line    int
	Written string
	Target  resolve.Target
	// Excluded is the pattern that takes the link out, when one does.
	Excluded *config.Pattern
}

// Listing is what a run would ask.
type Listing struct {
	// Places is every place a link is written, in the report's order.
	Places []Place
	// Files is the number of files read.
	Files int
	// Unused is the exclusions that took no link out.
	Unused []config.Pattern
}

type place struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	Written string `json:"written"`
}

type link struct {
	Link    string  `json:"link"`
	Kind    string  `json:"kind"`
	Detail  string  `json:"detail,omitempty"`
	Pattern string  `json:"pattern,omitempty"`
	Config  string  `json:"config,omitempty"`
	Places  []place `json:"places"`
}

type note struct {
	Exclude string `json:"exclude"`
	Config  string `json:"config"`
}

type count struct {
	Written  int `json:"written"`
	Files    int `json:"files"`
	Distinct int `json:"distinct"`
	Web      int `json:"web"`
	Tree     int `json:"tree"`
	Excluded int `json:"excluded"`
	NotAsked int `json:"not_asked"`
	Dead     int `json:"dead"`
}

type listed struct {
	Schema int    `json:"schema"`
	Links  []link `json:"links"`
	Notes  []note `json:"notes"`
	Count  count  `json:"count"`
}

const (
	kindWeb      = "web"
	kindTree     = "tree"
	kindExcluded = "excluded"
	kindNotAsked = "not asked"
	kindDead     = "dead"
)

// List writes what a run would ask: every place a link is written with what
// the link resolves to there, each exclusion that took no link out, and the
// counts.
func List(out io.Writer, format Format, listing Listing) error {
	document := gather(listing)

	if format == JSON {
		return encoded(out, document)
	}

	var text []byte

	for _, written := range listing.Places {
		entry := describe(written)
		text = fmt.Appendf(text, "%s:%d: %s: %s",
			plainly(written.File), written.Line, plainly(written.Target.Full), entry.Kind)

		switch {
		case entry.Pattern != "":
			text = fmt.Appendf(text, ": '%s' (%s)", plainly(entry.Pattern), plainly(entry.Config))
		case entry.Detail != "":
			text = fmt.Appendf(text, ": %s", entry.Detail)
		}

		text = append(text, '\n')
	}

	text = noted(text, document.Notes)

	counted := document.Count
	text = fmt.Appendf(text,
		"%s in %s, %d distinct: %d web, %d tree, %d excluded, %d not asked, %d dead\n",
		number(counted.Written, "link"), number(counted.Files, "file"), counted.Distinct,
		counted.Web, counted.Tree, counted.Excluded, counted.NotAsked, counted.Dead,
	)

	return written(out, text)
}

// encoded writes a report for a program.
func encoded(out io.Writer, document any) error {
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")

	if err := encoder.Encode(document); err != nil {
		return fmt.Errorf("writing the report: %w", err)
	}

	return nil
}

// noted adds the notes to the lines of a report, and the empty line that
// parts the lines from the counts.
func noted(text []byte, notes []note) []byte {
	for _, unused := range notes {
		text = fmt.Appendf(text, "note: exclude '%s' matches no link (%s)\n",
			plainly(unused.Exclude), plainly(unused.Config))
	}

	if len(text) > 0 {
		text = append(text, '\n')
	}

	return text
}

func written(out io.Writer, text []byte) error {
	if _, err := out.Write(text); err != nil {
		return fmt.Errorf("writing the report: %w", err)
	}

	return nil
}

// plainly is a text that is not the report's own, a name or a link, as a
// line of the text report writes it: a control character in it would end the
// line or reach the terminal, and is written as its code. So is a byte that
// is no UTF-8.
func plainly(text string) string {
	if utf8.ValidString(text) && strings.IndexFunc(text, unicode.IsControl) < 0 {
		return text
	}

	var out strings.Builder

	for rest := text; rest != ""; {
		char, size := utf8.DecodeRuneInString(rest)

		switch {
		case char == utf8.RuneError && size == 1:
			// A byte that is no UTF-8 is a control character to a terminal
			// that reads another encoding.
			fmt.Fprintf(&out, `\x%02x`, rest[0])
		case unicode.IsControl(char):
			fmt.Fprintf(&out, `\x%02x`, char)
		default:
			out.WriteString(rest[:size])
		}

		rest = rest[size:]
	}

	return out.String()
}

// Complain says what went wrong on a line of its own, with the names in it
// written as the text report writes them.
func Complain(out io.Writer, err error) {
	// Nothing is left to tell a failure to write this to.
	_, _ = fmt.Fprintf(out, "anchorite: %s\n", plainly(err.Error()))
}

func unused(patterns []config.Pattern) []note {
	notes := []note{}

	for _, pattern := range patterns {
		notes = append(notes, note{Exclude: pattern.Expression.String(), Config: pattern.File})
	}

	return notes
}

func number(of int, what string) string {
	if of == 1 {
		return "1 " + what
	}

	return fmt.Sprintf("%d %ss", of, what)
}

// describe says what a link is at one place, without the place.
func describe(written Place) link {
	if written.Excluded != nil {
		return link{
			// An exclusion is searched for in the link with its query and its
			// fragment, so two links that are one target can part here.
			Link: written.Target.Full, Kind: kindExcluded,
			Pattern: written.Excluded.Expression.String(), Config: written.Excluded.File,
		}
	}

	kind := kindDead

	switch written.Target.Kind {
	case resolve.Web:
		kind = kindWeb
	case resolve.Tree:
		kind = kindTree
	case resolve.NotAsked:
		kind = kindNotAsked
	case resolve.Dead:
	}

	return link{Link: written.Target.Link, Kind: kind, Detail: written.Target.Detail}
}

// gather joins the places that write one link, and counts.
func gather(listing Listing) listed {
	document := listed{
		Schema: schema,
		Links:  []link{},
		Notes:  unused(listing.Unused),
		Count:  count{Written: len(listing.Places), Files: listing.Files},
	}

	type identity struct{ kind, link string }

	known := map[identity]int{}

	for _, written := range listing.Places {
		entry := describe(written)
		is := identity{kind: entry.Kind, link: entry.Link}

		position, seen := known[is]
		if !seen {
			position = len(document.Links)
			known[is] = position

			document.Links = append(document.Links, entry)

			switch entry.Kind {
			case kindWeb:
				document.Count.Web++
			case kindTree:
				document.Count.Tree++
			case kindExcluded:
				document.Count.Excluded++
			case kindNotAsked:
				document.Count.NotAsked++
			default:
				document.Count.Dead++
			}
		}

		document.Links[position].Places = append(
			document.Links[position].Places,
			place{File: written.File, Line: written.Line, Written: written.Written},
		)
	}

	document.Count.Distinct = len(document.Links)

	return document
}
