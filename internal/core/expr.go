package core

import (
	"math"

	"kelp/internal/diag"
	"kelp/internal/types"
)

// Info is embedded in every expression and pattern: its source span (for
// //line directives and runtime messages) and its zonked type.
type Info struct {
	Span diag.Span
	Type types.Type
}

func (i *Info) info() *Info { return i }

// Expr is a core expression.
type Expr interface {
	info() *Info
	exprNode()
}

// SpanOf returns the span of an expression or pattern.
func SpanOf(n interface{ info() *Info }) diag.Span { return n.info().Span }

// TypeOf returns the type of an expression or pattern.
func TypeOf(n interface{ info() *Info }) types.Type { return n.info().Type }

// LitKind is the type of a literal, which fixes its Go representation.
type LitKind uint8

const (
	LitInt    LitKind = iota // Int: int64, value in Lit.Int
	LitInt32                 // Int32: int32, value in Lit.Int
	LitFloat                 // Float: float64, value in Lit.Float
	LitString                // String: string, value in Lit.Str
	LitBool                  // Bool: bool, value in Lit.Bool
	LitUnit                  // (): struct{}{}
	LitChar                  // Char: a Unicode scalar value in Lit.Int
	// LitNumber is a literal of any other number type: Lit.Number describes it,
	// or for a Go named number type its underlying type, and Info.Type is the
	// type itself. The value is in Lit.Float for a float type and otherwise in
	// Lit.Int, which for an unsigned type holds the bits of the uint64.
	LitNumber
)

// Lit is a literal at a known type. An integer literal whose type is a
// Num-constrained variable is not a Lit but a call of the Num fromInt
// method on an Int Lit.
type Lit struct {
	Info
	Kind  LitKind
	Int   int64
	Float float64
	Str   string
	Bool  bool
	// Number is set for LitNumber.
	Number *types.Number
}

// Local references a local variable.
type Local struct {
	Info
	Var *Var
}

// Global references a top-level Def of this or another module (including
// natives and class default methods). If the Def has dictionary
// parameters, the Global appears only as the Fn of a DictApp.
type Global struct {
	Info
	Name types.QName
	// Arity is the referenced Def's arity (len(Params)), or -1 when it is
	// a value. It is copied here because the Def may live in another
	// module and the instantiated Type cannot tell a function from a value
	// whose type variable was instantiated to a function.
	Arity int
	// Dicts is the number of the Def's dictionary parameters.
	Dicts int
	// TypeArgs instantiates the referenced Def's Scheme.Vars, in order
	// (doc/decisions-check.md, "Type arguments" for higher-kinded and row
	// variables).
	TypeArgs []types.Type
	// Scheme is the referenced Def's declared scheme, uninstantiated:
	// TypeArgs instantiate its Vars. The typed emitter derives the callee's
	// Go signature from it (which effects are typed handler parameters and
	// which come from the row tail), since the Def may live in another
	// module and Info.Type is instantiated with its rows opened.
	Scheme *types.Scheme
}

// DictApp applies dictionaries to a Global or Method that takes them. The
// result is the function (or value) with its dictionaries supplied. When
// it is the Fn of a Call, the emitter calls the target directly with the
// dictionaries prepended to the arguments.
type DictApp struct {
	Info
	Fn    Expr
	Dicts []Dict
}

// Method selects a method from a dictionary of class Class. Index is the
// method's position in the class (types.MethodInfo.Index).
type Method struct {
	Info
	Dict  Dict
	Class types.QName
	Name  string
	Index int
	// TypeArgs instantiates the method's own variables
	// (types.MethodInfo.Scheme.Vars), in order; the class parameter is
	// fixed by the dictionary.
	TypeArgs []types.Type
}

// Call calls a Kelp function value with exactly as many arguments as its
// arity. The emitter calls directly when Fn is a Global or a DictApp of a
// Global, and through the function value otherwise.
type Call struct {
	Info
	Fn   Expr
	Args []Expr
	// Unique is written only by the optimizer: Unique[i] says that
	// argument i is not shared, so the callee may consume it. Nil means
	// nothing is known.
	Unique []bool
	// Literal is written only by the optimizer, on the call that
	// converts a number literal which some number type does not hold: the
	// literal, for the message (RunTimeLiteral).
	Literal *Lit
}

