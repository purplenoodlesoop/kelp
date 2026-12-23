package emit

// Runtime identities of effect labels (SPEC.md section 7, "Several effects
// of one name"). A context finds a handler by its effect and the Kelp types it
// is for. Go types cannot stand for those: Array<String> and Go.Slice<String>
// are both []string, Char and Int32 may meet, and boxed forms are all any. So
// a label is identified by text, a constant where its types are known.
//
// A generic function that puts a handler into a context for Fail<e> needs the
// text of e, and receives it as a hidden string parameter. Only variables
// whose identity can matter outside the function have one: those that occur
// in an effect label somewhere in the function's type, looking into declared
// types and into the classes it requires, and those under a higher-kinded
// variable, which may stand for a type with such a label. The others get a
// text of their own, as nothing outside can tell what they stand for.

import (
	"sort"
	"strings"

	"kelp/internal/core"
	"kelp/internal/types"
)

// keyMark says how much of the identity of a variable matters.
type keyMark uint8

const (
	keyNone keyMark = iota
	keyType         // the text of its type
	// keyFields: an Each takes its fields, Fail<Each<Option, row>>. The key has
	// the texts of the fields too, since the label outside is that of a record.
	keyFields
)

// keyWalk finds the variables whose identity matters.
type keyWalk struct {
	e     *emitter
	found map[*types.Var]keyMark
}

func (w *keyWalk) walk(t types.Type, label keyMark) {
	if t == nil {
		return
	}
	in := min(label, keyType)
	switch t := types.Resolve(t).(type) {
	case *types.Var:
		w.found[t] = max(w.found[t], label)
	case *types.App:
		head, args := types.Spine(t)
		switch h := head.(type) {
		case *types.Con:
			keyed := w.e.dataKeyed[h.Name]
			for i, a := range args {
				k := in
				if i < len(keyed) {
					k = max(k, keyed[i])
				}
				w.walk(a, k)
			}
		case *types.Var:
			w.walk(h, in)
			for _, a := range args {
				w.walk(a, keyType)
			}
		}
	case *types.Each:
		w.walk(t.Fun, in)
		k := in
		switch h, args := types.Spine(t.Fun); h := h.(type) {
		case *types.Con:
			if keyed := w.e.dataKeyed[h.Name]; len(args) < len(keyed) {
				k = max(k, keyed[len(args)])
			}
		default:
			k = keyType
		}
		if k != keyNone {
			k = keyFields
		}
		w.walk(t.Of, k)
	case *types.Func:
		for _, p := range t.Params {
			w.walk(p, in)
		}
		w.walk(t.Result, in)
		w.walk(t.Effects, in)
	case *types.Tuple:
		for _, x := range t.Elems {
			w.walk(x, in)
		}
	case *types.Record:
		for _, f := range t.Fields {
			w.walk(f.Type, in)
		}
	case *types.EffectRow:
		if t == nil {
			return
		}
		for _, l := range t.Labels {
			_, args := types.Spine(l)
			for _, a := range args {
				w.walk(a, keyType)
			}
		}
		w.walk(t.Tail, in)
	}
}

// keyVars returns the variables of a declaration whose identity matters,
// given its types and requirements.
func (e *emitter) keyVars(cons []types.Constraint, ts ...types.Type) map[*types.Var]keyMark {
	w := &keyWalk{e: e, found: map[*types.Var]keyMark{}}
	for _, c := range cons {
		w.walk(c.Type, e.labelled(c.Class))
	}
	for _, t := range ts {
		w.walk(t, keyNone)
	}
	return w.found
}

// labelled says whether a method of the class, or of a superclass, has
// an effect label that mentions the class parameter.
func (e *emitter) labelled(q types.QName) keyMark {
	if l, ok := e.classLabelled[q]; ok {
		return l
	}
	e.classLabelled[q] = keyNone // while a method requires the class itself
	info := e.classOf(q)
	out := keyNone
	for _, s := range info.Supers {
		out = max(out, e.labelled(s.Class))
	}
	for _, m := range info.Methods {
		out = max(out, e.keyVars(m.Scheme.Constraints, m.Scheme.Type)[info.Param])
	}
	e.classLabelled[q] = out
	return out
}

// computeDataKeys decides which parameters of the declared types occur in
// an effect label of a field, directly or through other types.
func (e *emitter) computeDataKeys() {
	for changed := true; changed; {
		changed = false
		for q, d := range e.data {
			var fields []types.Type
			for _, c := range d.Ctors {
				fields = append(fields, c.Fields...)
			}
			found := e.keyVars(nil, fields...)
			keyed := make([]keyMark, len(d.Params))
			before := e.dataKeyed[q]
			for i, p := range d.Params {
				keyed[i] = found[p]
				if i < len(before) {
					keyed[i] = max(keyed[i], before[i])
				}
				if keyed[i] != keyNone && (i >= len(before) || keyed[i] > before[i]) {
					changed = true
				}
			}
			e.dataKeyed[q] = keyed
		}
	}
}

