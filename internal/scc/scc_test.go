package scc

import "testing"

func TestComponentsAndGrowth(t *testing.T) {
	// 0 and 1 call each other, 1 passing something larger; 2 calls itself with
	// what it got; 3 only calls 2.
	g := New(4)
	g.Add(0, 1, 0)
	g.Add(1, 0, 1)
	g.Add(2, 2, 0)
	g.Add(3, 2, 1)
	comp := g.Components()
	if comp[0] != comp[1] || comp[0] == comp[2] || comp[2] == comp[3] {
		t.Errorf("components %v", comp)
	}
	grow := g.Growing()
	for v, want := range []struct{ cyclic, growing bool }{{true, true}, {true, true}, {true, false}, {false, false}} {
		if g.Cyclic(v, comp) != want.cyclic || grow[v] != want.growing {
			t.Errorf("%d: cyclic %v, growing %v, want %v", v, g.Cyclic(v, comp), grow[v], want)
		}
	}
}
