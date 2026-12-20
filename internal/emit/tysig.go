package emit

// Signatures of top-level functions in the typed representation: the Go
// parameters a declaration takes, derived from its scheme, and the
// arguments a call passes.
//
// Go parameter order: the typed handlers of the closed effect labels (Go
// excluded) in row order, the *rt.Ctx of the row tail if there is one, the
// dictionaries in constraint order, the evidence of open record rows, then
// the value parameters.

import (
	"sort"
	"strings"

	"kelp/internal/types"
)

type tsig struct {
	scheme  *types.Scheme
	fn      *types.Func
	tparams []*types.Var
	labels  []types.Type
	tail    types.Type
	recs    []*types.Record
}

func (e *temitter) sigOf(sc *types.Scheme) *tsig {
	if sc == nil {
		e.fail("missing scheme")
	}
	s := &tsig{scheme: sc}
	for _, v := range sc.Vars {
		if isStar(v.Kind) {
			s.tparams = append(s.tparams, v)
		}
	}
	if f, ok := sc.Type.(*types.Func); ok {
		s.fn = f
		s.labels, s.tail = rowSplit(f.Effects)
	}
	seen := map[string]bool{}
	var walk func(t types.Type)
	walk = func(t types.Type) {
		switch t := types.Resolve(t).(type) {
		case *types.App:
			walk(t.Fun)
			walk(t.Arg)
		case *types.Func:
			for _, p := range t.Params {
				walk(p)
			}
			walk(t.Result)
		case *types.Tuple:
			for _, x := range t.Elems {
				walk(x)
			}
		case *types.Record:
			fs, tail := flatRecord(t)
			if tail != nil {
				if k := recordKey(t); !seen[k] {
					seen[k] = true
					s.recs = append(s.recs, t)
				}
			}
			for _, f := range fs {
				walk(f.Type)
			}
		}
	}
	walk(sc.Type)
	return s
}

// subst maps a scheme's variables to type arguments.
func (s *tsig) subst(args []types.Type) map[*types.Var]types.Type {
	m := map[*types.Var]types.Type{}
	for i, v := range s.scheme.Vars {
		if i < len(args) {
			m[v] = args[i]
		}
	}
	return m
}

// bindSig declares the type parameters and open record parameters of a
// declaration in env and returns the type parameter list and the Go
// parameters before the value parameters (handlers, context, dictionaries,
// evidence), together with the effect entries of the body.
func (e *temitter) bindSig(env *tenv, s *tsig, dictNames []string) (tps []string, hidden []string, eff *effEnv) {
	tps = env.bindParams(s.scheme.Vars)
	for i, r := range s.recs {
		p := "TR_" + itoa(i)
		tps = append(tps, p)
		env.recs[recordKey(r)] = &openRec{param: p, ev: map[string]string{}}
	}
	eff = &effEnv{ctx: "nil"}
	for i, l := range s.labels {
		q, _, _ := effectLabel(l)
		name := "TH_" + itoa(i)
		hidden = append(hidden, name+" "+e.handlerType(env, l))
		eff.entries = append(eff.entries, effEntry{effect: q, label: l, expr: name})
	}
	if s.tail != nil {
		hidden = append(hidden, "ctx *"+e.rt("Ctx"))
		eff.ctx = "ctx"
	}
	for i, c := range s.scheme.Constraints {
		name := "TD_" + itoa(i)
		if i < len(dictNames) {
			name = dictNames[i]
		}
		hidden = append(hidden, name+" "+e.dictType(env, c))
	}
	for i, r := range s.recs {
		or := env.recs[recordKey(r)]
		fs, _ := flatRecord(r)
		for _, f := range fs {
			name := "TE_" + itoa(i) + "_" + core_escape(f.Label)
			or.ev[f.Label] = name
			hidden = append(hidden, name+" "+e.rt("Field")+"["+or.param+", "+e.gt(env, f.Type)+"]")
		}
	}
	return tps, hidden, eff
}

