package syntax

import (
	"slices"

	"kelp/internal/diag"
)

// Node is implemented by every AST node. Span covers the node's full source
// text, from its first token to its last.
type Node interface {
	Span() diag.Span
}

// Loc is embedded in every node to carry its span.
type Loc struct {
	Range diag.Span
}

// Span returns the node's span.
func (l Loc) Span() diag.Span { return l.Range }

// Name is an identifier occurrence with its own span.
type Name struct {
	Loc
	Text string
}

// QualName is a possibly qualified name: "x", "Some", "Map.insert",
// "Http.ListenAndServe", "Go.Ptr", "UsersRepository.find", "Functor.map".
// Qualifier is a module alias (the last component of an imported module
// path, its "as" alias, or the alias of a Go import), or, before a
// lower-case name, possibly an effect or a class; which one is for the
// checker to resolve. It is empty for unqualified names. A name of three
// components, "Repo.Users.find", is a Select on the QualName "Repo.Users".
type QualName struct {
	Loc
	Qualifier string    // "" when unqualified
	QualSpan  diag.Span // span of the qualifier, zero when unqualified
	Name      string
	NameSpan  diag.Span
}

// IsUpper reports whether the unqualified part is an upper-case name (a
// type, variant, class, effect or Go member): the first letter after any
// leading underscores decides (SPEC.md section 2).
func (q *QualName) IsUpper() bool { return IsUpperName(q.Name) }

// IsUpperName reports whether the first letter of name, after any leading
// underscores, is upper-case.
func IsUpperName(name string) bool {
	for i := 0; i < len(name); i++ {
		if name[i] != '_' {
			return name[i] >= 'A' && name[i] <= 'Z'
		}
	}
	return false
}

// IsPrivateName reports whether a top-level name is private to its module.
func IsPrivateName(name string) bool { return name != "" && name[0] == '_' }

// String renders the name as written.
func (q *QualName) String() string {
	if q.Qualifier == "" {
		return q.Name
	}
	return q.Qualifier + "." + q.Name
}

// Comment is a "// ..." or "/// ..." comment. Text includes the leading
// slashes and excludes the line break. Documentation comments are also
// stored, without their slashes, in the Doc field of what they document.
type Comment struct {
	Loc
	Text string
}

// ---------------------------------------------------------------------------
// Modules and imports

// Module is a parsed source file. The module's name is not part of the AST:
// the driver derives it from the file's path under its source root.
type Module struct {
	Loc
	File string
	src  []byte
	// Doc is the text of the "///" lines at the top of the file, when they
	// are not directly before a declaration.
	Doc     string
	Imports []Import
	Decls   []Decl
	// Comments holds every comment of the file in source order. Comments
	// are not attached to nodes; the formatter places them by span.
	Comments []*Comment
	// Pipes are the uses of |>, which is no part of the language any more
	// (Pipe).
	Pipes []*Pipe

	unnamed []*Import
}

// Unnamed are the imports of which the module writes neither the qualifier with a dot
// after it nor a name of the list.
func (m *Module) Unnamed() []*Import { return m.unnamed }

// Mentions reports whether the source has one of the names outside of its imports,
// comments and strings.
func (m *Module) Mentions(names map[string]bool) bool {
	toks, _ := Lex(m.File, m.src)
	return slices.ContainsFunc(toks, func(t Token) bool {
		return (t.Kind == UpperIdent || t.Kind == LowerIdent) && names[t.Text] &&
			t.Span.Start.Offset >= m.Imports[len(m.Imports)-1].Range.End.Offset
	})
}

// Text is the source at a span of the module, for a fix that moves it.
func (m *Module) Text(s diag.Span) string { return string(m.src[s.Start.Offset:s.End.Offset]) }

