package check

import (
	"strings"
	"testing"

	"kelp/internal/iface"
	"kelp/internal/syntax"
)

// TestRoundsEnd: a body that is not solved in as many rounds as are allowed is
// an internal error at its place.
func TestRoundsEnd(t *testing.T) {
	loadStd()
	src := "Int one() {\n  1\n}\n\nString two() {\n  show = (x) -> x ++ \"!\"\n  show(\"two\")\n}\n"
	m, ds := syntax.Parse("Main.kelp", []byte(src))
	if len(ds) > 0 {
		t.Fatal(ds)
	}
	for _, rounds := range []int{0, maxRounds} {
		c := newChecker(&Config{Module: "Main", Deps: iface.Of(copyDeps(stdIface)), Go: fakeGo()}, m)
		c.rounds = rounds
		c.declare()
		c.checkBodies()
		n := 0
		for _, d := range c.sortedDiags() {
			if d.Code == codeBug {
				n++
				if !strings.Contains(d.Message, "in 0 rounds") || d.Span.Start.Line == 0 {
					t.Errorf("%v at %v", d.Message, d.Span)
				}
			}
		}
		if rounds == maxRounds && n != 0 || rounds == 0 && n != 1 {
			t.Errorf("%d rounds: %d internal errors", rounds, n)
		}
	}
}
