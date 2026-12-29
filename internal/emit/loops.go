package emit

// Tail calls (SPEC.md section 6): a call in tail position of a function to
// itself, or among functions that call each other in tail position, does not
// grow the stack.
//
// Functions that tail-call each other form a group, compiled in one of three
// ways:
//
//   - a function that calls only itself, at its own type variables, is a loop
//     that assigns its parameters;
//   - a group without Go type parameters is one Go function holding every
//     body, a loop around a switch on which of them runs;
//   - a group with Go type parameters, whose calls may instantiate them
//     anew, returns the next call to a loop outside (rt.Next).
//
// A local function that calls itself is a loop in the same way as the first.
// One that is in a cycle with
// top-level functions is lifted into their group (lift.go). Calls through
// function values and dictionaries reach an unknown function
// and are ordinary Go calls.

import (
	"strings"

	"kelp/internal/core"
	"kelp/internal/scc"
	"kelp/internal/types"
)

type groupMode int

const (
	modeLoop groupMode = iota
	modeSwitch
	modeBounce
)

type group struct {
	mode    groupMode
	members []*fundef
	name    string // modeSwitch: the Go function
	state   string // modeSwitch: the variable selecting the body
}

// jumpIdent is the Go function of a member of a modeBounce group.
func jumpIdent(ident string) string { return "J_" + ident }

// localLoop is a local function compiled as a loop.
type localLoop struct {
	v    *core.Var
	vars []string
}

// eachTailCall calls fn on every call in tail position of x.
func (e *emitter) eachTailCall(x core.Expr, fn func(*core.Call)) {
	switch x := e.early(x).(type) {
	case *core.Block:
		e.eachTailCall(x.Result, fn)
	case *core.If:
		e.eachTailCall(x.Then, fn)
		e.eachTailCall(x.Else, fn)
	case *core.Match:
		for _, a := range x.Arms {
			e.eachTailCall(a.Body, fn)
		}
	case *core.BoolOp:
		if x.Op != core.Not {
			e.eachTailCall(x.Y, fn)
		}
	case *core.Catch:
		e.eachTailCall(x.Body, fn)
		walkExpr(x.Body, func(y core.Expr) {
			if exit, ok := y.(*core.Exit); ok && exit.ID == x.ID {
				e.eachTailCall(exit.Value, fn)
			}
		})
	case *core.Handle:
		if x.Return != nil {
			e.eachTailCall(x.Return.Body, fn)
		}
		for _, hd := range x.Effects {
			for _, c := range hd.Clauses {
				walkExpr(c.Body, func(y core.Expr) {
					if a, ok := y.(*core.Abort); ok && a.Handle == x.ID {
						e.eachTailCall(a.Value, fn)
					}
				})
			}
		}
	case *core.Call:
		fn(x)
	}
}

// keyOf names the function of this module that x refers to, or "".
func (e *emitter) keyOf(x core.Expr) string {
	if app, ok := x.(*core.DictApp); ok {
		x = app.Fn
	}
	switch x := x.(type) {
	case *core.Local:
		if l := e.lifted[x.Var]; l != nil && l.fd != nil {
			return l.fd.key
		}
	case *core.Global:
		return globalKey(x.Name)
	case *core.Method:
		if di, ok := x.Dict.(*core.DictInst); ok {
			return methodKey(di.ID, x.Name)
		}
	}
	return ""
}

// tailTarget returns the function a call in tail position of f jumps to if
// both are in one group: its result must need no conversion.
func (f *tfn) tailTarget(c *core.Call) *callee {
	if f.fd == nil {
		return nil
	}
	to := f.e.byKey[f.e.keyOf(c.Fn)]
	if to == nil || to.grp != f.fd.grp {
		return nil
	}
	t := f.resolve(c.Fn)
	if t == nil || t.fd == nil || f.e.conv("x", t.result(), f.view(c)) != "x" {
		return nil
	}
	return t
}

// jumps reports whether a tail call in f may be a jump.
func (f *tfn) jumps() bool { return f.loop != nil || f.fd != nil && f.fd.grp != nil }

func (f *tfn) hasJump(x core.Expr) bool {
	found := false
	f.e.eachTailCall(x, func(c *core.Call) {
		if l, ok := c.Fn.(*core.Local); ok && f.loop != nil && l.Var == f.loop.v {
			found = true
		}
		if f.jumps() && f.tailTarget(c) != nil {
			found = true
		}
	})
	return found
}