// Part is a module with one declaration of m, or with a shorter form of it, to
// be printed alone. Its comments are to be some of m's.
func (m *Module) Part(d Decl, comments []*Comment) *Module {
	return &Module{Loc: Loc{Range: d.Span()}, File: m.File, src: m.src, Decls: []Decl{d}, Comments: comments}
}

// ImportKind distinguishes the import forms of SPEC.md section 3.
type ImportKind uint8

const (
	// ImportModule is "import A.B.C": qualified access as C.name.
	ImportModule ImportKind = iota
	// ImportAlias is "import A.B.C as M": qualified access as M.name.
	ImportAlias
	// ImportNames is "import A.B.C (T, ...)": the listed types, classes and
	// effects are also in scope unqualified; qualified access as C.name stays
	// available. It may
	// be combined with an alias ("import A.B as M (x)"), which then replaces
	// C as the qualifier; Alias is set in that case.
	ImportNames
	// ImportGo is `import go "path" as Name`.
	ImportGo
	// ImportJS is `import js "path" as Name`, reserved for the JavaScript
	// backend: it parses, and the checker reports it as unsupported.
	ImportJS
)

// Import is one import. Imports come before every declaration, each on a line
// of its own, so that ParseImports can find them with a line-based scan. Only
// the list of names may go on over further lines.
type Import struct {
	Loc
	Kind ImportKind
	// Export is set for "export import A.B (names)", which re-exports the
	// listed names. Its Kind is always ImportNames, without an Alias.
	Export bool
	// Path is the dotted module path ("Std.Map") for Kelp imports and the
	// package path ("net/http", "preact") for ImportGo and ImportJS.
	Path     string
	PathSpan diag.Span
	// Alias is the "as" name; empty when absent. Always set for ImportGo
	// and ImportJS.
	Alias     string
	AliasSpan diag.Span
	// Names lists the parenthesized names of ImportNames: upper-case names
	// only (the parser rejects others), except in a re-export, which may list
	// any visible name.
	Names []*Name
}

// Qualifier returns the name under which the import's members are
// reachable qualified: the alias if present, otherwise the last component
// of the module path.
func (im *Import) Qualifier() string {
	if im.Alias != "" {
		return im.Alias
	}
	p := im.Path
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '.' {
			return p[i+1:]
		}
	}
	return p
}

// ---------------------------------------------------------------------------
// Declarations

// Decl is a top-level declaration: *TypeDecl, *ConstDecl, *FuncDecl,
// *EffectDecl, *ClassDecl or *InstanceDecl.
type Decl interface {
	Node
	declNode()
}

// TypeParam is a type parameter of a type, effect or class declaration.
// Kinds are never written; the checker infers them.
type TypeParam struct {
	Loc
	Name string
}

// Param is a parameter "Type name", or "Type" alone (Name nil). Names are
// required where there is a body (functions, class methods with a default)
// and optional where there is none (effect operations, class methods
// without a default, natives).
type Param struct {
	Loc
	Doc  string
	Type Type
	Name *Name

	apart diag.Span // a pattern where the name stands, not reported yet
}

// Requirements is a bracketed list of requirements "[Users, Show<a>, r]":
// after the name of a function (effects, class constraints and at most one
// row variable), of a class (superclasses) or of an instance's head
// (context), before the parameters of a function type, and as the right
// side of a requirement alias. Each item is a *TypeName (an effect, a class
// or a requirement alias, possibly qualified, possibly with arguments) or a
// *TypeVar without arguments (an effect row variable). Which names are
// effects, classes or aliases is decided by the checker. Items is never
// empty in a well-formed tree ("[]" is an error); no brackets are a nil
// *Requirements. As a type argument such a list is a *RowType.
type Requirements struct {
	Loc
	Items []Type
}

// TypeDeclKind classifies a type declaration.
type TypeDeclKind uint8

