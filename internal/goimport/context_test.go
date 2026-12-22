package goimport

import (
	"testing"

	"kelp/internal/types"
)

// The facts and the analysis count parameters as Go declares them, a plan
// without the context.
func TestReadOnlyAfterAContext(t *testing.T) {
	str := Slice(Basic("string"))
	o := (&Planner{}).Func("p", "Copy", types.GoSignature{Params: []types.GoType{Named("context", "Context"), str, str}})
	applyVerdict(o, verdict{ReadOnly: []int{0, 2}})
	if ps := o.Func.Params; !o.Func.Context || len(ps) != 2 || ps[0].ReadOnly || !ps[1].ReadOnly {
		t.Errorf("got %+v", ps)
	}
	// S ~[]E after a context is a slice as well.
	tp := []types.GoTypeParam{{Name: "S", Terms: []types.GoTerm{{Tilde: true, Type: str}}}}
	o = (&Planner{}).Generic("p", "Sort", tp, types.GoSignature{Params: []types.GoType{
		Named("context", "Context"), Basic("int"), {Kind: types.GoTypeParamType, Name: "S"}}})
	if ps := o.Func.Params; len(ps) != 2 || ps[0].Elem != nil || ps[1].Elem == nil {
		t.Errorf("got %+v", ps)
	}
}
