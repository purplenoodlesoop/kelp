package iface

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"

	"kelp/internal/types"
)

// The wire format is indented JSON with a fixed key order. Types are
// tagged trees; a type variable is written by name and resolved against
// the variables in scope (a declaration's parameters, an operation's or
// method's own variables, a scheme's quantifiers), so names must be unique
// within each scope. Kinds are written inline on every constructor.

type wKind struct {
	Base  string  `json:"base,omitempty"`
	Arrow []wKind `json:"arrow,omitempty"`
}

type wVar struct {
	Name string `json:"name"`
	Kind wKind  `json:"kind"`
}

type wCon struct {
	Name   string `json:"name"`
	Module string `json:"module"`
	Kind   wKind  `json:"kind"`
}

type wField struct {
	Label    string  `json:"label"`
	Type     wType   `json:"type"`
	External *string `json:"external,omitempty"`
}

type wRow struct {
	Labels []wType `json:"labels,omitempty"`
	Tail   string  `json:"tail,omitempty"`
}

type wRecord struct {
	Fields []wField `json:"fields"`
}

type wFunc struct {
	Params  []wType `json:"params"`
	Result  wType   `json:"result"`
	Effects wRow    `json:"effects"`
}

type wType struct {
	Con    *wCon    `json:"con,omitempty"`
	App    []wType  `json:"app,omitempty"`
	Var    string   `json:"var,omitempty"`
	Func   *wFunc   `json:"func,omitempty"`
	Tuple  []wType  `json:"tuple,omitempty"`
	Record *wRecord `json:"record,omitempty"`
	Each   []wType  `json:"each,omitempty"`
	Row    *wRow    `json:"row,omitempty"`
}

type wConstraint struct {
	Class  string `json:"class"`
	Module string `json:"module"`
	Type   wType  `json:"type"`
}

type wScheme struct {
	Vars        []wVar        `json:"vars,omitempty"`
	Constraints []wConstraint `json:"constraints,omitempty"`
	Type        wType         `json:"type"`
}

type wAlias struct {
	Name   string `json:"name"`
	Params []wVar `json:"params,omitempty"`
	Type   wType  `json:"type"`
}

type wCtor struct {
	Name       string   `json:"name"`
	Fields     []wType  `json:"fields,omitempty"`
	FieldNames []string `json:"fieldNames,omitempty"`
	Externals  []string `json:"externals,omitempty"`
	External   *string  `json:"external,omitempty"`
}

type wData struct {
	Name    string  `json:"name"`
	Params  []wVar  `json:"params,omitempty"`
	Ctors   []wCtor `json:"ctors,omitempty"`
	Builtin bool    `json:"builtin,omitempty"`
	Opaque  bool    `json:"opaque,omitempty"`
}

type wOp struct {
	Name   string  `json:"name"`
	Vars   []wVar  `json:"vars,omitempty"`
	Params []wType `json:"params"`
	Result wType   `json:"result"`
}

type wEffect struct {
	Name   string `json:"name"`
	Params []wVar `json:"params,omitempty"`
	Ops    []wOp  `json:"ops,omitempty"`
}

type wMethod struct {
	Name       string  `json:"name"`
	Scheme     wScheme `json:"scheme"`
	HasDefault bool    `json:"hasDefault,omitempty"`
}

type wClass struct {
	Name    string        `json:"name"`
	Param   wVar          `json:"param"`
	Supers  []wConstraint `json:"supers,omitempty"`
	Methods []wMethod     `json:"methods,omitempty"`
}

type wInstance struct {
	Class      string        `json:"class"`
	ClassMod   string        `json:"classModule"`
	Head       string        `json:"head"`
	HeadModule string        `json:"headModule"`
	Module     string        `json:"module"`
	Vars       []wVar        `json:"vars,omitempty"`
	Type       wType         `json:"type"`
	Context    []wConstraint `json:"context,omitempty"`
}

type wValue struct {
	Name   string  `json:"name"`
	Scheme wScheme `json:"scheme"`
}

type wReexport struct {
	Name   string `json:"name"`
	Module string `json:"module"`
}

type wInterface struct {
	Version   int         `json:"version"`
	Module    string      `json:"module"`
	Aliases   []wAlias    `json:"aliases,omitempty"`
	Data      []wData     `json:"data,omitempty"`
	Effects   []wEffect   `json:"effects,omitempty"`
	Classes   []wClass    `json:"classes,omitempty"`
	Instances []wInstance `json:"instances,omitempty"`
	Values    []wValue    `json:"values,omitempty"`
	Reexports []wReexport `json:"reexports,omitempty"`
}