// RunTimeLiteral recognises the conversion of a number literal that some
// number type does not hold to a type known only at run time, Num.fromInt or
// Fractional.fromFloat applied to it, and returns the literal: a range failure
// there reports the literal and its location.
func RunTimeLiteral(c *Call) *Lit {
	if c.Literal != nil {
		return c.Literal
	}
	m, ok := c.Fn.(*Method)
	if !ok || len(c.Args) != 1 {
		return nil
	}
	l, ok := c.Args[0].(*Lit)
	if !ok {
		return nil
	}
	switch (types.MethodRef{Class: m.Class, Method: m.Name}) {
	case types.FromInt:
		if l.Kind == LitInt && (l.Int < 0 || l.Int > math.MaxInt8) {
			return l
		}
	case types.FromFloat:
		if l.Kind == LitFloat && math.Abs(l.Float) > math.MaxFloat32 {
			return l
		}
	}
	return nil
}

// Perform calls an effect operation: the emitter looks up the innermost
// handler frame for Effect and calls clause Index (doc/architecture.md,
// "Effects at runtime"). For the operations of types.TestEffect the emitter
// passes the call site (Info.Span) as one extra trailing argument, so the
// test runner can report where an assert failed.
type Perform struct {
	Info
	Effect types.QName
	Op     string
	Index  int
	Args   []Expr
	// TypeArgs instantiates the effect's Params, then the operation's own
	// Vars, in order.
	TypeArgs []types.Type
}

// GoCall calls a Go function (Recv nil) or method (Recv set). Obj.Func is
// the conversion plan: Args holds the fixed arguments followed by the
// variadic extras, each converted with Obj.Func.Params[i] or
// Obj.Func.Variadic. Results are converted, nil-checked and, when
// Obj.Func.Error is set, the error result performs the Fail effect's raise
// operation.
type GoCall struct {
	Info
	Obj  *types.GoObject
	Recv Expr
	Args []Expr
	// Exits is written only by the optimizer, for a function whose
	// error it handles in place: the value of the call is then of the type Exits,
	// built with its first variant from the result or its second from the
	// error, and Fail is not performed.
	Exits *types.DataInfo
	// Optional: a result that may be nil arrives as an Option instead of being
	// checked for nil.
	Optional bool
	// Calm is written only by the optimizer: the call was in a function that does
	// not require Async, so it is none that a cancelled task ends at, wherever that
	// function's code is now. What a call before it has opened may be known to nobody
	// yet who would close it.
	Calm bool
}

// GoRead reads a Go package variable or constant (Recv nil) or a field
// (Recv set); Obj.Value is the conversion plan.
type GoRead struct {
	Info
	Obj  *types.GoObject
	Recv Expr
	// Optional is as in GoCall.
	Optional bool
}

// GoBuildKind says what a GoBuild does.
type GoBuildKind uint8

const (
	// GoConvert converts Base between its Kelp form and the Go type Go as
	// Plan says, to Go when ToGo is set.
	GoConvert GoBuildKind = iota
	// GoStruct builds a struct of type Go from Fields; the other fields are
	// those of Base, or zero when Base is nil. With Ptr the value is a
	// pointer to the new struct.
	GoStruct
	// GoImplement builds a value of the interface type Go from one function
	// per method.
	GoImplement
	// GoUpdate sets Fields of the struct behind the pointer Base.
	GoUpdate
	// GoNil is the nil of type Go.
	GoNil
	// GoAssign is the Go value Base as a value of the type Go, to which Go
	// can assign it: an interface that it implements, or a named func type.
	GoAssign
)

// GoBuild makes or changes a Go value.
type GoBuild struct {
	Info
	Kind   GoBuildKind
	Go     types.GoType
	Base   Expr
	Fields []GoSet
	Plan   types.GoValue
	ToGo   bool
	Ptr    bool
	// Alias is the package and the name of an alias by which the program calls
	// Go, a type that has no other name generated code can write.
	Alias [2]string
}

// GoSet gives a struct field a value, or an interface method a function.
type GoSet struct {
	Name  string
	Plan  types.GoValue
	Value Expr
}

// Construct builds a value of a declared type. Args are in declaration
// order, one per field. Constructors used as function values are
// eta-expanded into a Lambda around a Construct by the checker.
type Construct struct {
	Info
	Data types.QName
	Ctor string
	Tag  int
	Args []Expr
	// TypeArgs instantiates the data type's Params, in order.
	TypeArgs []types.Type
}

// CaseView builds the view of a type with several variants from one variant:
// Variants(OtherCase(...OtherCase(IsCase(Fields)))) with Index times
// OtherCase. It and CaseSwitch occur in the functions of Derived only, whose
// size would otherwise grow with the square of the number of variants.
type CaseView struct {
	Info
	Index  int
	Fields Expr
}

