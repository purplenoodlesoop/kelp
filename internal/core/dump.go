package core

import (
	"io"
	"strconv"
	"strings"

	"kelp/internal/types"
)

// DumpOptions configures Dump.
type DumpOptions struct {
	// Types appends ": T" to every expression.
	Types bool
	// Width is the line width under which a node prints on one line; 0
	// means 80.
	Width int
}

// Dump writes a deterministic S-expression rendering of m to w, for golden
// tests. A node that fits in Width prints on one line; otherwise its head
// and the atoms that directly follow it stay on the first line and each
// remaining child goes on its own line, indented by two spaces. Locals print as name#id, dictionary parameters as $name#id.
func Dump(w io.Writer, m *Module, opt DumpOptions) error {
	if opt.Width == 0 {
		opt.Width = 80
	}
	d := &dumper{opt: opt}
	var b strings.Builder
	d.module(m).render(&b, 0, opt.Width)
	b.WriteByte('\n')
	_, err := io.WriteString(w, b.String())
	return err
}

// DumpExpr renders a single expression the same way, for tests and
// debugging.
func DumpExpr(e Expr, opt DumpOptions) string {
	if opt.Width == 0 {
		opt.Width = 80
	}
	d := &dumper{opt: opt}
	var b strings.Builder
	d.expr(e).render(&b, 0, opt.Width)
	return b.String()
}

// sx is an S-expression: an atom (kids == nil and !list) or a list.
type sx struct {
	atom string
	list bool
	kids []*sx
}

func atom(s string) *sx              { return &sx{atom: s} }
func list(kids ...*sx) *sx           { return &sx{list: true, kids: kids} }
func head(h string, kids ...*sx) *sx { return list(append([]*sx{atom(h)}, kids...)...) }

func (s *sx) add(kids ...*sx) *sx { s.kids = append(s.kids, kids...); return s }

func (s *sx) flat(b *strings.Builder) {
	if !s.list {
		b.WriteString(s.atom)
		return
	}
	b.WriteByte('(')
	for i, k := range s.kids {
		if i > 0 {
			b.WriteByte(' ')
		}
		k.flat(b)
	}
	b.WriteByte(')')
}

func (s *sx) render(b *strings.Builder, indent, width int) {
	var f strings.Builder
	s.flat(&f)
	if !s.list || indent+f.Len() <= width || len(s.kids) < 2 {
		b.WriteString(f.String())
		return
	}
	b.WriteByte('(')
	s.kids[0].render(b, indent+1, width)
	rest := s.kids[1:]
	for len(rest) > 1 && !rest[0].list {
		b.WriteByte(' ')
		b.WriteString(rest[0].atom)
		rest = rest[1:]
	}
	for _, k := range rest {
		b.WriteByte('\n')
		b.WriteString(strings.Repeat(" ", indent+2))
		k.render(b, indent+2, width)
	}
	b.WriteByte(')')
}

type dumper struct {
	opt DumpOptions
}

func ty(t types.Type) *sx { return atom(types.TypeString(t)) }

// targs renders type arguments as one atom "<T1, T2>"; nil when empty.
func targs(ts []types.Type) *sx {
	if len(ts) == 0 {
		return nil
	}
	parts := make([]string, len(ts))
	for i, t := range ts {
		parts[i] = types.TypeString(t)
	}
	return atom("<" + strings.Join(parts, ", ") + ">")
}

// addTargs appends the type-argument atom of ts when there is one.
func (s *sx) addTargs(ts []types.Type) *sx {
	if a := targs(ts); a != nil {
		s.add(a)
	}
	return s
}
func qn(q types.QName) *sx       { return atom(q.String()) }
func local(v *Var) *sx           { return atom(v.Name + "#" + strconv.Itoa(v.ID)) }
func dictVar(v *DictVar) *sx     { return atom("$" + v.Name + "#" + strconv.Itoa(v.ID)) }
func quote(s string) *sx         { return atom(strconv.Quote(s)) }
func num(n int) *sx              { return atom("#" + strconv.Itoa(n)) }
func scheme(s *types.Scheme) *sx { return atom(types.SchemeString(s)) }
func constraint(c types.Constraint) *sx {
	return atom((&types.Printer{}).Constraint(c))
}

