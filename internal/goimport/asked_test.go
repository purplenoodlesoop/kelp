package goimport

import (
	"testing"

	"kelp/internal/types"
)

// TestAnswersHold: an answer holds in another run and from the cache, and not
// when a verdict in it changes, though every type stays the same.
func TestAnswersHold(t *testing.T) {
	cache := t.TempDir()
	alone := func() *Real { return newReal(t, fixtureDir(t), cache) }
	first := alone()
	asked := NewAsked(func() Importer { return first })
	if !asked.Answers().None() {
		t.Error("something was asked before anybody asked")
	}
	asked.Member(purityPkg, "ReadExported")
	asked.Member(purityPkg, "Generic")
	asked.Member("slices", "Sort")
	asked.Member(purityPkg, "NoSuchThing")
	asked.ListSelectors(Named("net/netip", "Addr"))
	answers := asked.Answers()
	if len(answers.Digests) != 5 || answers.Unwritten {
		t.Fatalf("recorded %+v", answers)
	}
	if !answers.Hold(alone()) {
		t.Error("the same Go side gives other answers")
	}
	both := NewReal(Config{Dir: fixtureDir(t), Env: testEnv(), CacheDir: cache, Program: []string{purityPkg, "example.com/fixture/writer"}})
	if answers.Hold(both) {
		t.Error("a package now assigns the variable, and the verdict on what reads it holds")
	}
}

// TestAnswersOfForm: what the form of a type tells is no question to Go.
func TestAnswersOfForm(t *testing.T) {
	asked := NewAsked(func() Importer { return &Fake{} })
	channel := types.GoType{Kind: types.GoChanType, Elem: &types.GoType{Kind: types.GoKelpType, Kelp: types.Int}}
	asked.IsInterface(channel)
	asked.Underlying(channel)
	asked.Number(channel)
	asked.ListSelectors(channel)
	if a := asked.Answers(); !a.None() {
		t.Errorf("recorded %+v", a)
	}
	asked.IsInterface(Named("net/http", "Handler"))
	if asked.Answers().None() {
		t.Error("whether a type of a package is an interface is for the package to say")
	}
}

// TestUnwrittenQuestion: a type of Kelp in a question cannot be asked for again.
func TestUnwrittenQuestion(t *testing.T) {
	asked := NewAsked(func() Importer { return &Fake{} })
	asked.Plan(types.GoType{Kind: types.GoSliceType, Elem: &types.GoType{Kind: types.GoKelpType, Kelp: types.Int}}, true)
	if a := asked.Answers(); a.None() || a.Hold(&Fake{}) {
		t.Errorf("%+v holds", a)
	}
}