const (
	// TypeProduct is "type User(String id, String name)", "type
	// Email(String)" or "type Stop": a new type with one variant, which has
	// the type's name.
	TypeProduct TypeDeclKind = iota
	// TypeVariants is "type Option<a> = None | Some(a)": a new type with two
	// or more variants.
	TypeVariants
	// TypeAlias is "type UserId = String".
	TypeAlias
	// TypeRequirements is "type App = [UsersRepository, Go]".
	TypeRequirements
)

// TypeDecl is a type declaration in any of its forms.
type TypeDecl struct {
	Loc
	Doc string
	// Opaque is set by "opaque type"; only on TypeProduct and TypeVariants.
	Opaque bool
	Name   *Name
	Params []*TypeParam
	Kind   TypeDeclKind
	// Variants is set for TypeProduct and TypeVariants, in source order (the
	// order fixes variant tags). For TypeProduct it has exactly one element,
	// whose Name is the type's Name.
	Variants []*Variant
	// Alias is set for TypeAlias.
	Alias Type
	// Reqs is set for TypeRequirements.
	Reqs *Requirements
}

// Variant is one variant of a type: "None" (Fields nil), "Some(a)" or
// "Circle(Float radius)", with "as \"external\"" after it when External is
// set, which only a type with several variants has. The fields are all named, or
// there is exactly one and it is unnamed; the parser enforces both.
type Variant struct {
	Loc
	Doc string
	// Bar is the span of the "|" written before the variant, if any.
	Bar      diag.Span
	Name     *Name
	Fields   []*FieldType
	External *StringLit
}

// ConstDecl is a top-level constant "Int answer = 42", or a native
// constant "Int answer" (Value nil, standard library only).
type ConstDecl struct {
	Loc
	Doc   string
	Type  Type
	Name  *Name
	Value Expr
}

// FuncDecl is a function: "User rename[Users](String id) { ... }".
//
// The same node is used, with restrictions the parser enforces, for:
//
//   - top-level functions: Body nil makes a native (standard library only);
//   - effect operations: Reqs nil, Body nil;
//   - class methods: Body is the optional default; Reqs are the method's own
//     extra requirements (rare).
//
// Result is nil when no result type is written: the function returns
// nothing, that is "()". A written "()" is a syntax error.
type FuncDecl struct {
	Loc
	Doc    string
	Result Type
	Name   *Name
	Reqs   *Requirements
	Params []*Param
	Body   *Block
}

// EffectDecl is "effect Name<params> { R op(T, ...), ... }". An effect
// may have no operations (the built-in Go effect is declared so).
type EffectDecl struct {
	Loc
	Doc    string
	Name   *Name
	Params []*TypeParam
	Ops    []*FuncDecl
}

// ClassDecl is "class Name<param>[supers] { methods }". Reqs are the
// superclasses; each item must resolve to a class applied to Param.
type ClassDecl struct {
	Loc
	Doc   string
	Name  *Name
	Param *TypeParam
	Reqs  *Requirements
	// Methods are in declaration order, which is the dictionary layout
	// order.
	Methods []*FuncDecl
}

// InstanceDecl is "instance Class<Type>[context] { methods }", or without the
// body "instance Class<Type>[context]", which takes the instance derived
// from the structure of an opaque type. Instances are always visible.
type InstanceDecl struct {
	Loc
	Doc     string
	Class   *QualName
	Type    Type
	Reqs    *Requirements
	Methods []*InstanceMethod
	// Derived is set when there is no body.
	Derived bool
}

// InstanceMethod is "name(a, b) { ... }": untyped parameter names and a
// block body; the types come from the class.
type InstanceMethod struct {
	Loc
	Doc    string
	Name   *Name
	Params []*Name
	Body   *Block
}

func (*TypeDecl) declNode()     {}
func (*ConstDecl) declNode()    {}
func (*FuncDecl) declNode()     {}
func (*EffectDecl) declNode()   {}
func (*ClassDecl) declNode()    {}
func (*InstanceDecl) declNode() {}

// ---------------------------------------------------------------------------
// Types