func (d *dumper) module(m *Module) *sx {
	s := head("module", atom(m.Name))
	for _, im := range m.Imports {
		s.add(head("import", atom(im)))
	}
	for _, g := range m.GoImports {
		s.add(head("go-import", quote(g.Path), atom(g.Alias)))
	}
	for _, dt := range m.Data {
		s.add(dataInfo(dt))
	}
	for _, e := range m.Effects {
		s.add(effectInfo(e))
	}
	for _, c := range m.Classes {
		s.add(d.class(c))
	}
	for _, in := range m.Instances {
		s.add(d.instance(in))
	}
	for _, df := range m.Defs {
		s.add(d.def("def", df))
	}
	if len(m.ForeignData) > 0 {
		f := head("foreign-data")
		for _, d := range m.ForeignData {
			f.add(qn(d.Name))
		}
		s.add(f)
	}
	if len(m.ForeignEffects) > 0 {
		f := head("foreign-effects")
		for _, e := range m.ForeignEffects {
			f.add(qn(e.Name))
		}
		s.add(f)
	}
	if len(m.ForeignClasses) > 0 {
		f := head("foreign-classes")
		for _, c := range m.ForeignClasses {
			f.add(qn(c.Name))
		}
		s.add(f)
	}
	for _, t := range m.Tests {
		purity := "effectful"
		if t.Pure {
			purity = "pure"
		}
		s.add(head("test", quote(t.Name), atom(purity), qn(t.Def)))
	}
	for _, b := range m.Benches {
		s.add(head("bench", quote(b.Name), qn(b.Def)))
	}
	return s
}

func vars(vs []*types.Var) *sx {
	s := list()
	for _, v := range vs {
		s.add(atom(v.Name + ":" + types.KindString(v.Kind)))
	}
	return s
}

func dataInfo(dt *types.DataInfo) *sx {
	s := head("data", qn(dt.Name), vars(dt.Params))
	if dt.Opaque {
		s.add(atom("opaque"))
	}
	for _, c := range dt.Ctors {
		cs := head(c.Name, num(c.Tag))
		for i, f := range c.Fields {
			if c.Named() {
				cs.add(atom(types.TypeString(f) + " " + c.FieldNames[i]))
				continue
			}
			cs.add(ty(f))
		}
		s.add(cs)
	}
	return s
}

func effectInfo(e *types.EffectInfo) *sx {
	s := head("effect", qn(e.Name), vars(e.Params))
	for _, op := range e.Ops {
		ps := list()
		for _, p := range op.Params {
			ps.add(ty(p))
		}
		s.add(head("op", num(op.Index), atom(op.Name), vars(op.Vars), ps, ty(op.Result)))
	}
	return s
}

func (d *dumper) class(c *Class) *sx {
	info := c.Info
	s := head("class", qn(info.Name), atom(info.Param.Name+":"+types.KindString(info.Param.Kind)))
	supers := head("supers")
	for _, sc := range info.Supers {
		supers.add(constraint(sc))
	}
	s.add(supers)
	for _, m := range info.Methods {
		dflt := ""
		if m.HasDefault {
			dflt = " default"
		}
		s.add(head("method", num(m.Index), atom(m.Name+dflt), scheme(m.Scheme)))
	}
	for _, df := range c.Defaults {
		s.add(d.def("default", df))
	}
	return s
}

func (d *dumper) dictParams(tag string, ds []*DictVar) *sx {
	s := head(tag)
	for _, v := range ds {
		s.add(list(dictVar(v), constraint(v.Constraint)))
	}
	return s
}

