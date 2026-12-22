package types

import (
	"fmt"
	"math/rand"
	"sort"
	"strings"
	"testing"
)

var (
	goLabel    = &Con{Name: GoEffect, Kind: KEffect}
	asyncLabel = &Con{Name: AsyncEffect, Kind: KEffect}
)

func row(tail Type, ls ...Type) *EffectRow { return &EffectRow{Labels: ls, Tail: tail} }

func TestCountedOnce(t *testing.T) {
	r := &Var{Name: "r", Kind: KEffectRow}
	for _, c := range []struct {
		r    *EffectRow
		want string
	}{
		{row(nil, goLabel, goLabel), "[Go]"},
		{row(row(nil, asyncLabel, goLabel), goLabel, asyncLabel), "[Async, Go]"},
		{row(row(r, goLabel), goLabel, users), "[Main.Users, Go, r]"},
		{row(nil, users, users), "[Main.Users, Main.Users]"},
		{row(nil, Apply(failC, Int), goLabel, Apply(failC, Int), goLabel), "[Fail<Int>, Fail<Int>, Go]"},
	} {
		if got := TypeString(Zonk(c.r)); got != c.want {
			t.Errorf("got %s, want %s", got, c.want)
		}
	}
	if !Equal(row(nil, goLabel, goLabel), row(nil, goLabel)) || Equal(row(nil, users, users), row(nil, users)) {
		t.Error("only Go and Async count once")
	}
	// Substituting a row that has Go for r in [Go, r] gives Go once.
	got := Subst(row(r, goLabel), map[*Var]Type{r: row(nil, goLabel, logEff)})
	if s := TypeString(Zonk(got)); s != "[Main.Log, Go]" {
		t.Errorf("substituted: %s", s)
	}
	s := &Supply{}
	for _, c := range []struct {
		sub, sup *EffectRow
		ok       bool
	}{
		{row(nil, goLabel, goLabel), row(nil, goLabel), true},
		{row(nil, users, users), row(nil, users), false},
		{row(r, goLabel), row(r), false}, // r need not have Go
		{row(r), row(r, goLabel), true},
		{row(r, goLabel), row(r, goLabel), true},
		{row(nil, goLabel), row(nil, asyncLabel), false},
	} {
		if err := s.SubRow(c.sub, c.sup); (err == nil) != c.ok {
			t.Errorf("%s in %s: %v", TypeString(c.sub), TypeString(c.sup), err)
		}
	}
	if err := s.Unify(row(r, goLabel), row(r)); err == nil {
		t.Error("[Go, r] is not r for an unknown r")
	}
	m := s.Meta(KEffectRow, 1)
	mustUnify(t, s, row(m, goLabel), row(m))
	if !hasEffect(Zonk(row(m)).(*EffectRow).Labels, goLabel) {
		t.Error("?a = [Go, ?a] gives ?a Go")
	}
}

// An inclusion that no finite row satisfies is an error, not a loop.
func TestEndlessRow(t *testing.T) {
	s := &Supply{}
	a, b := s.Meta(KEffectRow, 1), s.Meta(KEffectRow, 1)
	for range 100 {
		if s.SubRow(row(a, users), row(b)) != nil || s.SubRow(row(b), row(a)) != nil {
			return
		}
	}
	t.Error("[Users, ?a] in ?b and ?b in ?a was never rejected")
}

// rowProblem is a system of inclusions and equations over a few unknown
// rows, given by indices so that it can be built afresh for every order.
type rowProblem struct {
	vars  int
	rules []rowRule
}

type rowRule struct {
	equal  bool
	a, b   []Type
	at, bt int // tails: an unknown, or -1 for a closed row
}

func (p rowProblem) String() string {
	var b strings.Builder
	side := func(ls []Type, t int) string {
		var out []string
		for _, l := range ls {
			out = append(out, TypeString(l))
		}
		if t >= 0 {
			out = append(out, fmt.Sprintf("?%d", t))
		}
		return "[" + strings.Join(out, ", ") + "]"
	}
	for _, r := range p.rules {
		op := " in "
		if r.equal {
			op = " = "
		}
		b.WriteString(side(r.a, r.at) + op + side(r.b, r.bt) + "\n")
	}
	return b.String()
}