// methodKeys marks the variables of a method's own that have a key.
func (e *emitter) methodKeys(mi *types.MethodInfo) []keyMark {
	return markVars(mi.Scheme.Vars, e.keyVars(mi.Scheme.Constraints, mi.Scheme.Type))
}

func (e *emitter) opKeys(op *types.OpInfo) []keyMark {
	return markVars(op.Vars, e.keyVars(nil, &types.Func{Params: op.Params, Result: op.Result}))
}

// instKeyed says which keys the type variables of an instance have: all the same,
// decided from what every module knows of the instance.
func (e *emitter) instKeyed(class *types.ClassInfo, t types.Type, context []types.QName) keyMark {
	out := keyNone
	for _, q := range context {
		out = max(out, e.labelled(q))
	}
	own := types.FreeVars(t)
	var check func(c *types.ClassInfo)
	check = func(c *types.ClassInfo) {
		sub := map[*types.Var]types.Type{c.Param: t}
		for _, m := range c.Methods {
			found := e.keyVars(types.SubstConstraints(m.Scheme.Constraints, sub), types.Subst(m.Scheme.Type, sub))
			for _, v := range own {
				out = max(out, found[v])
			}
		}
		for _, s := range c.Supers {
			check(e.classOf(s.Class))
		}
	}
	check(class)
	return out
}

func markVars(vs []*types.Var, found map[*types.Var]keyMark) []keyMark {
	out := make([]keyMark, len(vs))
	for i, v := range vs {
		out[i] = found[v]
	}
	return out
}

func keyParam(v *types.Var) string { return "TK_" + core.LocalIdent(v.Name, v.ID) }

// bindKeys gives the variables of a declaration their keys in env and
// returns the parameters that carry them. where names the declaration.
func (env *tenv) bindKeys(vs []*types.Var, keyed []keyMark, where string) []param {
	var ps []param
	for i, v := range vs {
		b := env.vars[v]
		if i < len(keyed) && keyed[i] != keyNone {
			b.key, b.keyFields = keyParam(v), keyed[i] == keyFields
			ps = append(ps, param{b.key, "string"})
		} else {
			b.key = quote("?" + where + "." + core.LocalIdent(v.Name, v.ID))
		}
		env.vars[v] = b
	}
	return ps
}

// keyArgs are the keys to pass for the marked variables, which stand for the
// given types.
func (f *tfn) keyArgs(keyed []keyMark, args []types.Type) []string {
	var out []string
	for i, k := range keyed {
		if k != keyNone {
			if i >= len(args) {
				f.e.fail("missing type argument for a key")
			}
			if k == keyFields {
				out = append(out, f.e.fieldsText(f.env, args[i]).code())
				continue
			}
			out = append(out, f.e.typeKey(f.env, args[i]))
		}
	}
	return out
}

// keyText is a text put together from constant parts and Go expressions.
type keyText struct{ parts []keyPart }

type keyPart struct {
	text string // a constant, or
	expr string // a Go expression of type string
}

func (k *keyText) add(s string) {
	if n := len(k.parts); n > 0 && k.parts[n-1].expr == "" {
		k.parts[n-1].text += s
		return
	}
	k.parts = append(k.parts, keyPart{text: s})
}

func (k *keyText) join(o *keyText) {
	for _, p := range o.parts {
		if p.expr == "" {
			k.add(p.text)
		} else {
			k.parts = append(k.parts, p)
		}
	}
}

func (k *keyText) constant() (string, bool) {
	switch len(k.parts) {
	case 0:
		return "", true
	case 1:
		return k.parts[0].text, k.parts[0].expr == ""
	}
	return "", false
}

func (k *keyText) code() string {
	if len(k.parts) == 0 {
		return `""`
	}
	out := make([]string, len(k.parts))
	for i, p := range k.parts {
		out[i] = p.expr
		if p.expr == "" {
			out[i] = quote(p.text)
		}
	}
	return strings.Join(out, " + ")
}

// typeKey is a Go expression for the text that identifies a Kelp type. Two
// types have the same text exactly when they are equal.
func (e *emitter) typeKey(env *tenv, t types.Type) string { return e.typeText(env, t).code() }