func (d *dumper) instance(in *Instance) *sx {
	s := head("instance", atom(in.Info.ID.String()), ty(in.Info.Type), d.dictParams("context", in.Context))
	supers := head("supers")
	for _, sd := range in.Supers {
		supers.add(dict(sd))
	}
	s.add(supers)
	if v := in.Derived; v != nil {
		s.add(head("derived", ty(v.View), dict(v.Dict), d.expr(v.To), d.expr(v.From)))
	}
	for _, m := range in.Methods {
		if m.Default {
			s.add(head("method", num(m.Index), atom(m.Name), atom("default")))
			continue
		}
		ms := head("method", num(m.Index), atom(m.Name))
		if len(m.Dicts) > 0 {
			ms.add(d.dictParams("dicts", m.Dicts))
		}
		if m.Params != nil {
			ms.add(d.params(m.Params))
		}
		s.add(ms.add(d.expr(m.Body)))
	}
	return s
}

func (d *dumper) params(ps []*Var) *sx {
	s := list()
	for _, p := range ps {
		s.add(local(p))
	}
	return s
}

func (d *dumper) def(tag string, df *Def) *sx {
	s := head(tag, qn(df.Name), atom(":"), scheme(df.Scheme))
	if df.Exported {
		s.add(atom("exported"))
	}
	if df.Inline {
		s.add(atom("inline"))
	}
	if df.Total {
		s.add(atom("total"))
	}
	if len(df.Dicts) > 0 {
		s.add(d.dictParams("dicts", df.Dicts))
	}
	if df.Params != nil {
		s.add(d.params(df.Params))
	}
	if df.Native {
		return s.add(atom("native"))
	}
	return s.add(d.expr(df.Body))
}

func dict(x Dict) *sx {
	switch x := x.(type) {
	case *DictRef:
		return dictVar(x.Var)
	case *DictInst:
		s := head("inst", atom(x.ID.String())).addTargs(x.TypeArgs)
		for _, a := range x.Args {
			s.add(dict(a))
		}
		if x.As != nil {
			s.add(atom("as"), atom(types.TypeString(x.As)))
		}
		return s
	case *DictKnown:
		return head("known", ty(x.Type))
	case *DictSuper:
		return head("super", qn(x.Class), num(x.Index), dict(x.Of))
	}
	return atom("<nil dict>")
}

func (d *dumper) exprs(s *sx, es []Expr) *sx {
	for _, e := range es {
		s.add(d.expr(e))
	}
	return s
}

func (d *dumper) fields(s *sx, fs []Field) *sx {
	for _, f := range fs {
		s.add(list(atom(f.Label), d.expr(f.Value)))
	}
	return s
}

var litNames = [...]string{LitInt: "Int", LitInt32: "Int32", LitFloat: "Float", LitString: "String", LitBool: "Bool", LitUnit: "()", LitChar: "Char"}

func lit(l *Lit) *sx {
	var v string
	switch l.Kind {
	case LitInt, LitInt32:
		v = strconv.FormatInt(l.Int, 10)
	case LitFloat:
		v = strconv.FormatFloat(l.Float, 'g', -1, 64)
	case LitString:
		v = strconv.Quote(l.Str)
	case LitBool:
		v = strconv.FormatBool(l.Bool)
	case LitUnit:
		v = "()"
	case LitChar:
		v = strconv.QuoteRune(rune(l.Int))
	}
	name := ""
	if l.Kind != LitNumber {
		name = litNames[l.Kind]
	} else {
		name = types.TypeString(l.Type)
		v = strconv.FormatInt(l.Int, 10)
		if n := l.Number; n != nil && n.Float {
			v = strconv.FormatFloat(l.Float, 'g', -1, 64)
		} else if n != nil && !n.Signed {
			v = strconv.FormatUint(uint64(l.Int), 10)
		}
	}
	return head("lit", atom(name), atom(v))
}

