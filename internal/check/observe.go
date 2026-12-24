package check

import (
	"kelp/internal/core"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// Temporary, for tools/dots, which rewrites calls into calls with a dot once. It
// goes with that tool.

// CallSite is a call of a named function whose first argument could stand in
// front of a dot.
type CallSite struct {
	Module string
	Call   *syntax.Call
	Name   string // after the dot
	Status string // "ok", "several", or "none" when the dot does not reach it
	Others string // for "several"
	Of     string // the type of the first argument
}

var (
	OnCall    func(CallSite)
	OnPipe    func(module string, p *syntax.Pipe, text string, whole bool)
	OnChecked func(module string, m *core.Module)
)

func (c *checker) observe(x *ctx, e *syntax.Call, ent *valueEnt, out core.Expr) {
	for _, p := range c.pipes {
		if p.call == e {
			return
		}
	}
	if OnCall == nil || e.Dot != nil || len(e.Args) == 0 || e.Args[0].Name != nil || e.Spread != nil {
		return
	}
	call, ok := out.(*core.Call)
	if !ok {
		return
	}
	name := ent.q.Name
	if ent.kind == valMethod {
		name = ent.method.Name
	}
	at := *x
	subject := core.TypeOf(call.Args[0])
	x.b.late = append(x.b.late, func() {
		s := CallSite{Module: c.name, Call: e, Name: name, Status: "none", Of: c.show(subject)[0]}
		found := c.meanings(&at, types.Zonk(subject), name)
		for _, m := range found {
			if m.ent != nil && m.ent.key() == ent.key() {
				s.Status = "ok"
			}
		}
		if s.Status == "ok" && len(found) > 1 {
			s.Status = "several"
			for _, m := range found {
				if m.ent == nil {
					s.Others += " field"
				} else {
					s.Others += " " + c.writtenName(m.ent)
				}
			}
		}
		OnCall(s)
	})
}

// AllowTuples lets tuples have a JSON form, for programs that still use it.
func AllowTuples() { clear(noTuples) }

// AllowPipes lets a program use |>, whose new form OnPipe is told.
var AllowPipes = false