// Type is a type expression as written.
type Type interface {
	Node
	typeNode()
}

// TypeName is "Name" or "Name<T, ...>", possibly qualified ("Go.Ptr<T>",
// "Http.Request", "M.Map<K, V>"). Args is nil when no "<...>" was written.
type TypeName struct {
	Loc
	Name *QualName
	Args []Type
}

// TypeVar is a type variable "a" or an applied one "f<a>".
type TypeVar struct {
	Loc
	Name string
	Args []Type
}

// StringType is a label in a type, "\"id\"" in Field<"id", String, rest>. It
// appears only as a type argument.
type StringType struct {
	Loc
	Value string
}

// SizeType is the size of a fixed-size Go array, "32" in Go.Array<Byte, 32>.
// It appears only as a type argument.
type SizeType struct {
	Loc
	Value uint64
}

// RowType is a list of requirements as a type argument, "[Store, Go]" in
// Route<[Store, Go]>: the effects that a type parameter stands for. "[]"
// (Items empty) says none; no other list of requirements may be empty. The
// items are as in Requirements. It appears only as a type argument.
type RowType struct {
	Loc
	Items []Type
}

// TupleType is "(T1, T2, ...)" with two or more elements.
type TupleType struct {
	Loc
	Elems []Type
}

// UnitType is "()".
type UnitType struct {
	Loc
}

// ParenType is "(T)": grouping. Kept so that spans and formatting are
// faithful.
type ParenType struct {
	Loc
	Inner Type
}

// FuncType is "R fn[reqs](T, ...)". Result is nil when none is written:
// the function returns nothing ("()"). Reqs is nil when no brackets were
// written: the function is then pure, wherever the type appears.
type FuncType struct {
	Loc
	Result Type
	Reqs   *Requirements
	Params []Type
}

// RecordType is an anonymous record type "(T f, ...)" with one or more
// fields, all named and without external names.
type RecordType struct {
	Loc
	Fields []*FieldType
}

// FieldType is a field of a variant or of an anonymous record type: "T
// name", "T" (Name nil, the single unnamed field of a variant) or "T name as
// \"external\"" (External set, variants only). Name may be upper-case, so
// that Go's field names can be written.
type FieldType struct {
	Loc
	Doc      string
	Type     Type
	Name     *Name
	External *StringLit
}

func (*TypeName) typeNode()   {}
func (*TypeVar) typeNode()    {}
func (*TupleType) typeNode()  {}
func (*UnitType) typeNode()   {}
func (*ParenType) typeNode()  {}
func (*FuncType) typeNode()   {}
func (*RecordType) typeNode() {}
func (*StringType) typeNode() {}
func (*SizeType) typeNode()   {}
func (*RowType) typeNode()    {}

// ---------------------------------------------------------------------------
// Expressions

// Expr is an expression.
type Expr interface {
	Node
	exprNode()
}

// IntLit is an integer literal. Text is the source text without the sign
// ("1_000", "0xFF"); Value its value. Literals that do not fit in uint64 are
// reported by the parser. "-5" is one literal, in expressions and in
// patterns: Neg is set, Value is the magnitude and the span covers the minus
// sign. "-(5)" and "-x" are Unary{Op: OpNeg}.
type IntLit struct {
	Loc
	Text  string
	Value uint64
	Neg   bool
}

// FloatLit is a floating-point literal ("1.5", "1e9"); Neg as for IntLit,
// with Value the magnitude.
type FloatLit struct {
	Loc
	Text  string
	Value float64
	Neg   bool
}

// CharLit is a character literal "'a'"; Value is one Unicode scalar value.
type CharLit struct {
	Loc
	Value rune
}

// StringLit is a string literal without interpolation; Value has escapes
// decoded and, for a multi-line literal (Multi), indentation stripped.
type StringLit struct {
	Loc
	Value string
	Multi bool
}