func goObj(o *types.GoObject) *sx {
	s := atom(o.String())
	if o.Func != nil && o.Func.Error {
		return list(s, atom("fail"))
	}
	return s
}

func (d *dumper) expr(e Expr) *sx {
	s := d.exprNoType(e)
	if d.opt.Types && e != nil {
		return list(s, atom(":"), ty(TypeOf(e)))
	}
	return s
}

func (d *dumper) exprNoType(e Expr) *sx {
	switch e := e.(type) {
	case nil:
		return atom("<nil>")
	case *Lit:
		return lit(e)
	case *Local:
		return local(e.Var)
	case *Global:
		return head("global", qn(e.Name)).addTargs(e.TypeArgs)
	case *DictApp:
		s := head("dictapp", d.expr(e.Fn))
		for _, x := range e.Dicts {
			s.add(dict(x))
		}
		return s
	case *Method:
		return head("method", qn(e.Class), atom(e.Name), num(e.Index)).addTargs(e.TypeArgs).add(dict(e.Dict))
	case *Call:
		s := head("call", d.expr(e.Fn))
		if len(e.Unique) > 0 {
			u := head("unique")
			for _, b := range e.Unique {
				u.add(atom(strconv.FormatBool(b)))
			}
			s.add(u)
		}
		return d.exprs(s, e.Args)
	case *Perform:
		return d.exprs(head("perform", qn(e.Effect), atom(e.Op), num(e.Index)).addTargs(e.TypeArgs), e.Args)
	case *GoCall:
		s := head("gocall", goObj(e.Obj))
		if e.Optional {
			s.add(atom("optional"))
		}
		if e.Recv != nil {
			s.add(head("recv", d.expr(e.Recv)))
		}
		return d.exprs(s, e.Args)
	case *GoBuild:
		kinds := [...]string{GoConvert: "from-go", GoStruct: "struct", GoImplement: "implement", GoUpdate: "update", GoNil: "nil", GoAssign: "assign"}
		kind := kinds[e.Kind]
		if e.Kind == GoConvert && e.ToGo {
			kind = "to-go"
		}
		s := head("gobuild", atom(kind), atom(e.Go.String()))
		if e.Base != nil {
			s.add(d.expr(e.Base))
		}
		for _, f := range e.Fields {
			s.add(head(f.Name, d.expr(f.Value)))
		}
		return s
	case *GoRead:
		s := head("goread", goObj(e.Obj))
		if e.Optional {
			s.add(atom("optional"))
		}
		if e.Recv != nil {
			s.add(head("recv", d.expr(e.Recv)))
		}
		return s
	case *Construct:
		return d.exprs(head("con", qn(e.Data), atom(e.Ctor), num(e.Tag)).addTargs(e.TypeArgs), e.Args)
	case *CaseView:
		return head("case-view", num(e.Index), d.expr(e.Fields))
	case *CaseSwitch:
		s := head("case-switch", d.expr(e.View))
		for _, a := range e.Arms {
			s.add(head("arm", d.params([]*Var{a.Var}), d.expr(a.Body)))
		}
		return s
	case *Lambda:
		return head("lambda", d.params(e.Params), d.expr(e.Body))
	case *Block:
		s := head("block")
		for _, st := range e.Stmts {
			s.add(d.stmt(st))
		}
		return s.add(d.expr(e.Result))
	case *If:
		return head("if", d.expr(e.Cond), d.expr(e.Then), d.expr(e.Else))
	case *Match:
		s := head("match", d.expr(e.Scrutinee))
		for _, a := range e.Arms {
			arm := head("arm", d.pattern(a.Pat))
			if a.Guard != nil {
				arm.add(head("guard", d.expr(a.Guard)))
			}
			s.add(arm.add(d.expr(a.Body)))
		}
		return s
	case *BoolOp:
		switch e.Op {
		case And:
			return head("and", d.expr(e.X), d.expr(e.Y))
		case Or:
			return head("or", d.expr(e.X), d.expr(e.Y))
		default:
			return head("not", d.expr(e.X))
		}
	case *Tuple:
		return d.exprs(head("tuple"), e.Elems)
	case *Array:
		return d.exprs(head("array"), e.Elems)
	case *Record:
		return d.fields(head("record"), e.Fields)
	case *Select:
		s := head("select", d.expr(e.Record), atom(e.Label))
		if e.Data != (types.QName{}) {
			s.add(qn(e.Data))
		}
		return s
	case *Update:
		s := head("update", d.expr(e.Record))
		if e.Data != (types.QName{}) {
			s.add(qn(e.Data))
		}
		if e.InPlace {
			s.add(atom("in-place"))
		}
		return d.fields(s, e.Fields)
	case *Handle:
		s := head("handle", num(e.ID), d.expr(e.Body))
		for _, h := range e.Effects {
			hs := head("handler", qn(h.Effect)).addTargs(h.TypeArgs)
			for _, c := range h.Clauses {
				hs.add(head("clause", atom(c.Op), num(c.Index), d.params(c.Params), d.expr(c.Body)))
			}
			s.add(hs)
		}
		if e.Return != nil {
			s.add(head("return", local(e.Return.Param), d.expr(e.Return.Body)))
		}
		return s
	case *Convert:
		return head("convert", ty(e.Type), d.expr(e.X))
	case *Checkpoint:
		return head("checkpoint")
	case *Prim:
		return head("prim", atom(e.Op), d.expr(e.X), d.expr(e.Y))
	case *Catch:
		return head("catch", num(e.ID), d.expr(e.Body))
	case *Exit:
		return head("exit", num(e.ID), d.expr(e.Value))
	case *Abort:
		return head("abort", num(e.Handle), d.expr(e.Value))
	}
	return atom("<unknown expr>")
}

