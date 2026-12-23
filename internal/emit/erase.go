package emit

// Type variables without a Go type parameter. Go rejects a set of generic
// declarations whose instantiations grow without end, which Kelp allows: a
// function that calls itself at (a, a), or a type that holds itself at
// (a, a). The variables on such a cycle are erased: values of them are boxed
// in an any inside the declaration, and converted where it is used.

import (
	"kelp/internal/core"
	"kelp/internal/scc"
	"kelp/internal/types"
)

// varGraph records which type variables instantiate which: a node per
// variable of a declaration, an edge of weight 0 where one variable is
// instantiated to another and of weight 1 where it is instantiated to a type
// that contains it.
type varGraph struct {
	g     *scc.Graph
	first map[string]int          // declaration -> node of its variable 0
	vars  map[string][]*types.Var // declaration -> variables
	n     int
}

func newVarGraph() *varGraph {
	return &varGraph{first: map[string]int{}, vars: map[string][]*types.Var{}}
}

func (g *varGraph) decl(key string, vs []*types.Var) {
	g.first[key], g.vars[key] = g.n, vs
	g.n += len(vs)
}

func (g *varGraph) seal() { g.g = scc.New(g.n) }

// use records that the declaration from mentions to instantiated at args.
func (g *varGraph) use(from, to string, args []types.Type) {
	target, ok := g.first[to]
	if !ok {
		return
	}
	for j, v := range g.vars[to] {
		if j >= len(args) || !isStar(v.Kind) {
			continue
		}
		arg := types.Resolve(args[j])
		for i, own := range g.vars[from] {
			if arg == types.Type(own) {
				g.g.Add(g.first[from]+i, target+j, 0)
				continue
			}
			for _, fv := range types.FreeVars(arg) {
				if fv == own {
					g.g.Add(g.first[from]+i, target+j, 1)
				}
			}
		}
	}
}

// erased returns, per declaration, which of its variables are erased.
func (g *varGraph) erased() map[string][]bool {
	bad := g.g.Growing()
	out := map[string][]bool{}
	for key, vs := range g.vars {
		out[key] = bad[g.first[key] : g.first[key]+len(vs)]
	}
	return out
}

// viewParts are the parameters of the view types (SPEC.md section 8) that
// hold what is nested in a view. They are erased as well: the Go type of a
// view would otherwise repeat the types of all parts at every level.
var viewParts = map[types.QName][]int{
	types.ViewRecord:   {1},
	types.ViewField:    {2},
	types.ViewVariants: {1},
	types.ViewCase:     {1, 2},
}

// erasedData decides the erased parameters of every known declared type.
func (e *emitter) erasedData(names []types.QName) map[types.QName][]bool {
	g := newVarGraph()
	for _, q := range names {
		g.decl(q.String(), e.data[q].Params)
	}
	g.seal()
	for _, q := range names {
		for _, c := range e.data[q].Ctors {
			for _, f := range c.Fields {
				walkApps(f, func(c types.QName, args []types.Type) { g.use(q.String(), c.String(), args) })
			}
		}
	}
	byKey := g.erased()
	out := map[types.QName][]bool{}
	for _, q := range names {
		out[q] = byKey[q.String()]
		for _, i := range viewParts[q] {
			if i < len(out[q]) {
				out[q][i] = true
			}
		}
	}
	return out
}

// walkApps calls fn for every constructor application in t.
func walkApps(t types.Type, fn func(types.QName, []types.Type)) {
	switch t := types.Resolve(t).(type) {
	case *types.Con, *types.App:
		head, args := types.Spine(t)
		if c, ok := head.(*types.Con); ok {
			fn(c.Name, args)
		}
		for _, a := range args {
			walkApps(a, fn)
		}
	case *types.Each:
		walkApps(t.Fun, fn)
		walkApps(t.Of, fn)
	case *types.Func:
		for _, p := range t.Params {
			walkApps(p, fn)
		}
		walkApps(t.Result, fn)
		walkApps(t.Effects, fn)
	case *types.Tuple:
		for _, x := range t.Elems {
			walkApps(x, fn)
		}
	case *types.Record:
		for _, f := range t.Fields {
			walkApps(f.Type, fn)
		}
	case *types.EffectRow:
		if t == nil {
			return
		}
		for _, l := range t.Labels {
			walkApps(l, fn)
		}
	}
}

// eraseFuncs decides the erased variables of the module's functions and
// instances.
func (e *emitter) eraseFuncs() {
	g := newVarGraph()
	for _, fd := range e.funs {
		g.decl(fd.key, fd.sig.vars)
	}
	for _, in := range e.m.Instances {
		g.decl(instKey(in.Info.ID), in.Info.Vars)
	}
	g.seal()
	var useDict func(from string, d core.Dict)
	useDict = func(from string, d core.Dict) {
		switch d := d.(type) {
		case *core.DictInst:
			g.use(from, instKey(d.ID), d.TypeArgs)
			for _, a := range d.Args {
				useDict(from, a)
			}
		case *core.DictSuper:
			useDict(from, d.Of)
		}
	}
	for _, fd := range e.funs {
		if fd.dflt != nil {
			g.use(fd.key, instKey(fd.dflt.in.Info.ID), varTypes(fd.dflt.in.Info.Vars))
			g.use(fd.key, defaultKey(fd.dflt.class.Name, fd.dflt.method.Name), fd.dflt.targs)
			continue
		}
		walkExpr(fd.body, func(x core.Expr) {
			switch x := x.(type) {
			case *core.Local:
				if l := e.lifted[x.Var]; l != nil {
					g.use(fd.key, l.fd.key, varTypes(l.fd.sig.vars))
				}
			case *core.Global:
				g.use(fd.key, globalKey(x.Name), x.TypeArgs)
			case *core.DictApp:
				for _, d := range x.Dicts {
					useDict(fd.key, d)
				}
			case *core.Method:
				useDict(fd.key, x.Dict)
				if di, ok := x.Dict.(*core.DictInst); ok {
					g.use(fd.key, methodKey(di.ID, x.Name), append(append([]types.Type(nil), di.TypeArgs...), x.TypeArgs...))
				}
			}
		})
	}
	for _, in := range e.m.Instances {
		key := instKey(in.Info.ID)
		if v := in.Derived; v != nil {
			useDict(key, v.Dict)
		}
		for _, m := range in.Methods {
			g.use(key, methodKey(in.Info.ID, m.Name), varTypes(in.Info.Vars))
		}
		for _, d := range in.Supers {
			useDict(key, d)
		}
	}
	erased := g.erased()
	for _, fd := range e.funs {
		fd.erased = erased[fd.key]
	}
	for _, in := range e.m.Instances {
		e.instErased[in.Info.ID] = erased[instKey(in.Info.ID)]
	}
}

func varTypes(vs []*types.Var) []types.Type {
	out := make([]types.Type, len(vs))
	for i, v := range vs {
		out[i] = v
	}
	return out
}

func anyOf(bs []bool) bool {
	for _, b := range bs {
		if b {
			return true
		}
	}
	return false
}

// Keys of the module's declarations.
func globalKey(q types.QName) string { return "V:" + q.String() }
func instKey(id types.InstanceID) string {
	return "I:" + id.String()
}
func methodKey(id types.InstanceID, method string) string { return instKey(id) + "#" + method }
func defaultKey(class types.QName, method string) string {
	return globalKey(types.QName{Module: class.Module, Name: core.DefaultMethodName(class.Name, method)})
}