func (e *emitter) typeText(env *tenv, t types.Type) *keyText {
	k := &keyText{}
	list := func(open string, ts []types.Type, end string) {
		k.add(open)
		for i, t := range ts {
			if i > 0 {
				k.add(",")
			}
			k.join(e.typeText(env, t))
		}
		k.add(end)
	}
	switch t := types.Resolve(t).(type) {
	case *types.Con:
		k.add(t.Name.String())
	case *types.App:
		k.join(e.typeText(env, t.Fun))
		list("(", []types.Type{t.Arg}, ")")
	case *types.Var:
		b, ok := env.lookup(t)
		if !ok || b.key == "" {
			e.fail("type variable %s has no identity here", t.Name)
		}
		if s, ok := unquoted(b.key); ok {
			k.add(s)
		} else if b.keyFields {
			k.parts = append(k.parts, keyPart{expr: e.rt("TypeKey") + "(" + b.key + ")"})
		} else {
			k.parts = append(k.parts, keyPart{expr: b.key})
		}
	case *types.Each:
		k.parts = append(k.parts, keyPart{expr: e.rt("TypeKey") + "(" + e.fieldsText(env, t).code() + ")"})
	case *types.Tuple:
		list("#(", t.Elems, ")")
	case *types.Record:
		k.add("{")
		for _, f := range sortedFields(t) {
			k.add(f.Label + ":")
			k.join(e.typeText(env, f.Type))
			k.add(",")
		}
		k.add("}")
	case *types.Func:
		k.add("fn[")
		k.join(e.rowText(env, t.Effects))
		list("](", t.Params, ")")
		k.join(e.typeText(env, t.Result))
	case *types.EffectRow:
		k.join(e.rowText(env, t))
	default:
		e.fail("type %s has no identity", types.TypeString(t))
	}
	return k
}

// fieldsText is the text of a type together with those of its fields, when it is
// a record type (rt.FieldsKey).
func (e *emitter) fieldsText(env *tenv, t types.Type) *keyText {
	k := &keyText{}
	switch r := types.Resolve(t).(type) {
	case *types.Var:
		if b, ok := env.lookup(r); ok && b.keyFields {
			k.parts = append(k.parts, keyPart{expr: b.key})
			return k
		}
	case *types.Each:
		k.parts = append(k.parts, keyPart{expr: e.rt("EachKey") + "(" + e.typeKey(env, r.Fun) + ", " + e.fieldsText(env, r.Of).code() + ")"})
		return k
	}
	fields, _, why := types.RecordFields(t, func(q types.QName) *types.DataInfo { return e.data[q] })
	if why != types.HasFields {
		return e.typeText(env, t)
	}
	args := []string{e.typeKey(env, t)}
	for _, f := range sortedFields(&types.Record{Fields: fields}) {
		args = append(args, quote(f.Label), e.typeKey(env, f.Type))
	}
	k.parts = append(k.parts, keyPart{expr: e.rt("FieldsKey") + "(" + strings.Join(args, ", ") + ")"})
	return k
}

// rowText identifies an effect row: its labels in the order of their texts,
// Go and Async once. A row with a variable is put in order at run time.
func (e *emitter) rowText(env *tenv, r *types.EffectRow) *keyText {
	k := &keyText{}
	if r == nil {
		return k
	}
	var labels []*keyText
	var constant []string
	closed := true
	for _, l := range r.Labels {
		t := e.typeText(env, l)
		labels = append(labels, t)
		s, ok := t.constant()
		constant = append(constant, s)
		closed = closed && ok
	}
	if r.Tail != nil {
		t := e.typeText(env, r.Tail)
		labels = append(labels, t)
		closed = false
	}
	if closed {
		sort.Strings(constant)
		var out []string
		for i, s := range constant {
			if i > 0 && s == constant[i-1] && headName(s) != (types.QName{}) {
				continue
			}
			out = append(out, s)
		}
		k.add(strings.Join(out, ","))
		return k
	}
	args := make([]string, len(labels))
	for i, l := range labels {
		args[i] = l.code()
	}
	k.parts = append(k.parts, keyPart{expr: e.rt("RowKey") + "(" + strings.Join(args, ", ") + ")"})
	return k
}

func headName(key string) types.QName {
	for _, q := range []types.QName{types.GoEffect, types.AsyncEffect} {
		if q.String() == key {
			return q
		}
	}
	return types.QName{}
}

// labelKey is the Go expression for the types of an effect label.
func (e *emitter) labelKey(env *tenv, label types.Type) string {
	_, args := effectLabel(label)
	k := &keyText{}
	for i, a := range args {
		if i > 0 {
			k.add(",")
		}
		k.join(e.typeText(env, a))
	}
	return k.code()
}