// InterpString is a string with interpolation, "hello ${name}!": the text
// Texts[0], Exprs[0], Texts[1], ..., Exprs[n-1], Texts[n]. Texts has one
// element more than Exprs, and Exprs is never empty. Texts are decoded as in
// StringLit.
type InterpString struct {
	Loc
	Texts []string
	Exprs []Expr
	Multi bool
}

// BoolLit is True or False.
type BoolLit struct {
	Loc
	Value bool
}

// UnitLit is "()".
type UnitLit struct {
	Loc
}

// Ident is a reference to a value, variant, effect operation or Go member:
// "x", "Some", "Map.insert", "Http.Get". What it refers to is decided by
// the checker.
type Ident struct {
	Loc
	Name *QualName
}

// Call is "f(a, b)", and also a constructor applied to its fields:
// "Some(42)", "User(id = \"1\", name)", "User(...user, name = \"Anna\")".
// Fn may be any expression, including a field access ("db.Ping()" is
// Call{Fn: Select{db, Ping}}). x.f(y) is a Call with a Select as its Fn, whatever
// f is.
//
// Named arguments and Spread appear only when Fn is an *Ident with an
// upper-case name (the parser rejects them elsewhere). Whether that name is
// a constructor, a Go struct or interface, a Go function or a Go conversion
// is for the checker, and so is the meaning of an unnamed argument that is a
// bare lower-case name: when the constructor's fields are named it stands
// for "name = name". When an argument is named or Spread is set, the
// parser guarantees that every unnamed argument is such a bare name.
//
// Dot is set by the checker only, on a call f(x, y) that it has written out from
// the call x.f(y), which Dot is.
type Call struct {
	Loc
	Fn Expr
	// TypeArgs are the type arguments written after an upper-case name, as in
	// Reflect.TypeFor<Int>(); nil when there are none. Only Go functions and
	// types take them.
	TypeArgs []Type
	// Spread is e in "C(...e, ...)", nil when absent. It is always written
	// first.
	Spread Expr
	Args   []*Arg
	Dot    *Call
}

// Arg is an argument of a Call: "value", or "name = value" (Name set, of
// either case).
type Arg struct {
	Loc
	Name  *Name
	Value Expr
}

// BareName returns the name of an argument written as a bare, unqualified
// lower-case name, the shorthand for a named field, and "" otherwise.
func (a *Arg) BareName() string {
	if id, ok := a.Value.(*Ident); ok && a.Name == nil && id.Name.Qualifier == "" && !id.Name.IsUpper() {
		return id.Name.Name
	}
	return ""
}

// Lambda is "(p, ...) -> body". Its parameters are all typed or all
// untyped.
type Lambda struct {
	Loc
	Params []*LambdaParam
	Body   Expr
	// With is set for the rest of a block after a step "with x = f(y)": the
	// step is the call f(y, (x) -> { rest }), the result of its block, and this
	// lambda is its last argument. The call, the argument and the lambda have the
	// range of the step alone, the line that messages speak of; Body is the
	// *Block of the steps below it.
	With bool
}

// Whole is the range of an expression, for a step "with" together with the steps
// below it, which are inside its call.
func Whole(x Expr) diag.Span {
	l, _ := x.(*Lambda)
	if c, step := WithStep(x); c != nil {
		l = step
	}
	if l == nil || !l.With {
		return x.Span()
	}
	return x.Span().Join(l.Body.Span())
}

// WithStep returns the call and the lambda of a step "with x = f(y)", or nils when
// x is something else.
func WithStep(x Expr) (*Call, *Lambda) {
	c, ok := x.(*Call)
	if !ok || len(c.Args) == 0 {
		return nil, nil
	}
	if l, ok := c.Args[len(c.Args)-1].Value.(*Lambda); ok && l.With {
		return c, l
	}
	return nil, nil
}

// LambdaParam is "x", an irrefutable pattern "(a, b)" (Type nil), or "Int x"
// (Type set, Pattern a *VarPat or *WildcardPat).
type LambdaParam struct {
	Loc
	Type    Type
	Pattern Pattern
}

