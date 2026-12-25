// Package ask gets the answer for a target: one of four, never two folded
// together.
package ask

import (
	"fmt"

	"go.farcloser.world/anchorite/internal/resolve"
	"go.farcloser.world/anchorite/internal/tree"
)

// Answer is what was learnt about a link.
type Answer uint8

const (
	// Alive is a link the tree has the file of.
	Alive Answer = iota + 1
	// Dead is a link the tree lacks the file of, or one that cannot be
	// followed.
	Dead
)

// Reply is the answer for one target, and what there is to say of it.
type Reply struct {
	Answer Answer
	Detail string
}

// WhyNoFile is the detail of a link into the tree to a name the tree lacks.
const WhyNoFile = "no such file in the tree"

// InTree answers for a target that is a file or a directory of the tree, by
// the tree's own names.
func InTree(files *tree.Tree, target resolve.Target) Reply {
	found := files.Find(target.Link)

	switch {
	case found.There:
		return Reply{Answer: Alive}
	case found.Cased != "":
		return Reply{Answer: Dead, Detail: fmt.Sprintf("%s (%s differs by case)", WhyNoFile, found.Cased)}
	case found.Repository != "":
		return Reply{
			Answer: Dead,
			Detail: fmt.Sprintf("%s (%s is a repository of its own)", WhyNoFile, found.Repository),
		}
	}

	return Reply{Answer: Dead, Detail: WhyNoFile}
}

// Unfollowed answers for a link that resolved to nothing a run can follow.
func Unfollowed(target resolve.Target) Reply {
	return Reply{Answer: Dead, Detail: target.Detail}
}
