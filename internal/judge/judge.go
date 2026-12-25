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
)

// Of returns the outcome of an answer: a dead link is held.
func Of(answer ask.Answer) Outcome {
	if answer == ask.Dead {
		return Held
	}

	return None
}