func (d *dumper) stmt(st Stmt) *sx {
	switch st := st.(type) {
	case *Let:
		if st.Rec {
			return head("letrec", d.pattern(st.Pat), d.expr(st.Value))
		}
		return head("let", d.pattern(st.Pat), d.expr(st.Value))
	case *Do:
		return head("do", d.expr(st.X))
	}
	return atom("<unknown stmt>")
}

func (d *dumper) pattern(p Pattern) *sx {
	switch p := p.(type) {
	case *PWild:
		return atom("_")
	case *PVar:
		return local(p.Var)
	case *PLit:
		return lit(p.Lit)
	case *PCtor:
		s := head(p.Ctor, num(p.Tag)).addTargs(p.TypeArgs)
		for _, a := range p.Args {
			s.add(d.pattern(a))
		}
		return s
	case *PTuple:
		s := head("tuple")
		for _, a := range p.Elems {
			s.add(d.pattern(a))
		}
		return s
	case *PRecord:
		s := head("record")
		for _, f := range p.Fields {
			s.add(list(atom(f.Label), d.pattern(f.Pat)))
		}
		return s
	case *PAs:
		return head("as", local(p.Var), d.pattern(p.Pat))
	case *POr:
		s := head("or")
		for _, a := range p.Alts {
			s.add(d.pattern(a))
		}
		return s
	case *PArray:
		s := head("array")
		for _, a := range p.Elems {
			s.add(d.pattern(a))
		}
		switch {
		case p.Rest != nil:
			s.add(head("rest", local(p.Rest)))
		case p.HasRest:
			s.add(atom("rest"))
		}
		if p.After > 0 {
			s.add(head("after", atom(strconv.Itoa(p.After))))
		}
		return s
	case *PGoType:
		s := head("gotype", atom(p.Value.Go.String()))
		if p.Var != nil {
			s.add(local(p.Var))
		}
		return s
	}
	return atom("<unknown pattern>")
}