// Block is "{ step \n step \n result }". Stmts are the steps before the
// final expression; Result is the final expression. It is nil when the last
// step is "_ = e", which gives nothing: the value is then "()". A block that
// ends with any other binding is a syntax error, as is an empty block.
//
// Braces in expression position are always a block. A step "with f(x)" makes the
// steps after it a block of their own, without braces: see Lambda.With.
type Block struct {
	Loc
	Stmts  []Stmt
	Result Expr
}

// Discards reports whether a step is "_ = e", without a type.
func Discards(s Stmt) bool {
	b, ok := s.(*BindStmt)
	if !ok || b.Type != nil {
		return false
	}
	_, ok = b.Pattern.(*WildcardPat)
	return ok
}

// If is "if c { a } else { b }". Else is nil when no else branch was
// written (legal only at type "()"); it is a *Block, or an *If for "else if".
type If struct {
	Loc
	Cond Expr
	Then *Block
	Else Expr
}

// Match is "match e { arms }". Arms are *PatternArm, *OpArm and at most one
// *ElseArm, which must come last. A match with at least one OpArm handles
// effects (SPEC.md section 7): Scrutinee is evaluated under the handler,
// the OpArms are the handler's clauses, and the PatternArms and ElseArm
// receive the computation's final result.
type Match struct {
	Loc
	Scrutinee Expr
	Arms      []Arm
}

// Arm is a match arm: *PatternArm, *OpArm or *ElseArm.
type Arm interface {
	Node
	armNode()
}

// PatternArm is "pattern -> body" or "pattern if guard -> body" (Guard
// set). Its pattern is never a bare variable or "_" (that is what ElseArm is
// for); the parser rejects those. A *TypePat makes it a type-test arm.
type PatternArm struct {
	Loc
	Pattern Pattern
	Guard   Expr
	Body    Expr
}

// OpArm is "Effect.op(p, ...) -> body". Effect may be qualified by a module
// ("Repo.Users.find(id)"). The parentheses are always written. Params are
// irrefutable patterns, one per operation parameter.
type OpArm struct {
	Loc
	Effect *QualName
	Op     *Name
	Params []Pattern
	Body   Expr
}

// ElseArm is "else -> body" or "else name -> body" (Name non-nil).
type ElseArm struct {
	Loc
	Name *Name
	Body Expr
}

func (*PatternArm) armNode() {}
func (*OpArm) armNode()      {}
func (*ElseArm) armNode()    {}

// RecordLit is an anonymous record "(f = e, ...)", or one built from
// another value, "(...base, f = e)" (Spread set, always written first;
// Fields may then be empty). Every field is named. Field order is source
// order.
type RecordLit struct {
	Loc
	Spread Expr
	Fields []*FieldInit
}

// FieldInit is "name = value"; the name may be of either case.
type FieldInit struct {
	Loc
	Name  *Name
	Value Expr
}

// Select is "x.name": a record field, or a Go field or method. A
// qualified name such as "Map.insert" is never a Select; the parser
// produces an Ident with a qualifier whenever the left side is a single
// upper-case identifier. In "Repo.Users.find" the Select's X is the Ident
// "Repo.Users", which the checker may resolve to an effect or a class.
type Select struct {
	Loc
	X        Expr
	Name     string
	NameSpan diag.Span
}

// Tuple is "(a, b, ...)" with two or more elements.
type Tuple struct {
	Loc
	Elems []Expr
}

// Array is "[a, b, ...]".
type Array struct {
	Loc
	Elems []Expr
}

// Paren is "(e)". Kept so spans and formatting are faithful.
type Paren struct {
	Loc
	Inner Expr
}

