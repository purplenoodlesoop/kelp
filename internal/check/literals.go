package check

import (
	"math/big"
	"strconv"
	"strings"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// Literals and the number types (SPEC.md section 6, "Numbers"). A number
// literal has the type expected of it: it is elaborated as Num.fromInt or
// Fractional.fromFloat at an unknown type, and becomes a core.Lit when that
// turns out to be a known number type (finishLit), which is also when its range
// is checked.

// litInfo is a number literal as written.
type litInfo struct {
	neg bool
	// value is the magnitude of an integer literal.
	value uint64
	// text is the magnitude of a float literal, without underscores; empty for
	// an integer literal.
	text string
}

func (li litInfo) String() string {
	s := li.text
	if s == "" {
		s = strconv.FormatUint(li.value, 10)
	}
	if li.neg {
		return "-" + s
	}
	return s
}

// float is the literal as a float of the given width, and whether it is in
// range. It is rounded once, from the digits as written.
func (li litInfo) float(bits int) (float64, bool) {
	text := li.text
	if text == "" {
		text = strconv.FormatUint(li.value, 10)
	}
	f, err := strconv.ParseFloat(text, bits)
	if li.neg {
		f = -f
	}
	return f, err == nil
}

// bits is an integer literal as core.Lit.Int holds it.
func (li litInfo) bits() int64 {
	if li.neg {
		return -int64(li.value)
	}
	return int64(li.value)
}

func (c *checker) intLit(x *ctx, span diag.Span, v uint64, neg bool) (core.Expr, types.Type) {
	li := litInfo{value: v, neg: neg}
	arg := &core.Lit{Info: core.Info{Span: span, Type: types.Int}, Kind: core.LitInt, Int: li.bits()}
	return c.numberLit(x, span, li, arg, types.FromInt)
}

func (c *checker) floatLit(x *ctx, span diag.Span, text string, neg bool) (core.Expr, types.Type) {
	li := litInfo{text: strings.ReplaceAll(text, "_", ""), neg: neg}
	f, _ := li.float(64)
	arg := &core.Lit{Info: core.Info{Span: span, Type: types.Float}, Kind: core.LitFloat, Float: f}
	if c.classByName(types.FractionalClass) == nil {
		return arg, types.Float
	}
	return c.numberLit(x, span, li, arg, types.FromFloat)
}

// numberLit elaborates a literal as a call of the class method that makes
// one from arg, at a type that inference decides.
func (c *checker) numberLit(x *ctx, span diag.Span, li litInfo, arg *core.Lit, from types.MethodRef) (core.Expr, types.Type) {
	cl := c.classByName(from.Class)
	if cl == nil {
		c.errorf(CodeNoInstance, span, "integer literals need the class Num")
		return errExpr(span), types.ErrorType
	}
	t := c.meta()
	m := &core.Method{Info: core.Info{Span: span, Type: &types.Func{Params: []types.Type{arg.Type}, Result: t, Effects: types.PureRow()}},
		Class: cl.Name, Name: from.Method, Index: findMethod(cl, from.Method).Index}
	x.b.wanted = append(x.b.wanted, &wanted{c: types.Constraint{Class: cl.Name, Type: t}, slot: &m.Dict, span: span, literal: true})
	call := &core.Call{Info: core.Info{Span: span, Type: t}, Fn: m, Args: []core.Expr{arg}}
	c.litCalls[call] = li
	return call, t
}

func charLit(span diag.Span, r rune) *core.Lit {
	return &core.Lit{Info: core.Info{Span: span, Type: types.Char}, Kind: core.LitChar, Int: int64(r)}
}

// goConst is an untyped numeric constant of a Go package, which adapts like
// a literal.
func (c *checker) goConst(x *ctx, obj *types.GoObject, span diag.Span) (core.Expr, types.Type) {
	text, neg := strings.CutPrefix(obj.Const, "-")
	if types.Equal(obj.Value.Kelp, types.Float) {
		return c.floatLit(x, span, text, neg)
	}
	v, ok := new(big.Int).SetString(text, 10)
	if !ok || !v.IsUint64() {
		c.errorf(codeUnsupportedMember, span, "the Go constant %s does not fit in 64 bits", obj.String())
		return errExpr(span), types.ErrorType
	}
	return c.intLit(x, span, v.Uint64(), neg)
}

// numberOf returns the built-in number type that t is, or for a Go named
// number type its underlying one; nil for every other type.
func (c *checker) numberOf(t types.Type) *types.Number {
	con, ok := types.Resolve(t).(*types.Con)
	if !ok {
		return nil
	}
	if n := types.Numbers[con.Name]; n != nil {
		return n
	}
	if _, ok := con.Name.GoPackage(); ok && c.cfg.Go != nil {
		if gt, ok := goTypeOf(con); ok {
			return types.NumberOfGo(c.cfg.Go.Number(gt))
		}
	}
	return nil
}

// goNumberClasses are the classes that a Go named number type has through
// its underlying type: arithmetic, comparison and literals (SPEC.md
// section 9).
var goNumberClasses = map[types.QName]bool{
	types.EqClass: true, types.OrdClass: true, types.NumClass: true, types.IntegralClass: true, types.FractionalClass: true,
}

// servedBy returns the instance that serves class at t by conversion, for
// the types that have none of their own: Go's int and uint, which have every
// instance of Int and UInt64 in the prelude, and Go named number types.
func (c *checker) servedBy(class types.QName, t types.Type) *instEnt {
	con, ok := types.Resolve(t).(*types.Con)
	if !ok {
		return nil
	}
	n := c.numberOf(con)
	if n == nil {
		return nil
	}
	if types.Numbers[con.Name] != nil {
		if n.Of == nil || class.Module != types.PreludeModule {
			return nil
		}
	} else if !goNumberClasses[class] {
		return nil
	}
	return c.instance(types.InstanceID{Class: class, Head: n.Instances().Name})
}

// literalDefault returns the type a literal takes when nothing else decides
// it, if m is the type of a literal: Float when a float literal has it, and
// otherwise Int. It is nil when m is not the type of a literal.
func (c *checker) literalDefault(m *types.Meta) types.Type {
	var out types.Type
	for call, li := range c.litCalls {
		if types.Resolve(call.Type) == types.Type(m) {
			if li.text != "" {
				return types.Float
			}
			out = types.Int
		}
	}
	return out
}

// notLiteral reports whether m is the type of a number literal and t cannot be
// one.
func (c *checker) notLiteral(m *types.Meta, t types.Type) bool {
	def := c.literalDefault(m)
	return def != nil && !c.numericType(t, literalClassOf(def))
}

// literalClassOf is the class that a literal with the default type def needs.
func literalClassOf(def types.Type) types.QName {
	if types.Equal(def, types.Float) {
		return types.FractionalClass
	}
	return types.NumClass
}

// numericType reports whether t could be the type of a literal of class
// (Num for integer literals, Fractional for float literals): anything but a
// known type without an instance.
func (c *checker) numericType(t types.Type, class types.QName) bool {
	z := types.Zonk(t)
	if types.ContainsError(z) {
		return true
	}
	hq, ok := types.HeadName(z)
	if !ok {
		_, isRecord := z.(*types.Record)
		_, isFunc := z.(*types.Func)
		return !isRecord && !isFunc
	}
	return c.instance(types.InstanceID{Class: class, Head: hq}) != nil || c.servedBy(class, z) != nil
}

// literalClass returns the class a number literal needs and what to call the
// literal; ok is false when e is not one.
func literalClass(e syntax.Expr) (class types.QName, what string, ok bool) {
	switch stripParens(e).(type) {
	case *syntax.IntLit:
		return types.NumClass, "an integer literal", true
	case *syntax.FloatLit:
		return types.FractionalClass, "a float literal", true
	}
	return types.QName{}, "", false
}

func isNumberLiteral(e syntax.Expr) bool {
	_, _, ok := literalClass(e)
	return ok
}

func literalNote(class types.QName) string {
	if class == types.FractionalClass {
		return "float literals have the type Float, Float32 or another type with a Fractional instance"
	}
	return "integer literals have a number type: Int, Float, another number type or a type with a Num instance"
}

func (c *checker) rangeError(span diag.Span, li litInfo, t types.Type, n *types.Number) {
	d := diag.Errorf(CodeLiteralRange, span, "the literal %s does not fit in %s", li, c.show(t)[0])
	if n != nil && !n.Float {
		lo, hi := n.Range()
		d = d.WithNote("%s holds the numbers from %s to %s", c.show(t)[0], lo, hi)
	}
	c.add(d)
}

// setNumber fills in a literal of the number type t, checking its range.
func (c *checker) setNumber(lit *core.Lit, span diag.Span, li litInfo, t types.Type, n *types.Number) {
	lit.Kind, lit.Number = core.LitNumber, n
	if con, ok := types.Resolve(t).(*types.Con); ok {
		switch con.Name {
		case types.Int.Name:
			lit.Kind, lit.Number = core.LitInt, nil
		case types.Int32.Name:
			lit.Kind, lit.Number = core.LitInt32, nil
		case types.Float.Name:
			lit.Kind, lit.Number = core.LitFloat, nil
		}
	}
	lit.Int, lit.Float = 0, 0
	if n.Float {
		f, ok := li.float(n.Bits)
		if !ok {
			c.rangeError(span, li, t, n)
			f = 0
		}
		lit.Float = f
		return
	}
	if !n.Fits(li.value, li.neg) {
		c.rangeError(span, li, t, n)
	}
	lit.Int = li.bits()
}

// finishLit turns a number literal into a core.Lit when its type is a
// known number type. Otherwise it stays a call of the class method on an Int
// or Float literal, whose own range is checked.
func (c *checker) finishLit(call *core.Call, li litInfo) core.Expr {
	t := call.Type
	if types.IsError(t) {
		return call
	}
	n := c.numberOf(t)
	if n == nil || li.text != "" && !n.Float {
		if li.text == "" && !types.Numbers[types.Int.Name].Fits(li.value, li.neg) {
			c.rangeError(call.Span, li, types.Int, types.Numbers[types.Int.Name])
		}
		if m, ok := call.Fn.(*core.Method); ok {
			c.finishInfo(&m.Info)
			c.finishDict(m.Dict)
		}
		c.finishList(call.Args)
		return call
	}
	lit := &core.Lit{Info: core.Info{Span: call.Span, Type: t}}
	c.setNumber(lit, call.Span, li, t, n)
	return lit
}

func (c *checker) finishLitPattern(p *core.PLit, li litInfo) {
	t := p.Type
	if types.IsError(t) {
		return
	}
	n := c.numberOf(t)
	if n == nil {
		c.errorf(CodeTypeMismatch, p.Span, "an integer pattern needs an integer type, not %s", c.show(t)[0])
		return
	}
	p.Lit.Type = t
	if n.Float {
		c.add(diag.Errorf(CodeFloatPattern, p.Span, "a pattern cannot match a %s: float literals are not allowed in patterns", c.show(t)[0]).
			WithNote("floats compare by IEEE rules (NaN is not equal to itself); test the value with an if instead"))
	}
	c.setNumber(p.Lit, p.Span, li, t, n)
}

// interpolate elaborates "text ${e} text": the parts joined, a String as it
// is and any other value through Show. The type of a part may be known only
// later.
func (c *checker) interpolate(x *ctx, e *syntax.InterpString) (core.Expr, types.Type) {
	show := c.classByName(types.ShowClass)
	span := e.Span()
	var parts []core.Expr
	text := func(s string) {
		if s != "" {
			parts = append(parts, &core.Lit{Info: core.Info{Span: span, Type: types.String}, Kind: core.LitString, Str: s})
		}
	}
	for i, p := range e.Exprs {
		text(e.Texts[i])
		value, t := c.infer(x, p)
		if types.IsError(t) || show == nil {
			parts = append(parts, errExpr(p.Span()))
			continue
		}
		// The part as shown; replaced by the value itself if that is a String.
		method := findMethod(show, "show")
		m := &core.Method{Info: core.Info{Span: p.Span(), Type: &types.Func{Params: []types.Type{t}, Result: types.String, Effects: types.PureRow()}},
			Class: show.Name, Name: method.Name, Index: method.Index}
		part := &core.Call{Info: core.Info{Span: p.Span(), Type: types.String}, Fn: m, Args: []core.Expr{value}}
		parts = append(parts, part)
		x.b.last = append(x.b.last, func() {
			if types.Equal(types.Zonk(t), types.String) {
				c.replaced[part] = value
				return
			}
			x.b.want(types.Constraint{Class: show.Name, Type: t}, &m.Dict, p.Span())
		})
	}
	text(e.Texts[len(e.Texts)-1])
	array := types.Apply(types.Array, types.String)
	ft := &types.Func{Params: []types.Type{array}, Result: types.String, Effects: types.PureRow()}
	join := &core.Global{Info: core.Info{Span: span, Type: ft}, Name: types.JoinStrings, Arity: 1, Scheme: types.Mono(ft)}
	return &core.Call{Info: core.Info{Span: span, Type: types.String}, Fn: join,
		Args: []core.Expr{&core.Array{Info: core.Info{Span: span, Type: array}, Elems: parts}}}, types.String
}