// Encode writes the canonical serialization of i to w. It sorts a copy of
// i's lists, so i itself is not modified. It fails on unsolved metas, kind
// metas, or variables not bound in scope.
func Encode(w io.Writer, i *Interface) error {
	b, err := Marshal(i)
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

// Marshal returns the canonical serialization of i.
func Marshal(i *Interface) ([]byte, error) {
	c := *i
	c.Aliases = append([]*types.AliasInfo(nil), i.Aliases...)
	c.Data = append([]*types.DataInfo(nil), i.Data...)
	c.Effects = append([]*types.EffectInfo(nil), i.Effects...)
	c.Classes = append([]*types.ClassInfo(nil), i.Classes...)
	c.Instances = append([]*types.InstanceInfo(nil), i.Instances...)
	c.Values = append([]*Value(nil), i.Values...)
	c.Reexports = append([]Reexport(nil), i.Reexports...)
	c.Sort()

	e := &encoder{}
	out := wInterface{Version: Version, Module: c.Module}
	for _, a := range c.Aliases {
		out.Aliases = append(out.Aliases, e.alias(a))
	}
	for _, d := range c.Data {
		out.Data = append(out.Data, e.data(d))
	}
	for _, ef := range c.Effects {
		out.Effects = append(out.Effects, e.effect(ef))
	}
	for _, cl := range c.Classes {
		out.Classes = append(out.Classes, e.class(cl))
	}
	for _, in := range c.Instances {
		out.Instances = append(out.Instances, e.instance(in))
	}
	for _, v := range c.Values {
		out.Values = append(out.Values, e.value(v))
	}
	for _, r := range c.Reexports {
		out.Reexports = append(out.Reexports, wReexport(r))
	}
	if e.err != nil {
		return nil, fmt.Errorf("iface: encoding %s: %w", c.Module, e.err)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Fingerprint returns the hex SHA-256 of the canonical serialization. The
// build cache keys dependent modules on it: a module whose interface
// fingerprint is unchanged does not invalidate its importers.
func Fingerprint(i *Interface) (string, error) {
	b, err := Marshal(i)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

type encoder struct {
	err error
}

func (e *encoder) alias(a *types.AliasInfo) wAlias {
	return wAlias{Name: a.Name.Name, Params: e.vars(a.Params), Type: e.typ(e.scope(nil, a.Params), a.Type)}
}

func (e *encoder) data(d *types.DataInfo) wData {
	sc := e.scope(nil, d.Params)
	wd := wData{Name: d.Name.Name, Params: e.vars(d.Params), Builtin: d.Builtin, Opaque: d.Opaque}
	for _, ct := range d.Ctors {
		if ct.FieldNames != nil && len(ct.FieldNames) != len(ct.Fields) {
			e.fail("variant %s has %d field names for %d fields", ct.Name, len(ct.FieldNames), len(ct.Fields))
		}
		if ct.Externals != nil && len(ct.Externals) != len(ct.Fields) {
			e.fail("variant %s has %d external names for %d fields", ct.Name, len(ct.Externals), len(ct.Fields))
		}
		wd.Ctors = append(wd.Ctors, wCtor{Name: ct.Name, Fields: e.types(sc, ct.Fields), FieldNames: ct.FieldNames, Externals: ct.Externals, External: ct.External})
	}
	return wd
}

func (e *encoder) effect(ef *types.EffectInfo) wEffect {
	sc := e.scope(nil, ef.Params)
	we := wEffect{Name: ef.Name.Name, Params: e.vars(ef.Params)}
	for _, op := range ef.Ops {
		osc := e.scope(sc, op.Vars)
		we.Ops = append(we.Ops, wOp{Name: op.Name, Vars: e.vars(op.Vars), Params: e.types(osc, op.Params), Result: e.typ(osc, op.Result)})
	}
	return we
}

func (e *encoder) class(cl *types.ClassInfo) wClass {
	sc := e.scope(nil, []*types.Var{cl.Param})
	wc := wClass{Name: cl.Name.Name, Param: e.v(cl.Param), Supers: e.constraints(sc, cl.Supers)}
	for _, m := range cl.Methods {
		wc.Methods = append(wc.Methods, wMethod{Name: m.Name, Scheme: e.scheme(sc, m.Scheme), HasDefault: m.HasDefault})
	}
	return wc
}

func (e *encoder) instance(in *types.InstanceInfo) wInstance {
	sc := e.scope(nil, in.Vars)
	return wInstance{
		Class: in.ID.Class.Name, ClassMod: in.ID.Class.Module,
		Head: in.ID.Head.Name, HeadModule: in.ID.Head.Module,
		Module: in.Module, Vars: e.vars(in.Vars),
		Type: e.typ(sc, in.Type), Context: e.constraints(sc, in.Context),
	}
}

func (e *encoder) value(v *Value) wValue {
	return wValue{Name: v.Name, Scheme: e.scheme(nil, v.Scheme)}
}

// scope maps variable names to variables; inner scopes see outer ones.
type scope struct {
	outer *scope
	vars  map[string]*types.Var
}

func (s *scope) lookup(name string) *types.Var {
	for ; s != nil; s = s.outer {
		if v, ok := s.vars[name]; ok {
			return v
		}
	}
	return nil
}

func (e *encoder) fail(format string, args ...any) {
	if e.err == nil {
		e.err = fmt.Errorf(format, args...)
	}
}

func (e *encoder) scope(outer *scope, vs []*types.Var) *scope {
	s := &scope{outer: outer, vars: map[string]*types.Var{}}
	for _, v := range vs {
		if outer.lookup(v.Name) != nil || s.vars[v.Name] != nil {
			e.fail("type variable name %q is not unique in its scope", v.Name)
		}
		s.vars[v.Name] = v
	}
	return s
}

func (e *encoder) kind(k types.Kind) wKind {
	switch k := types.ResolveKind(k).(type) {
	case types.BaseKind:
		return wKind{Base: types.KindString(k)}
	case *types.KArrow:
		return wKind{Arrow: []wKind{e.kind(k.From), e.kind(k.To)}}
	}
	e.fail("unsolved or missing kind")
	return wKind{}
}

func (e *encoder) v(v *types.Var) wVar {
	return wVar{Name: v.Name, Kind: e.kind(v.Kind)}
}

func (e *encoder) vars(vs []*types.Var) []wVar {
	var out []wVar
	for _, v := range vs {
		out = append(out, e.v(v))
	}
	return out
}

func (e *encoder) types(sc *scope, ts []types.Type) []wType {
	out := []wType{}
	for _, t := range ts {
		out = append(out, e.typ(sc, t))
	}
	return out
}

func (e *encoder) varRef(sc *scope, t types.Type) string {
	switch t := types.Resolve(t).(type) {
	case nil:
		return ""
	case *types.Var:
		if t.Name == "" || sc.lookup(t.Name) != t {
			e.fail("type variable %q is not bound in scope", t.Name)
		}
		return t.Name
	}
	// A row with an unknown name in it, which the checker has reported.
	if types.IsError(t) {
		return ""
	}
	e.fail("row tail is not a variable: %s", types.TypeString(t))
	return ""
}

func (e *encoder) typ(sc *scope, t types.Type) wType {
	switch t := types.Resolve(t).(type) {
	case *types.Con:
		return wType{Con: &wCon{Name: t.Name.Name, Module: t.Name.Module, Kind: e.kind(t.Kind)}}
	case *types.App:
		return wType{App: []wType{e.typ(sc, t.Fun), e.typ(sc, t.Arg)}}
	case *types.Var:
		return wType{Var: e.varRef(sc, t)}
	case *types.Func:
		return wType{Func: &wFunc{Params: e.types(sc, t.Params), Result: e.typ(sc, t.Result), Effects: e.row(sc, t.Effects)}}
	case *types.Tuple:
		return wType{Tuple: e.types(sc, t.Elems)}
	case *types.Each:
		return wType{Each: []wType{e.typ(sc, t.Fun), e.typ(sc, t.Of)}}
	case *types.Record:
		if h := t.Hidden; h != nil {
			// Who reads it may be the module that sees the fields.
			return wType{Each: []wType{e.typ(sc, h.Fun), e.typ(sc, h.Of)}}
		}
		r := &wRecord{}
		for _, f := range t.Fields {
			w := wField{Label: f.Label, Type: e.typ(sc, f.Type)}
			if f.HasExternal {
				w.External = &f.External
			}
			r.Fields = append(r.Fields, w)
		}
		return wType{Record: r}
	case *types.EffectRow:
		r := e.row(sc, t)
		return wType{Row: &r}
	case *types.Meta:
		e.fail("unsolved type variable ?%d", t.ID)
	default:
		e.fail("unknown type %T", t)
	}
	return wType{}
}

func (e *encoder) row(sc *scope, r *types.EffectRow) wRow {
	if r == nil {
		return wRow{}
	}
	return wRow{Labels: e.typesOrNil(sc, r.Labels), Tail: e.varRef(sc, r.Tail)}
}

func (e *encoder) typesOrNil(sc *scope, ts []types.Type) []wType {
	if len(ts) == 0 {
		return nil
	}
	return e.types(sc, ts)
}

func (e *encoder) constraints(sc *scope, cs []types.Constraint) []wConstraint {
	var out []wConstraint
	for _, c := range cs {
		out = append(out, wConstraint{Class: c.Class.Name, Module: c.Class.Module, Type: e.typ(sc, c.Type)})
	}
	return out
}

func (e *encoder) scheme(outer *scope, s *types.Scheme) wScheme {
	sc := e.scope(outer, s.Vars)
	return wScheme{Vars: e.vars(s.Vars), Constraints: e.constraints(sc, s.Constraints), Type: e.typ(sc, s.Type)}
}
