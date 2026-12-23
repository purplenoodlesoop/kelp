package check

import "kelp/internal/diag"

// maxRounds is far more than any body needs: each round of a loop that solves
// one decides something, and a body of thousands of lines has some hundreds of
// things to decide.
const maxRounds = 100_000

// again reports whether a loop that solves b may go on after n rounds. Each
// round decides something, so all of them end; a mistake in that is a bug that
// is reported with its place, and not a check that never ends.
func (c *checker) again(b *body, n int) bool {
	if n < c.rounds && !c.gaveUp {
		return true
	}
	if !c.gaveUp {
		c.gaveUp = true
		c.add(diag.Errorf(codeBug, c.placeOf(b), "internal compiler error: the types and effects here could not be worked out in %d rounds", n).
			WithNote("this is a bug in the compiler, not in your program; please report it with the program"))
	}
	return false
}

// placeOf is the definition of a body, or a call in it where it is a method of
// an instance.
func (c *checker) placeOf(b *body) diag.Span {
	switch {
	case b.owner != nil:
		return b.owner.span
	case len(b.pending) > 0:
		return b.pending[0].at
	case len(b.wanted) > 0:
		return b.wanted[0].span
	}
	return diag.Span{File: c.file}
}