// dictType is the Go type of a dictionary for constraint c.
func (e *temitter) dictType(env *tenv, c types.Constraint) string {
	info := e.classes[c.Class]
	if info == nil {
		e.fail("no descriptor for class %s", c.Class)
	}
	name := "*" + e.qual(c.Class.Module) + dictTypeName(c.Class)
	if isStar(info.Param.Kind) {
		return name + "[" + e.gt(env, c.Type) + "]"
	}
	return name
}

// callHidden returns the hidden arguments of a direct call of a
// declaration with signature s instantiated by sub, in f's scope: handlers,
// context, then the evidence (dictionaries are added by the caller).
func (f *tfn) callHandlers(s *tsig, sub map[*types.Var]types.Type) []string {
	var out []string
	for _, l := range s.labels {
		out = append(out, f.handler(types.Subst(l, sub)))
	}
	if s.tail != nil {
		out = append(out, f.ctxFor(types.Subst(s.tail, sub)))
	}
	return out
}

// ctxFor returns the context to pass for an (instantiated) row tail.
func (f *tfn) ctxFor(t types.Type) string {
	r, ok := types.Resolve(t).(*types.EffectRow)
	if !ok {
		if v, isVar := types.Resolve(t).(*types.Var); isVar && isEffectRow(v.Kind) {
			return f.fullCtx()
		}
		f.e.fail("row type argument %s is not a row", types.TypeString(t))
	}
	if rowNeedsCtx(r) {
		return f.fullCtx()
	}
	return "nil"
}

// callEvidence returns the evidence arguments for the open records of s.
func (f *tfn) callEvidence(s *tsig, sub map[*types.Var]types.Type) []string {
	var out []string
	for _, r := range s.recs {
		inst := types.Subst(r, sub).(*types.Record)
		fs, _ := flatRecord(r)
		for _, fl := range fs {
			out = append(out, f.evidence(inst, fl.Label))
		}
	}
	return out
}

// evidence returns the rt.Field evidence for label in record type r.
func (f *tfn) evidence(r *types.Record, label string) string {
	_, tail := flatRecord(r)
	if tail != nil {
		or := f.env.rec(recordKey(r))
		if or == nil || or.ev[label] == "" {
			f.e.fail("no evidence for field %s of %s", label, types.TypeString(r))
		}
		return or.ev[label]
	}
	rt := f.e.gt(f.env, r)
	var ft string
	fs, _ := flatRecord(r)
	for _, fl := range fs {
		if fl.Label == label {
			ft = f.e.gt(f.env, fl.Type)
		}
	}
	fld := fieldName(label)
	return f.e.rt("Field") + "[" + rt + ", " + ft + "]{Get: func(r " + rt + ") " + ft + " { return r." + fld + " }, " +
		"Set: func(r " + rt + ", v " + ft + ") " + rt + " { r." + fld + " = v; return r }}"
}

// callTypeArgs renders the Go type arguments of a call: the kind *
// variables, then the open records, instantiated.
func (f *tfn) callTypeArgs(s *tsig, sub map[*types.Var]types.Type) string {
	var as []string
	for _, v := range s.tparams {
		t, ok := sub[v]
		if !ok {
			f.e.fail("missing type argument for %s", v.Name)
		}
		as = append(as, f.e.gt(f.env, t))
	}
	for _, r := range s.recs {
		as = append(as, f.e.gt(f.env, types.Subst(r, sub)))
	}
	return typeArgList(as)
}

func sortedLabels(fs []types.Field) []string {
	out := make([]string, len(fs))
	for i, x := range fs {
		out[i] = x.Label
	}
	sort.Strings(out)
	return out
}

func joinArgs(parts ...[]string) string {
	var all []string
	for _, p := range parts {
		all = append(all, p...)
	}
	return strings.Join(all, ", ")
}