// CaseSwitch takes such a view apart: the arm of its variant, with Var bound
// to the view of the variant's fields. There is an arm for every variant.
type CaseSwitch struct {
	Info
	View Expr
	Arms []*CaseArm
}

// CaseArm is one variant of a CaseSwitch.
type CaseArm struct {
	Var  *Var
	Body Expr
}

// Lambda is an anonymous function of arity len(Params).
type Lambda struct {
	Info
	Params []*Var
	Body   Expr
	// Calm is as in GoCall, for the calls and rounds of the function.
	Calm bool
}

// Block evaluates Stmts in order, then Result.
type Block struct {
	Info
	Stmts  []Stmt
	Result Expr
}

// If is a conditional. Else is never nil: the checker supplies a () Lit
// when the source has no else branch.
type If struct {
	Info
	Cond, Then, Else Expr
}

// Match tests Arms in order against the value of Scrutinee (evaluated
// once) and evaluates the body of the first arm whose pattern matches and
// whose guard, if it has one, is true. A guard is pure, but it may crash or
// not end, so it is evaluated only when its pattern matches and no arm
// before it was taken.
// Patterns stay nested: core does not compile matches into decision trees.
// The checker has proved the arms exhaustive, so the emitter ends the
// sequence with an unreachable panic (rt.Unreachable).
type Match struct {
	Info
	Scrutinee Expr
	Arms      []*Arm
}

// Arm is one arm of a Match.
type Arm struct {
	Span diag.Span
	Pat  Pattern
	// Guard is a pure condition over the pattern's variables; nil when the
	// arm has none.
	Guard Expr
	Body  Expr
}

// BoolOpKind is a Bool operator.
type BoolOpKind uint8

const (
	And BoolOpKind = iota // X && Y, short-circuit
	Or                    // X || Y, short-circuit
	Not                   // !X; Y is nil
)

// BoolOp is a built-in Bool operator.
type BoolOp struct {
	Info
	Op   BoolOpKind
	X, Y Expr
}

// Tuple builds a tuple of two or more elements.
type Tuple struct {
	Info
	Elems []Expr
}

// Array builds an array.
type Array struct {
	Info
	Elems []Expr
}

// Field is a labelled expression of an anonymous record or an update.
type Field struct {
	Label string
	Value Expr
}

// Record builds an anonymous record. Fields are in source order, which is
// evaluation order; labels are unique.
type Record struct {
	Info
	Fields []Field
}

// Select reads the named field Label of an anonymous record, or of a type
// with one variant.
type Select struct {
	Info
	Record Expr
	Label  string
	// Data names the declared type Record belongs to; it is zero when
	// Record is an anonymous record.
	Data types.QName
}

// Update copies Record with Fields replaced, "User(...user, name = x)".
// Record and the result have the same type, an anonymous record or a type
// with one variant, and every label is a field of it. Fields are evaluated
// after Record, in source order. A "..." that changes the type is not an
// Update but a Construct or Record whose missing fields are Selects of a
// bound variable.
type Update struct {
	Info
	Record Expr
	Fields []Field
	// Data names the declared type, as in Select.
	Data types.QName
	// InPlace is written only by the optimizer: the record is not
	// shared, so it may be updated in place.
	InPlace bool
}

// Handle evaluates Body under a new handler frame for Effects. It is what a
// handling match (a source match with operation arms) elaborates to: the
// operation arms become Effects' clauses, and the pattern and else arms
// become the Return clause, whose body is an ordinary Match on the result.
// A handling match with no result arms has no Return clause.
//
// ID is unique within the module and identifies this handle expression to
// the Abort nodes in its clauses. Each clause body runs in the context
// where the handle is written: the emitter passes the outer context to
// clause closures, and the value of an operation clause is returned to the
// operation's caller.
type Handle struct {
	Info
	ID      int
	Body    Expr
	Effects []*Handler
	// Return transforms the body's normal result; nil when absent.
	Return *ReturnClause
	// Calm is as in GoCall, for the beginning of the arms.
	Calm bool
}

// Handler handles one effect: one clause per operation, in operation
// index order.
type Handler struct {
	Effect  types.QName
	Clauses []*Clause
	// TypeArgs instantiates the effect's Params, in order: the label this
	// handler removes is Effect<TypeArgs...>.
	TypeArgs []types.Type
}

// Clause handles one operation.
type Clause struct {
	Span   diag.Span
	Op     string
	Index  int
	Params []*Var
	Body   Expr
}