// findGroups decides which functions of the module are compiled together.
func (e *emitter) findGroups() {
	g := scc.New(len(e.funs))
	plain := map[*fundef]bool{} // every tail call to itself is at its own variables
	for i, fd := range e.funs {
		if fd.dflt != nil {
			continue
		}
		env := newEnv(nil)
		env.bind(fd.sig.vars, fd.erased)
		env.bindKeys(fd.sig.vars, fd.sig.keyed, fd.where)
		f := &tfn{e: e, env: rigidEnv(env), fd: fd}
		plain[fd] = true
		e.eachTailCall(fd.body, func(c *core.Call) {
			t := f.tailTarget(c)
			if t == nil {
				return
			}
			g.Add(i, t.fd.index, 0)
			if t.fd == fd && !ownVars(fd, t) {
				plain[fd] = false
			}
		})
	}
	comp := g.Components()
	groups := map[int]*group{}
	for i, fd := range e.funs {
		if !g.Cyclic(i, comp) {
			continue
		}
		gr := groups[comp[i]]
		if gr == nil {
			gr = &group{}
			groups[comp[i]] = gr
		}
		gr.members = append(gr.members, fd)
	}
	for _, gr := range groups {
		if len(gr.members) == 1 && plain[gr.members[0]] {
			gr.mode = modeLoop
			continue
		}
		gr.mode = modeSwitch
		for _, fd := range gr.members {
			for i, v := range fd.sig.vars {
				if isStar(v.Kind) && !fd.erased[i] {
					gr.mode = modeBounce
				}
			}
		}
	}
	for i, fd := range e.funs {
		if g.Cyclic(i, comp) {
			fd.grp = groups[comp[i]]
		}
	}
}

// ownVars reports whether c instantiates fd at its own type variables, so
// that everything but the Kelp arguments stays the same.
func ownVars(fd *fundef, c *callee) bool {
	for _, v := range fd.sig.vars {
		switch a := types.Resolve(c.sub[v]).(type) {
		case *types.Var:
			if a != v {
				return false
			}
		case *types.EffectRow:
			if len(a.Labels) != 0 || a.Tail == nil || types.Resolve(a.Tail) != types.Type(v) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// jump compiles a tail call as a jump if it is one.
func (f *tfn) jump(b *block, c *core.Call) bool {
	if l, ok := c.Fn.(*core.Local); ok && f.loop != nil && l.Var == f.loop.v {
		ft := core.TypeOf(c.Fn).(*types.Func)
		f.assign(b, f.loop.vars, codes(f.args(b, c.Args, ft.Params, f.env)))
		f.add(b, "continue")
		return true
	}
	if !f.jumps() {
		return false
	}
	t := f.tailTarget(c)
	if t == nil {
		return false
	}
	args := f.calleeArgs(b, t, c.Args)
	switch {
	case f.fd.grp.mode != modeSwitch && t.fd == f.fd && ownVars(f.fd, t):
		f.assign(b, f.fd.vars, codes(args))
	case f.fd.grp.mode == modeSwitch:
		f.assign(b, t.fd.vars, append(f.hidden(t), codes(args)...))
		if len(f.fd.grp.members) > 1 && t.fd != f.fd {
			f.add(b, f.fd.grp.state+" = "+itoa(t.fd.slot))
		}
	default:
		for i := range args {
			args[i] = f.atom(b, args[i])
		}
		res := f.e.gv(f.view(c))
		next := f.e.rt("Next") + "[" + res + "]"
		f.add(b, "return *new("+res+"), func() ("+res+", "+next+") {\nreturn "+jumpIdent(t.name)+"("+
			strings.Join(append(f.hidden(t), codes(args)...), ", ")+")\n}")
		return true
	}
	f.add(b, "continue")
	return true
}

// assign sets variables to values at once, leaving out those that keep
// theirs.
func (f *tfn) assign(b *block, vars, values []string) {
	var l, r []string
	for i := range vars {
		if vars[i] != values[i] {
			l, r = append(l, vars[i]), append(r, values[i])
		}
	}
	if len(l) > 0 {
		f.add(b, strings.Join(l, ", ")+" = "+strings.Join(r, ", "))
	}
}