// solve solves the rules in the given order, the way the checker does, and
// returns the unknown rows with open tails closed; ok is false on an error.
func (p rowProblem) solve(t *testing.T, order []int) (solution []string, ok bool) {
	s := &Supply{}
	metas := make([]*Meta, p.vars)
	for i := range metas {
		metas[i] = s.Meta(KEffectRow, 1)
	}
	type inclusion struct{ sub, sup *EffectRow }
	var pending []inclusion
	s.Bound = func(sub, sup *EffectRow, _, _ Type) { pending = append(pending, inclusion{sub, sup}) }
	build := func(ls []Type, at int) *EffectRow {
		if at < 0 {
			return row(nil, ls...)
		}
		return row(metas[at], ls...)
	}
	for _, i := range order {
		r := p.rules[i]
		a, b := build(r.a, r.at), build(r.b, r.bt)
		if r.equal {
			if s.Unify(a, b) != nil {
				return nil, false
			}
			continue
		}
		if _, err := s.SubRowDeferred(a, b); err != nil {
			return nil, false
		}
		pending = append(pending, inclusion{a, b})
	}
	for progress := true; progress; {
		binds, n := s.Binds(), len(pending)
		for i := 0; i < len(pending); i++ {
			if s.SubRow(pending[i].sub, pending[i].sup) != nil {
				return nil, false
			}
		}
		progress = s.Binds() != binds || len(pending) != n
	}
	for _, m := range metas {
		for _, f := range FreeMetas(m) {
			f.Ref = &EffectRow{}
		}
	}
	for _, m := range metas {
		var ls []string
		for _, l := range Zonk(row(m)).(*EffectRow).Labels {
			ls = append(ls, TypeString(l))
		}
		sort.Strings(ls)
		solution = append(solution, strings.Join(ls, " "))
	}
	// The solution satisfies every rule.
	count := func(ls []Type, at int) map[string]int {
		n := map[string]int{}
		for _, l := range ZonkRow(build(ls, at)).Labels {
			n[TypeString(l)]++
		}
		return n
	}
	within := func(a, b map[string]int) bool {
		for l, n := range a {
			if n > b[l] {
				return false
			}
		}
		return true
	}
	for _, r := range p.rules {
		a, b := count(r.a, r.at), count(r.b, r.bt)
		if !within(a, b) || (r.equal && !within(b, a)) {
			t.Fatalf("the solution %q does not satisfy the rules:\n%s", solution, p)
		}
	}
	return solution, true
}

// TestRowsInAnyOrder: rows get the same solution, or none, whatever order
// their inclusions and equations are met in.
func TestRowsInAnyOrder(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	labels := []Type{goLabel, asyncLabel, users, logEff, Apply(failC, Int)}
	solved := 0
	for range 20000 {
		p := rowProblem{vars: 1 + rnd.Intn(4)}
		side := func() ([]Type, int) {
			var ls []Type
			for _, l := range labels {
				if rnd.Intn(4) == 0 {
					ls = append(ls, l)
				}
			}
			if rnd.Intn(3) > 0 {
				return ls, rnd.Intn(p.vars)
			}
			return ls, -1
		}
		for range 1 + rnd.Intn(5) {
			r := rowRule{equal: rnd.Intn(4) == 0}
			r.a, r.at = side()
			r.b, r.bt = side()
			p.rules = append(p.rules, r)
		}
		first, ok := p.solve(t, rnd.Perm(len(p.rules)))
		if ok {
			solved++
		}
		for range 6 {
			order := rnd.Perm(len(p.rules))
			again, okAgain := p.solve(t, order)
			if ok != okAgain || strings.Join(first, "|") != strings.Join(again, "|") {
				t.Fatalf("the order %v gives %q %v instead of %q %v:\n%s", order, again, okAgain, first, ok, p)
			}
		}
	}
	if solved < 2000 {
		t.Errorf("only %d problems had a solution", solved)
	}
}
