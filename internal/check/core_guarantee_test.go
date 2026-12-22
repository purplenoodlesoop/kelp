package check

import (
	"fmt"
	"testing"

	"kelp/internal/core"
	"kelp/internal/iface"
	"kelp/internal/types"
)

// assertCoreComplete checks what a typed emitter relies on in a module's
// core (doc/typed-representation.md, section 11): every instantiation site
// carries type arguments of the right number, fully zonked, with row
// arguments in row form; and every variant type, effect and class of
// another module that the core mentions is in the module's foreign tables.
func assertCoreComplete(t *testing.T, m *core.Module, deps map[string]*iface.Interface) {
	t.Helper()
	data := map[types.QName]*types.DataInfo{}
	effects := map[types.QName]*types.EffectInfo{}
	classes := map[types.QName]*types.ClassInfo{}
	instances := map[types.InstanceID]*types.InstanceInfo{}
	schemes := map[types.QName]*types.Scheme{}
	allData := map[types.QName]*types.DataInfo{}
	allEffects := map[types.QName]bool{}
	for _, i := range deps {
		for _, d := range i.Data {
			allData[d.Name] = d
		}
		for _, e := range i.Effects {
			allEffects[e.Name] = true
		}
		for _, in := range i.Instances {
			instances[in.ID] = in
		}
		for _, v := range i.Values {
			schemes[types.QName{Module: i.Module, Name: v.Name}] = v.Scheme
		}
	}
	for _, d := range append(append([]*types.DataInfo(nil), m.Data...), m.ForeignData...) {
		data[d.Name] = d
	}
	for _, e := range append(append([]*types.EffectInfo(nil), m.Effects...), m.ForeignEffects...) {
		effects[e.Name] = e
	}
	for _, cl := range m.Classes {
		classes[cl.Info.Name] = cl.Info
	}
	for _, cl := range m.ForeignClasses {
		classes[cl.Name] = cl
	}
	for _, in := range m.Instances {
		instances[in.Info.ID] = in.Info
	}
	for _, d := range m.Defs {
		schemes[d.Name] = d.Scheme
	}
	for _, d := range m.ForeignData {
		if d.Name.Module == m.Name || d.Builtin {
			t.Errorf("%s: foreign data %s is local or built-in", m.Name, d.Name)
		}
	}

	var mentioned func(where string, ty types.Type)
	mentioned = func(where string, ty types.Type) {
		switch ty := types.Resolve(ty).(type) {
		case *types.Con:
			if ty.Name.Module == m.Name {
				return
			}
			if d := allData[ty.Name]; d != nil && !d.Builtin && data[ty.Name] == nil {
				t.Errorf("%s: %s mentions %s, missing from ForeignData", m.Name, where, ty.Name)
			}
			if allEffects[ty.Name] && effects[ty.Name] == nil {
				t.Errorf("%s: %s mentions effect %s, missing from ForeignEffects", m.Name, where, ty.Name)
			}
		case *types.App:
			mentioned(where, ty.Fun)
			mentioned(where, ty.Arg)
		case *types.Func:
			for _, p := range ty.Params {
				mentioned(where, p)
			}
			mentioned(where, ty.Result)
			mentioned(where, ty.Effects)
		case *types.Tuple:
			for _, e := range ty.Elems {
				mentioned(where, e)
			}
		case *types.Record:
			for _, f := range ty.Fields {
				mentioned(where, f.Type)
			}
		case *types.EffectRow:
			if ty != nil {
				for _, l := range ty.Labels {
					mentioned(where, l)
				}
			}
		}
	}
	targs := func(where string, ts []types.Type, want int) {
		if len(ts) != want {
			t.Errorf("%s: %s has %d type arguments, want %d", m.Name, where, len(ts), want)
		}
		for _, ty := range ts {
			if ty == nil || hasMetaNode(ty) || types.ContainsError(ty) {
				t.Errorf("%s: %s has an unzonked type argument %v", m.Name, where, ty)
				continue
			}
			if v, ok := ty.(*types.Var); ok && v.Kind == types.KEffectRow {
				t.Errorf("%s: %s has a bare row variable %s as type argument", m.Name, where, v.Name)
			}
			mentioned(where, ty)
		}
	}
	visit := func(n any) {
		switch n := n.(type) {
		case core.Expr:
			mentioned(fmt.Sprintf("%T", n), core.TypeOf(n))
		case core.Pattern:
			mentioned(fmt.Sprintf("%T", n), core.TypeOf(n))
		}
		switch n := n.(type) {
		case *core.Global:
			if sc := schemes[n.Name]; sc != nil {
				targs("global "+n.Name.String(), n.TypeArgs, len(sc.Vars))
			} else if n.Name == types.JoinStrings {
				// Private, and mentioned by the compiler itself.
				targs("string interpolation", n.TypeArgs, 0)
			} else if n.Name.Module == m.Name || deps[n.Name.Module] != nil {
				t.Errorf("%s: no scheme for global %s", m.Name, n.Name)
			}
		case *core.Construct:
			if d := data[n.Data]; d != nil {
				targs("construct "+n.Ctor, n.TypeArgs, len(d.Params))
			} else {
				t.Errorf("%s: construct %s of %s without a data descriptor", m.Name, n.Ctor, n.Data)
			}
		case *core.PCtor:
			if d := data[n.Data]; d != nil {
				targs("pattern "+n.Ctor, n.TypeArgs, len(d.Params))
			} else {
				t.Errorf("%s: pattern %s of %s without a data descriptor", m.Name, n.Ctor, n.Data)
			}
		case *core.Perform:
			if e := effects[n.Effect]; e != nil {
				targs("perform "+n.Op, n.TypeArgs, len(e.Params)+len(e.Ops[n.Index].Vars))
			} else {
				t.Errorf("%s: perform of %s without an effect descriptor", m.Name, n.Effect)
			}
		case *core.Handler:
			if e := effects[n.Effect]; e != nil {
				targs("handler "+n.Effect.String(), n.TypeArgs, len(e.Params))
			} else {
				t.Errorf("%s: handler of %s without an effect descriptor", m.Name, n.Effect)
			}
		case *core.Method:
			if cl := classes[n.Class]; cl != nil {
				targs("method "+n.Name, n.TypeArgs, len(cl.Methods[n.Index].Scheme.Vars))
			} else {
				t.Errorf("%s: method of %s without a class descriptor", m.Name, n.Class)
			}
		case *core.DictInst:
			if in := instances[n.ID]; in != nil {
				targs("instance "+n.ID.String(), n.TypeArgs, len(in.Vars))
			}
			if classes[n.ID.Class] == nil {
				t.Errorf("%s: dictionary of %s without a class descriptor", m.Name, n.ID.Class)
			}
		case *core.DictKnown:
			if classes[types.KnownClass] == nil {
				t.Errorf("%s: a label without the descriptor of Known", m.Name)
			}
		case *core.DictSuper:
			if classes[n.Class] == nil {
				t.Errorf("%s: superclass projection from %s without a class descriptor", m.Name, n.Class)
			}
		}
	}
	w := &metaWalker{t: t, bad: func(string, types.Type) {}, visit: visit}
	for _, d := range m.Defs {
		w.def(d)
		mentioned("def "+d.Name.String(), d.Scheme.Type)
	}
	for _, cl := range m.Classes {
		for _, d := range cl.Defaults {
			w.def(d)
		}
	}
	for _, in := range m.Instances {
		for _, d := range in.Supers {
			w.dict(d)
		}
		if v := in.Derived; v != nil {
			w.dict(v.Dict)
			w.expr(v.To)
			w.expr(v.From)
		}
		for _, mi := range in.Methods {
			w.expr(mi.Body)
		}
	}
}

// hasMetaNode reports whether t contains a *types.Meta node at all, solved
// or not: core types must be zonked, not merely resolvable.
func hasMetaNode(t types.Type) bool {
	switch t := t.(type) {
	case *types.Meta:
		return true
	case *types.App:
		return hasMetaNode(t.Fun) || hasMetaNode(t.Arg)
	case *types.Func:
		for _, p := range t.Params {
			if hasMetaNode(p) {
				return true
			}
		}
		return hasMetaNode(t.Result) || (t.Effects != nil && hasMetaNode(t.Effects))
	case *types.Tuple:
		for _, e := range t.Elems {
			if hasMetaNode(e) {
				return true
			}
		}
	case *types.Record:
		for _, f := range t.Fields {
			if hasMetaNode(f.Type) {
				return true
			}
		}
	case *types.EffectRow:
		if t == nil {
			return false
		}
		for _, l := range t.Labels {
			if hasMetaNode(l) {
				return true
			}
		}
		return t.Tail != nil && hasMetaNode(t.Tail)
	}
	return false
}