// Pipe is "x |> f(y)" (which meant f(x, y)) or "x |> f" (which meant f(x)). It is
// no part of the language: the parser reads it without an error, and the checker
// says how it is written, since that depends on the type of x.
type Pipe struct {
	Loc
	Left  Expr
	Right Expr
}

// BinaryOp is a binary operator.
type BinaryOp uint8

// Binary operators, in SPEC.md precedence order from lowest.
const (
	OpOr     BinaryOp = iota // ||
	OpAnd                    // &&
	OpEq                     // ==
	OpNe                     // !=
	OpLt                     // <
	OpLe                     // <=
	OpGt                     // >
	OpGe                     // >=
	OpAppend                 // ++
	OpAdd                    // +
	OpSub                    // -
	OpMul                    // *
	OpDiv                    // /
	OpMod                    // %
)

var binaryOpNames = [...]string{"||", "&&", "==", "!=", "<", "<=", ">", ">=", "++", "+", "-", "*", "/", "%"}

// String returns the operator's spelling.
func (op BinaryOp) String() string { return binaryOpNames[op] }

// Binary is "a op b".
type Binary struct {
	Loc
	Op    BinaryOp
	OpPos diag.Span
	Left  Expr
	Right Expr
}

// UnaryOp is a prefix operator.
type UnaryOp uint8

const (
	// OpNeg is unary "-", the Num negate method.
	OpNeg UnaryOp = iota
	// OpNot is "!", Bool only.
	OpNot
)

// Unary is "-x" or "!x".
type Unary struct {
	Loc
	Op UnaryOp
	X  Expr
}

// Abort is "abort e". Valid only inside an operation arm's body.
type Abort struct {
	Loc
	Value Expr
}

func (*IntLit) exprNode()       {}
func (*FloatLit) exprNode()     {}
func (*StringLit) exprNode()    {}
func (*CharLit) exprNode()      {}
func (*InterpString) exprNode() {}
func (*BoolLit) exprNode()      {}
func (*UnitLit) exprNode()      {}
func (*Ident) exprNode()        {}
func (*Call) exprNode()         {}
func (*Lambda) exprNode()       {}
func (*Block) exprNode()        {}
func (*If) exprNode()           {}
func (*Match) exprNode()        {}
func (*RecordLit) exprNode()    {}
func (*Select) exprNode()       {}
func (*Tuple) exprNode()        {}
func (*Array) exprNode()        {}
func (*Paren) exprNode()        {}
func (*Pipe) exprNode()         {}
func (*Binary) exprNode()       {}
func (*Unary) exprNode()        {}
func (*Abort) exprNode()        {}

// ---------------------------------------------------------------------------
// Block steps

// Stmt is a step of a block other than its final expression.
type Stmt interface {
	Node
	stmtNode()
}

// BindStmt is a binding: "x = e" (Pattern a *VarPat), "User admin = e"
// (Type set, Pattern a *VarPat or *WildcardPat), or "(a, b) = e" /
// "User(id, name) = e" (Pattern irrefutable). A step is a binding exactly when it has an "="
// at bracket depth 0. Binding a name already bound locally is an error
// (check.CodeRebinding); "_ = e" discards.
type BindStmt struct {
	Loc
	Type    Type
	Pattern Pattern
	Value   Expr
}

// ExprStmt is an expression used as a step; its type must be "()".
type ExprStmt struct {
	Loc
	X Expr
}

func (*BindStmt) stmtNode() {}
func (*ExprStmt) stmtNode() {}

// ---------------------------------------------------------------------------
// Patterns

// Pattern is a pattern.
type Pattern interface {
	Node
	patternNode()
}

// WildcardPat is "_".
type WildcardPat struct {
	Loc
}

// VarPat binds a variable.
type VarPat struct {
	Loc
	Name string
}

// LitPat is a literal pattern: Lit is an *IntLit (possibly Neg), *CharLit,
// *StringLit, *BoolLit, *UnitLit, or a *FloatLit, which the checker rejects.
type LitPat struct {
	Loc
	Lit Expr
}

