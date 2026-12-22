package rt

import (
	"math/rand/v2"
	"slices"
	"sync"
	"testing"
)

func (c *Cells[A]) all() []A { return c.copy(c.n, c.n) }

// TestCells: every version of an array keeps its values whatever happens to
// the versions made from it, also when the last reference to one is given to
// SetOwned.
func TestCells(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for _, n := range []int{6, 8, 24, 32, 48, 64, 96, 512, 768, 1024, 3072, 40960} {
		type version struct {
			cells *Cells[int]
			model []int
		}
		start := make([]int, n)
		for i := range start {
			start[i] = i
		}
		versions := []version{{flatCells(slices.Clone(start)), start}}
		check := func(v version) {
			t.Helper()
			if !slices.Equal(v.cells.all(), v.model) {
				t.Fatalf("n = %d: a version changed", n)
			}
		}
		for step := range 3000 {
			at := r.IntN(len(versions))
			v := versions[at]
			i, x := r.IntN(n), r.IntN(1000)
			if v.cells.get(i) != v.model[i] {
				t.Fatalf("n = %d: get(%d) = %d, want %d", n, i, v.cells.get(i), v.model[i])
			}
			if n > 5000 && step > 200 {
				break
			}
			next := version{model: slices.Clone(v.model)}
			next.model[i] = x
			if r.IntN(3) == 0 {
				// Owned: the old version is given up.
				next.cells = v.cells.SetOwned(i, x)
				for range r.IntN(2*n/leafSize + 1) {
					i := r.IntN(n)
					next.cells = next.cells.SetOwned(i, step)
					next.model[i] = step
				}
				versions[at] = next
			} else {
				next.cells = v.cells.set(i, x)
				if len(versions) < 12 {
					versions = append(versions, next)
				} else {
					versions[r.IntN(len(versions))] = next
				}
			}
			check(next)
		}
		for _, v := range versions {
			check(v)
		}
	}
}

// SetOwned on an array just taken from a shared one copies a path, not the
// whole, and a long run of them ends up changing one slice in place.
func TestSetOwnedCost(t *testing.T) {
	shared := flatCells(make([]int64, 1<<16))
	if n := testing.AllocsPerRun(50, func() { shared.set(5, 1).SetOwned(9, 1).SetOwned(700, 1) }); n > 18 {
		t.Errorf("three replacements in a shared array make %v allocations", n)
	}
	c := shared.set(5, 1)
	for i := range 1 << 13 {
		c = c.SetOwned(i, 1)
	}
	if n := testing.AllocsPerRun(100, func() { c = c.SetOwned(77, 2) }); n != 0 {
		t.Errorf("an owned replacement makes %v allocations", n)
	}
	if shared.get(5) != 0 || shared.get(77) != 0 {
		t.Error("the shared array changed")
	}
}

// Tasks may read and extend one version at the same time (run with -race).
func TestCellsInTasks(t *testing.T) {
	c := flatCells(make([]int64, 1024))
	var wg sync.WaitGroup
	for g := range int64(8) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			mine := c
			for i := range 1024 {
				mine = mine.set(i, g)
			}
			once := N_Std_Map__remember(c, func() int64 { return g })
			for i := range 1024 {
				if mine.get(i) != g || c.get(i) != 0 {
					t.Error("a version changed")
					return
				}
			}
			if N_Std_Map__remember(c, func() int64 { return -1 }) != once {
				t.Error("two results are remembered")
			}
		}()
	}
	wg.Wait()
}

func TestProbeFindsEverySlot(t *testing.T) {
	for _, count := range []int{0, 5, 6, 23, 24, 47, 48, 5000} {
		keys := make([]int64, count)
		for i := range keys {
			keys[i] = int64(i)
		}
		hash := func(k int64) int64 { return k % 7 } // long runs
		if count > 100 {
			hash = func(k int64) int64 { return N_Std_Prelude__intHash(k, 3) }
		}
		d := N_Std_Map__distinct(keys, hash, func(a, b int64) bool { return a == b })
		flat, tree := d.F0, d.F0
		if flat.n > smallCells {
			tree = &Cells[int64]{n: flat.n}
			tree.root.Store(flat.tree())
		}
		if len(d.F2) != count || count > room(flat.n) {
			t.Fatalf("%d keys: %d found, %d slots", count, len(d.F2), flat.n)
		}
		for _, slots := range []*Cells[int64]{flat, tree, N_Std_Map__grow(tree, int64(4*flat.n))} {
			for _, k := range keys {
				s := N_Std_Map__probe(slots, hash(k))
				for N_Std_Map__position(slots, s) != k {
					if N_Std_Map__position(slots, s) < 0 {
						t.Fatalf("%d keys: %d is not found", count, k)
					}
					s = N_Std_Map__probeAfter(slots, hash(k), s)
				}
			}
		}
	}
}
