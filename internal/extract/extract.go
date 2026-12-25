// Package extract finds the links a Markdown or an HTML document writes.
package extract

import (
	"bytes"
	"sort"
)

// Link is one link as its document writes it, and the line it is written on.
type Link struct {
	Text string
	Line int
}

// lines tells the line of an offset in a document.
type lines []int

func index(src []byte) lines {
	starts := lines{0}

	for offset := 0; ; offset++ {
		next := bytes.IndexByte(src[offset:], '\n')
		if next < 0 {
			return starts
		}

		offset += next
		starts = append(starts, offset+1)
	}
}

// at returns the line, from 1, that holds the offset.
func (l lines) at(offset int) int {
	return sort.SearchInts(l, offset+1)
}