// Rest is "..." closing a pattern: the fields not mentioned are skipped
// (Name nil). In an array pattern "...rest" binds the remaining elements
// (Name set) and "..." skips them (Name nil).
type Rest struct {
	Loc
	Name *Name
}

// VariantPat is "C" (Args nil, Rest nil) or "C(p, ...)", possibly
// qualified. As in a Call, an argument that is a bare variable may be a
// positional pattern or stand for "name = name"; the checker decides from
// the variant's declaration. When an argument is named, the parser
// guarantees that every unnamed one is a bare variable.
type VariantPat struct {
	Loc
	Variant *QualName
	Args    []*FieldPat
	Rest    *Rest
}

// FieldPat is "name = p", or "p" (Name nil, only in a VariantPat).
type FieldPat struct {
	Loc
	Name    *Name
	Pattern Pattern
}

// BareName returns the variable of an unnamed field pattern that is a bare
// variable, the shorthand for a named field, and "" otherwise.
func (f *FieldPat) BareName() string {
	if v, ok := f.Pattern.(*VarPat); ok && f.Name == nil {
		return v.Name
	}
	return ""
}

// TuplePat is "(p1, p2, ...)" with two or more elements, or with at least
// one and a Rest, "(first, ...)".
type TuplePat struct {
	Loc
	Elems []Pattern
	Rest  *Rest
}

// RecordPat is "(f = p, ...)", an anonymous record pattern with at least one
// field, all named. Without Rest every field must be mentioned (checked by
// the checker).
type RecordPat struct {
	Loc
	Fields []*FieldPat
	Rest   *Rest
}

// ArrayPat is "[]", "[a, b]" or "[first, ...rest]" (Rest set, with a
// Name) or "[first, ...]" (Rest set, Name nil, at least one element). The last
// After of the elements stand after the rest: one in "[...rest, last]".
type ArrayPat struct {
	Loc
	Elems []Pattern
	Rest  *Rest
	After int
}

// AsPat is "p as name".
type AsPat struct {
	Loc
	Pattern Pattern
	Name    *Name
}

// OrPat is "p | q | ...", two or more alternatives; in match arms only.
type OrPat struct {
	Loc
	Alts []Pattern
}

// TypePat is "Type name", a test of a Go value's dynamic type. It is only
// ever the whole pattern of a PatternArm. Name is nil for "Type _", which
// tests the type and binds nothing.
type TypePat struct {
	Loc
	Type Type
	Name *Name
}

// ParenPat is "(p)".
type ParenPat struct {
	Loc
	Inner Pattern
}

func (*WildcardPat) patternNode() {}
func (*VarPat) patternNode()      {}
func (*LitPat) patternNode()      {}
func (*VariantPat) patternNode()  {}
func (*TuplePat) patternNode()    {}
func (*RecordPat) patternNode()   {}
func (*ParenPat) patternNode()    {}
func (*ArrayPat) patternNode()    {}
func (*AsPat) patternNode()       {}
func (*OrPat) patternNode()       {}
func (*TypePat) patternNode()     {}

// ---------------------------------------------------------------------------
// Error placeholders
//
// A Bad node stands for a required expression, type or pattern that failed
// to parse. It appears only when Parse also returned at least one error
// diagnostic, so a consumer that runs on a module without syntax errors
// never sees one. Its span covers the tokens that were skipped (possibly
// empty, at the position where the construct was expected). A checker that
// does run on a partial AST should give a Bad node an error type and report
// nothing more about it.

// BadExpr is an expression that failed to parse.
type BadExpr struct {
	Loc
}

// BadType is a type that failed to parse.
type BadType struct {
	Loc
}

// BadPattern is a pattern that failed to parse.
type BadPattern struct {
	Loc
}

func (*BadExpr) exprNode()       {}
func (*BadType) typeNode()       {}
func (*BadPattern) patternNode() {}
