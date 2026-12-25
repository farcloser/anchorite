package report

import (
	"fmt"
	"io"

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
	answerAlive = "alive"
	answerDead  = "dead"
	skipped     = "skipped"
	held        = "held"
)

// Check writes what a run found: a line for each place a link that is not
// alive is written, each exclusion that took no link out, and the counts.
func Check(out io.Writer, format Format, checking Checking) error {
	document := judged(checking)

	if format == JSON {
		return encoded(out, document)
	}

	var text []byte

	for _, result := range checking.Results {
		if entry := found(result); entry.Answer == answerDead {
			text = fmt.Appendf(text, "%s:%d: %s: %s: %s\n",
				plainly(result.File), result.Line, plainly(result.Written), entry.Answer, plainly(entry.Detail))
		}
	}

	text = noted(text, document.Notes)

	counted := document.Count
	text = fmt.Appendf(text,
		"%s in %s, %d distinct: %d alive, %d dead, %d refused, %d unanswered, %d excluded, %d not asked, %d skipped\n",
		number(counted.Written, "link"), number(counted.Files, "file"), counted.Distinct,
		counted.Alive, counted.Dead, counted.Refused, counted.Unanswered, counted.Excluded, counted.NotAsked,
		counted.Skipped,
	)
	text = fmt.Appendf(text, "%d held, %d let through\n", counted.Held, counted.LetThrough)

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

	entry := checkedLink{Link: result.Target.Link, Answer: answerAlive, Detail: result.Reply.Detail}

	if result.Reply.Answer == ask.Dead {
		entry.Answer = answerDead
	}

	if result.Outcome == judge.Held {
		entry.Outcome = held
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
	case answerAlive:
		c.Alive++
	case answerDead:
		c.Dead++
	case kindExcluded:
		c.Excluded++
	case kindNotAsked:
		c.NotAsked++
	case skipped:
		c.Skipped++
	}

	if entry.Outcome == held {
		c.Held++
	}
}