// ReturnClause receives the handled computation's normal result.
type ReturnClause struct {
	Span  diag.Span
	Param *Var
	Body  Expr
}

// Abort abandons the computation of the Handle with ID Handle, which then
// evaluates to Value. It appears only inside that handle's clauses
// (possibly nested in lambdas there).
type Abort struct {
	Info
	Handle int
	Value  Expr
}

// Convert converts between a number type and a Go named number type over it,
// or Go's int or uint, which use its instances (DictInst.As). Only the
// optimizer makes it, where it resolves a method of such an instance.
type Convert struct {
	Info
	X Expr
}

// Checkpoint ends a cancelled task, in code that requires Async; its value is
// (). Only the optimizer makes it, where it puts the code of an arm in
// the place of an operation.
type Checkpoint struct {
	Info
}

// Prim is an operator of Go on numbers, characters or strings: a comparison,
// or an arithmetic operator that cannot crash. Only the optimizer makes
// it.
type Prim struct {
	Info
	Op   string
	X, Y Expr
}

// Catch evaluates Body, whose value is its own unless an Exit with the same
// number inside, and in the same function, ends it with another. It is what
// the optimizer makes of a handler whose arms abort, and of code that is
// reached in several ways. ID is unique in the module.
type Catch struct {
	Info
	ID   int
	Body Expr
}

// Exit ends the Catch with number ID, whose value is then Value. The Exit
// itself has any type, since it has no value. Its Value is in tail position when
// the Catch is.
type Exit struct {
	Info
	ID    int
	Value Expr
}

func (*Lit) exprNode()        {}
func (*Local) exprNode()      {}
func (*Global) exprNode()     {}
func (*DictApp) exprNode()    {}
func (*Method) exprNode()     {}
func (*Call) exprNode()       {}
func (*Perform) exprNode()    {}
func (*GoCall) exprNode()     {}
func (*GoRead) exprNode()     {}
func (*GoBuild) exprNode()    {}
func (*Construct) exprNode()  {}
func (*Lambda) exprNode()     {}
func (*Block) exprNode()      {}
func (*If) exprNode()         {}
func (*Match) exprNode()      {}
func (*BoolOp) exprNode()     {}
func (*Tuple) exprNode()      {}
func (*Array) exprNode()      {}
func (*Record) exprNode()     {}
func (*Select) exprNode()     {}
func (*Update) exprNode()     {}
func (*Handle) exprNode()     {}
func (*Abort) exprNode()      {}
func (*CaseView) exprNode()   {}
func (*CaseSwitch) exprNode() {}
func (*Convert) exprNode()    {}
func (*Checkpoint) exprNode() {}
func (*Prim) exprNode()       {}
func (*Catch) exprNode()      {}
func (*Exit) exprNode()       {}

// ---------------------------------------------------------------------------
// Block steps

// Stmt is a step of a Block.
type Stmt interface {
	stmtNode()
}

// Let binds an irrefutable pattern: a source binding "x = e",
// "Type x = e" or "(a, b) = e".
//
// Rec is set when Value is a Lambda that calls itself: Pat is then a PVar
// whose variable is in scope in Value.
type Let struct {
	Span  diag.Span
	Pat   Pattern
	Value Expr
	Rec   bool
}

// Do evaluates an expression of type () for its effects.
type Do struct {
	X Expr
}

func (*Let) stmtNode() {}
func (*Do) stmtNode()  {}

// ---------------------------------------------------------------------------
// Dictionaries

// Dict is a dictionary expression.
type Dict interface {
	dictNode()
}

// DictRef references a dictionary parameter in scope.
type DictRef struct {
	Var *DictVar
}

// DictInst is the dictionary of an instance, with the dictionaries for its
// context supplied in the instance's Context order.
type DictInst struct {
	ID types.InstanceID
	// Module declares the instance (types.InstanceInfo.Module); its Go
	// package holds core.InstanceIdent(ID).
	Module string
	Args   []Dict
	// TypeArgs instantiates the instance's Vars (types.InstanceInfo.Vars),
	// in order.
	TypeArgs []types.Type
	// Info describes a written instance, which can be of another module.
	Info *types.InstanceInfo
	// Derived is the type that a derived instance is used at, nil for a written
	// instance. One of another module can have methods without a function of
	// their own, so they are called through the dictionary.
	Derived types.Type
	// As is set when the dictionary serves another number type than the one the
	// instance is for, through conversion: Go's int and uint, which use the
	// instances of Int and UInt64, and Go named number types, which use those of
	// their underlying type. ID.Head is the instance's own type.
	As types.Type
}

