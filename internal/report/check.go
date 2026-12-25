package report

import (
	"fmt"
	"io"
	"time"

	"go.farcloser.world/anchorite/internal/ask"
	"go.farcloser.world/anchorite/internal/config"
	"go.farcloser.world/anchorite/internal/judge"
	"go.farcloser.world/anchorite/internal/resolve"
)

// Result is one place a link is written, and what a run found for the link.
type Result struct {
	Place

	// Skipped says that the link points at a host and the run asked none.
	Skipped bool
	// Reply is the answer, for a link that has one.
	Reply   ask.Reply
	Outcome judge.Outcome
}

// Checking is what a run found.
type Checking struct {
	// Results is every place a link is written, in the report's order.
	Results []Result
	// Files is the number of files read.
	Files int
	// Unused is the exclusions that took no link out.
	Unused []config.Pattern
	// Offline says that the run asked no host.
	Offline bool
	// Base is the short id of the commit the run was given as its base.
	Base string
}

// request is one request made for a link.
type request struct {
	At     string `json:"at"`
	URL    string `json:"url"`
	Status int    `json:"status,omitempty"`
	Detail string `json:"detail,omitempty"`
}

type checkedLink struct {
	Link   string  `json:"link"`
	Places []place `json:"places"`
	// Answer is one of the four, and Unasked why a link has none.
	Answer  string `json:"answer,omitempty"`
	Unasked string `json:"unasked,omitempty"`
	Detail  string `json:"detail,omitempty"`
	Pattern string `json:"pattern,omitempty"`
	Config  string `json:"config,omitempty"`
	Outcome string `json:"outcome,omitempty"`
	// Asked is each request made for a link to the web.
	Asked []request `json:"asked,omitempty"`
}

type checkedCount struct {
	Written    int `json:"written"`
	Files      int `json:"files"`
	Distinct   int `json:"distinct"`
	Alive      int `json:"alive"`
	Dead       int `json:"dead"`
	Refused    int `json:"refused"`
	Unanswered int `json:"unanswered"`
	Excluded   int `json:"excluded"`
	NotAsked   int `json:"not_asked"`
	Skipped    int `json:"skipped"`
	Held       int `json:"held"`
	LetThrough int `json:"let_through"`
}

type checked struct {
	Schema int           `json:"schema"`
	Links  []checkedLink `json:"links"`
	Notes  []note        `json:"notes"`
	Count  checkedCount  `json:"count"`
}

const (
	skipped    = "skipped"
	held       = "held"
	letThrough = "let through"
)

// Check writes what a run found: a line for each place a dead, a refused or
// an unanswered link is written, each exclusion that took no link out, and
// the counts.
func Check(out io.Writer, format Format, checking Checking) error {
	document := judged(checking)

	if format == JSON {
		return encoded(out, document)
	}

	var text []byte

	for _, result := range checking.Results {
		if entry := found(result); entry.Answer != "" && entry.Answer != ask.Alive.String() {
			text = fmt.Appendf(text, "%s:%d: %s: %s: %s\n",
				plainly(result.File), result.Line, plainly(result.Written), entry.Answer, plainly(entry.Detail))

			if result.Outcome == judge.LetThrough {
				text = fmt.Appendf(text, "    %s: %s has this link already\n", letThrough, checking.Base)
			}
		}
	}

	text = noted(text, document.Notes)

	counted := document.Count
	text = fmt.Appendf(text,
		"%s in %s, %d distinct: %d alive, %d dead, %d refused, %d unanswered, %d excluded, %d not asked",
		number(counted.Written, "link"), number(counted.Files, "file"), counted.Distinct,
		counted.Alive, counted.Dead, counted.Refused, counted.Unanswered, counted.Excluded, counted.NotAsked,
	)

	if checking.Offline {
		text = fmt.Appendf(text, ", %d skipped", counted.Skipped)
	}

	text = fmt.Appendf(text, "\n%d held, %d let through\n", counted.Held, counted.LetThrough)

	return written(out, text)
}

// found says what a run found for a link at one place, without the place.
func found(result Result) checkedLink {
	switch {
	case result.Excluded != nil:
		return checkedLink{
			// As in a listing: two links that are one target can part here.
			Link: result.Target.Full, Unasked: kindExcluded,
			Pattern: result.Excluded.Expression.String(), Config: result.Excluded.File,
		}
	case result.Target.Kind == resolve.NotAsked:
		return checkedLink{Link: result.Target.Link, Unasked: kindNotAsked, Detail: result.Target.Detail}
	case result.Skipped:
		return checkedLink{Link: result.Target.Link, Unasked: skipped}
	}

	entry := checkedLink{
		Link: result.Target.Link, Answer: result.Reply.Answer.String(), Detail: result.Reply.Detail,
	}

	for _, one := range result.Reply.Asked {
		entry.Asked = append(entry.Asked, request{
			At: one.At.Format(time.RFC3339), URL: one.URL, Status: one.Status, Detail: one.Detail,
		})
	}

	switch result.Outcome {
	case judge.Held:
		entry.Outcome = held
	case judge.LetThrough:
		entry.Outcome = letThrough
	case judge.None:
	}

	return entry
}

// judged joins the places that write one link, and counts.
func judged(checking Checking) checked {
	document := checked{
		Schema: schema,
		Links:  []checkedLink{},
		Notes:  unused(checking.Unused),
		Count:  checkedCount{Written: len(checking.Results), Files: checking.Files},
	}

	type identity struct{ what, link string }

	known := map[identity]int{}

	for _, result := range checking.Results {
		entry := found(result)
		is := identity{what: entry.Answer + entry.Unasked, link: entry.Link}

		position, seen := known[is]
		if !seen {
			position = len(document.Links)
			known[is] = position

			document.Links = append(document.Links, entry)
			document.Count.add(entry)
		}

		document.Links[position].Places = append(
			document.Links[position].Places,
			place{File: result.File, Line: result.Line, Written: result.Written},
		)
	}

	document.Count.Distinct = len(document.Links)

	return document
}

// add counts one distinct link.
func (c *checkedCount) add(entry checkedLink) {
	switch entry.Answer + entry.Unasked {
	case ask.Alive.String():
		c.Alive++
	case ask.Dead.String():
		c.Dead++
	case ask.Refused.String():
		c.Refused++
	case ask.Unanswered.String():
		c.Unanswered++
	case kindExcluded:
		c.Excluded++
	case kindNotAsked:
		c.NotAsked++
	case skipped:
		c.Skipped++
	}

	switch entry.Outcome {
	case held:
		c.Held++
	case letThrough:
		c.LetThrough++
	}
}
