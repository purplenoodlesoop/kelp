package check

import (
	"kelp/internal/core"
	"kelp/internal/types"
)

// eachGoTest calls fn on the type tests in a pattern.
func eachGoTest(p core.Pattern, fn func(*core.PGoType)) {
	all := func(ps []core.Pattern) {
		for _, q := range ps {
			eachGoTest(q, fn)
		}
	}
	switch p := p.(type) {
	case *core.PGoType:
		if p.Value != nil {
			fn(p)
		}
	case *core.PCtor:
		all(p.Args)
	case *core.PTuple:
		all(p.Elems)
	case *core.PRecord:
		for _, f := range p.Fields {
			eachGoTest(f.Pat, fn)
		}
	case *core.PAs:
		eachGoTest(p.Pat, fn)
	case *core.POr:
		all(p.Alts)
	case *core.PArray:
		all(p.Elems)
	}
}

// tellGoInts settles what a test for Int finds in a match. An int in a Go any
// is an Int like any other (goimport.ValuePlan), unless the match has an arm
// for Go.Int, which then gets it wherever it stands. UInt64 and Go.UInt are
// the same.
func tellGoInts(arms []*core.Arm) {
	named := map[string]bool{}
	for _, a := range arms {
		eachGoTest(a.Pat, func(p *core.PGoType) {
			if p.Value.Go.Kind == types.GoBasicType {
				named[p.Value.Go.Basic] = true
			}
		})
	}
	for _, a := range arms {
		eachGoTest(a.Pat, func(p *core.PGoType) {
			v := p.Value
			if v.Conv == types.ConvIntFromGo && named["int"] || v.Conv == types.ConvUIntFromGo && named["uint"] {
				exact := *v
				exact.Conv = types.ConvNone
				p.Value = &exact
			}
		})
	}
}