// DictSuper projects superclass dictionary Index (in the class's Supers
// order) out of dictionary Of, whose class is Class.
type DictSuper struct {
	Of    Dict
	Class types.QName
	Index int
}

// DictKnown is the dictionary of the class Known for a label: its only
// method returns Label, an expression without variables.
type DictKnown struct {
	// Type is the label.
	Type  types.Type
	Label Expr
}

func (*DictKnown) dictNode() {}
func (*DictRef) dictNode()   {}
func (*DictInst) dictNode()  {}
func (*DictSuper) dictNode() {}

// ---------------------------------------------------------------------------
// Patterns

// Pattern is a core pattern. Patterns are nested as written.
type Pattern interface {
	info() *Info
	patternNode()
}

// PWild matches anything.
type PWild struct {
	Info
}

// PVar matches anything and binds it.
type PVar struct {
	Info
	Var *Var
}

// PLit matches a literal (a number, Char, String, Bool or ()) by
// equality of the Go values.
type PLit struct {
	Info
	Lit *Lit
}

// PCtor matches constructor Tag of data type Data, then its fields. Args
// are in declaration order, one per field; a field the source skips with
// "..." is a PWild.
type PCtor struct {
	Info
	Data types.QName
	Ctor string
	Tag  int
	Args []Pattern
	// TypeArgs instantiates the data type's Params, in order.
	TypeArgs []types.Type
}

// PTuple matches a tuple element-wise.
type PTuple struct {
	Info
	Elems []Pattern
}

// PField is one field of a record pattern.
type PField struct {
	Label string
	Pat   Pattern
}

// PRecord matches the listed fields of an anonymous record; the others were
// skipped with "...".
type PRecord struct {
	Info
	Fields []PField
}

// PAs matches what Pat matches and binds the whole value.
type PAs struct {
	Info
	Var *Var
	Pat Pattern
}

// POr matches when one of two or more alternatives does. Each binds the
// same *Var values. The first alternative that matches binds them, and a
// guard that is false then leaves the arm: later alternatives are not tried.
// It occurs in match arms only.
type POr struct {
	Info
	Alts []Pattern
}

// PArray matches an array of exactly len(Elems) elements or, with HasRest,
// of at least as many. The last After of Elems match the last elements of the
// array then. Rest is bound to the array of the remaining elements; it is nil
// when they are only skipped.
type PArray struct {
	Info
	Elems   []Pattern
	HasRest bool
	After   int
	Rest    *Var
}

// PGoType matches a value of a Go interface type (Info.Type) whose dynamic
// type is, or implements, Value.Go. Value is the conversion plan of the
// value found, as for a value that comes from Go. Var is nil for "_". It is
// only ever the whole pattern of an arm.
type PGoType struct {
	Info
	Value *types.GoValue
	Var   *Var
}

// SubPatterns returns the patterns directly inside p.
func SubPatterns(p Pattern) []Pattern {
	switch p := p.(type) {
	case *PCtor:
		return p.Args
	case *PTuple:
		return p.Elems
	case *PRecord:
		out := make([]Pattern, len(p.Fields))
		for i, f := range p.Fields {
			out[i] = f.Pat
		}
		return out
	case *PAs:
		return []Pattern{p.Pat}
	case *POr:
		return p.Alts
	case *PArray:
		return p.Elems
	}
	return nil
}

// BoundVar returns the variable that p itself binds, not one inside it; nil
// when there is none.
func BoundVar(p Pattern) *Var {
	switch p := p.(type) {
	case *PVar:
		return p.Var
	case *PAs:
		return p.Var
	case *PArray:
		return p.Rest
	case *PGoType:
		return p.Var
	}
	return nil
}

// EachPattern calls f on p and every pattern inside it.
func EachPattern(p Pattern, f func(Pattern)) {
	if p == nil {
		return
	}
	f(p)
	for _, s := range SubPatterns(p) {
		EachPattern(s, f)
	}
}

func (*PWild) patternNode()   {}
func (*PVar) patternNode()    {}
func (*PLit) patternNode()    {}
func (*PCtor) patternNode()   {}
func (*PTuple) patternNode()  {}
func (*PRecord) patternNode() {}
func (*PAs) patternNode()     {}
func (*POr) patternNode()     {}
func (*PArray) patternNode()  {}
func (*PGoType) patternNode() {}
