// Package judge says what a run does with an answer.
package judge

import "go.farcloser.world/anchorite/internal/ask"

// Outcome is what a run does with a link.
type Outcome uint8

const (
	// None is the outcome of a link that needs nothing.
	None Outcome = iota
	// Held is the outcome of a link that fails the run.
	Held
	// LetThrough is the outcome of a link that would be held, and is not
	// because the base has it already.
	LetThrough
)

// Of returns the outcome of an answer. A dead link is held, whatever the
// base. A refused or an unanswered one is held unless the base has the link:
// the change did not bring it.
func Of(answer ask.Answer, inBase bool) Outcome {
	switch answer {
	case ask.Dead:
		return Held
	case ask.Refused, ask.Unanswered:
		if inBase {
			return LetThrough
		}

		return Held
	case ask.Alive:
	}

	return None
}
