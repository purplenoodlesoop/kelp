package syntax

import "kelp/internal/diag"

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
// "Http.ListenAndServe", "Go.Ptr". Qualifier is the module alias (the last
// component of an imported module path, or its "as" alias, or the alias of
// a Go import); it is empty for unqualified names. SPEC.md never allows a
// qualifier of more than one component in expressions or types.
type QualName struct {
	Loc
	Qualifier string    // "" when unqualified
	QualSpan  diag.Span // span of the qualifier, zero when unqualified
	Name      string
	NameSpan  diag.Span
}

// IsUpper reports whether the unqualified part starts with an upper-case
// letter (a type, variant, class, effect or Go member name).
func (q *QualName) IsUpper() bool { return q.Name != "" && q.Name[0] >= 'A' && q.Name[0] <= 'Z' }

// String renders the name as written.
func (q *QualName) String() string {
	if q.Qualifier == "" {
		return q.Name
	}
	return q.Qualifier + "." + q.Name
}

// Comment is a "// ..." comment. Text includes the leading "//" and
// excludes the line break.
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
	File    string
	Imports []Import
	Decls   []Decl
	// Comments holds every comment of the file in source order. Comments
	// are not attached to nodes; the formatter places them by span.
	Comments []*Comment
}

// ImportKind distinguishes the import forms of SPEC.md section 3.
type ImportKind uint8

const (
	// ImportModule is "import A.B.C": qualified access as C.name.
	ImportModule ImportKind = iota
	// ImportAlias is "import A.B.C as M": qualified access as M.name.
	ImportAlias
	// ImportNames is "import A.B.C (x, T, ...)": the listed names are also in
	// scope unqualified; qualified access as C.name stays available. It may
	// be combined with an alias ("import A.B as M (x)"), which then replaces
	// C as the qualifier; Alias is set in that case.
	ImportNames
	// ImportGo is `import go "path" as Name`.
	ImportGo
	// ImportJS is `import js "path" as Name`, reserved for the JavaScript
	// backend: it parses, and the checker reports it as unsupported.
	ImportJS
)

// Import is one import line. Imports come before every declaration, one
// per line, so that ParseImports can find them with a line-based scan.
type Import struct {
	Loc
	Kind ImportKind
	// Path is the dotted module path ("Std.Map") for Kelp imports and the
	// package path ("net/http", "preact") for ImportGo and ImportJS.
	Path     string
	PathSpan diag.Span
	// Alias is the "as" name; empty when absent. Always set for ImportGo
	// and ImportJS.
	Alias     string
	AliasSpan diag.Span
	// Names lists the parenthesized names of ImportNames. A listed name
	// brings every exported entity of that exact name into scope: a value, a
	// variant, a type, a class or an effect (see doc/decisions.md).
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
// and optional where there is none (variant fields, effect operations,
// class methods without a default, natives). A parameter's Type may be a
// *FuncType without requirements, which makes it effect-polymorphic
// (doc/architecture.md, "Implicit effect polymorphism").
type Param struct {
	Loc
	Type Type
	Name *Name
}

// Requirements is a brace list of requirements "{ Users, Show<a>, e }":
// before a function (effects, class constraints and at most one row
// variable), before a class (superclasses), before an instance (context),
// and before a function type. Each item is a *TypeName (an effect or a
// class, possibly qualified, possibly with arguments) or a *TypeVar
// without arguments (an effect row variable). Which items are effects and
// which are classes is decided by the checker from what the names resolve
// to. An empty list "{}" is a non-nil Requirements with no Items; absent
// braces are a nil *Requirements.
//
// Requirements is also a Type: written as a type argument where a row kind
// is expected ("Comp<{ Users }, Int>") it is an effect row.
type Requirements struct {
	Loc
	Items []Type
}

// TypeBodyKind classifies a type declaration's body.
type TypeBodyKind uint8

const (
	// TypeRecord is "type User { String id, String name }": a name for the
	// structural record type with exactly these fields. An empty body
	// "type Empty {}" is an empty record.
	TypeRecord TypeBodyKind = iota
	// TypeVariants is "type Option<a> { Some(a), None }": a new type.
	TypeVariants
	// TypeAlias is "type UserId = String".
	TypeAlias
)

// TypeDecl is a type declaration in any of its three forms. The parser
// classifies a braced body by its members: a member is a variant exactly
// when it is an upper-case identifier directly followed by "(", "," or
// "}"; otherwise it is a record field "Type name". Mixing the two is a
// syntax error (CodeMixedTypeBody).
type TypeDecl struct {
	Loc
	Export bool
	Name   *Name
	Params []*TypeParam
	Kind   TypeBodyKind
	// Fields is set for TypeRecord, in source order.
	Fields []*FieldType
	// Variants is set for TypeVariants, in source order (the order fixes
	// variant tags).
	Variants []*Variant
	// Alias is set for TypeAlias.
	Alias Type
}

// Variant is one variant of a type declaration: "None", "Some(a)" or
// "Circle(Float radius)". Fields is nil when no parentheses were written.
// Field names are optional and documentary (doc/decisions.md).
type Variant struct {
	Loc
	Name   *Name
	Fields []*Param
}

// ConstDecl is a top-level constant "Int answer = 42", or a native
// constant "Int answer" (Value nil, standard library only).
type ConstDecl struct {
	Loc
	Export bool
	Type   Type
	Name   *Name
	Value  Expr
}

// FuncDecl is a function: "export { Users } rename(String id) -> User { ... }".
//
// The same node is used, with restrictions the parser enforces, for:
//
//   - top-level functions: all fields; Body nil makes a native (standard
//     library only);
//   - effect operations: Export false, Reqs nil, Body nil;
//   - class methods: Export false; Body is the optional default; Reqs are
//     the method's own extra requirements (rare).
//
// Result is always set in a well-formed tree (a missing "-> Type" is a
// syntax error, CodeMissingResult, and the parser substitutes a BadType).
type FuncDecl struct {
	Loc
	Export bool
	Reqs   *Requirements
	Name   *Name
	Params []*Param
	Result Type
	Body   *Block
}

// EffectDecl is "effect Name<params> { op(T, ...) -> R, ... }". An effect
// may have no operations (the built-in Go effect is declared so).
type EffectDecl struct {
	Loc
	Export bool
	Name   *Name
	Params []*TypeParam
	Ops    []*FuncDecl
}

// ClassDecl is "{ supers } class Name<param> { methods }". Reqs are the
// superclasses; each item must resolve to a class applied to Param.
type ClassDecl struct {
	Loc
	Export bool
	Reqs   *Requirements
	Name   *Name
	Param  *TypeParam
	// Methods are in declaration order, which is the dictionary layout
	// order.
	Methods []*FuncDecl
}

// InstanceDecl is "{ context } instance Class<Type> { methods }". Instances
// are always exported; "export" before "instance" is a syntax error.
type InstanceDecl struct {
	Loc
	Reqs    *Requirements
	Class   *QualName
	Type    Type
	Methods []*InstanceMethod
}

// InstanceMethod is "name(a, b) { ... }": untyped parameter names and a
// block body; the types come from the class.
type InstanceMethod struct {
	Loc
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
// "Unit" is a TypeName; "()" is a UnitType.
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

// TupleType is "(T1, T2, ...)" with two or more elements.
type TupleType struct {
	Loc
	Elems []Type
}

// UnitType is "()".
type UnitType struct {
	Loc
}

// ParenType is "(T)": a parenthesized single type that is not followed by
// "->". Kept so that spans and formatting are faithful.
type ParenType struct {
	Loc
	Inner Type
}

// FuncType is "(T, ...) -> R" or "{ reqs } (T, ...) -> R". Reqs is nil when
// no braces were written: the function is then effect-polymorphic if the
// FuncType is directly the type of a declaration's parameter, and pure
// everywhere else. "{} (a) -> b" (non-nil, empty) is explicitly pure.
type FuncType struct {
	Loc
	Reqs   *Requirements
	Params []Type
	Result Type
}

// RecordType is "{ T f, ... }" (closed, Tail nil) or "{ T f, ... | r }"
// (open). "{}" in type position parses as an empty closed RecordType when
// it is not followed by "("; the checker reinterprets it as the empty
// effect row where a row kind is required.
type RecordType struct {
	Loc
	Fields []*FieldType
	Tail   *Name
}

// FieldType is "T name" inside a record type or a record type declaration.
type FieldType struct {
	Loc
	Type Type
	Name *Name
}

func (*TypeName) typeNode()     {}
func (*TypeVar) typeNode()      {}
func (*TupleType) typeNode()    {}
func (*UnitType) typeNode()     {}
func (*ParenType) typeNode()    {}
func (*FuncType) typeNode()     {}
func (*RecordType) typeNode()   {}
func (*Requirements) typeNode() {}

// ---------------------------------------------------------------------------
// Expressions

// Expr is an expression.
type Expr interface {
	Node
	exprNode()
}

// IntLit is an integer literal. Text is the source text of the digits;
// Value their value. Literals that do not fit in uint64 are reported by
// the parser. "-5" in an expression is one literal (SPEC.md section 6,
// "Further rules"): Neg is set, Value is the magnitude and the span covers
// the minus sign. In a pattern the sign is LitPat.Neg instead. "-(5)" and
// "-x" stay Unary{Op: OpNeg}.
type IntLit struct {
	Loc
	Text  string
	Value uint64
	Neg   bool
}

// FloatLit is a floating-point literal; Neg as for IntLit, with Value the
// magnitude.
type FloatLit struct {
	Loc
	Text  string
	Value float64
	Neg   bool
}

// StringLit is a string literal; Value has escapes decoded.
type StringLit struct {
	Loc
	Value string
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

// Call is "f(a, b)". Fn may be any expression, including a field access
// ("db.Ping()" is Call{Fn: Select{db, Ping}}).
type Call struct {
	Loc
	Fn   Expr
	Args []Expr
}

// Lambda is "(p, ...) -> body". Parameters are irrefutable patterns
// without types.
type Lambda struct {
	Loc
	Params []Pattern
	Body   Expr
}

// Block is "{ step \n step \n result }". Stmts are the steps before the
// final expression; Result is the final expression. A block whose last
// step is a binding is a syntax error, as is an empty block.
//
// In expression position the parser tells a block from a record literal
// by the rule of doc/architecture.md, "Braces". Function, method and
// branch bodies are always blocks.
type Block struct {
	Loc
	Stmts  []Stmt
	Result Expr
}

// If is "if c { a } else { b }". Else is nil when no else branch was
// written (legal only at type Unit); it is a *Block, or an *If for "else if".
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

// PatternArm is "pattern -> body". Its pattern is never a bare variable or
// "_" (that is what ElseArm is for); the parser rejects those.
type PatternArm struct {
	Loc
	Pattern Pattern
	Body    Expr
}

// OpArm is "op(p, ...) -> body": an arm whose head is a lower-case,
// possibly qualified name ("find(id)", "Users.find(id)"). The parentheses
// are always written. Params are irrefutable patterns, one per operation
// parameter.
type OpArm struct {
	Loc
	Op     *QualName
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

// RecordLit is "{ f = e, g }". Field order is source order.
type RecordLit struct {
	Loc
	Fields []*FieldInit
}

// FieldInit is "name = value", or "name" alone (Punned), in which case the
// parser sets Value to an *Ident for the same name with the same span.
type FieldInit struct {
	Loc
	Name   *Name
	Value  Expr
	Punned bool
}

// RecordUpdate is "{ ...base, f = e, g }". The spread comes first.
type RecordUpdate struct {
	Loc
	Base   Expr
	Fields []*FieldInit
}

// Select is "x.name": a record field, or a Go field or method. A
// qualified name such as "Map.insert" is never a Select; the parser
// produces an Ident with a qualifier whenever the left side is a single
// upper-case identifier.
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

// Pipe is "x |> f(y)" (meaning f(x, y)) or "x |> f" (meaning f(x)). The
// checker desugars it; the AST keeps it for error spans and the formatter.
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
func (*BoolLit) exprNode()      {}
func (*UnitLit) exprNode()      {}
func (*Ident) exprNode()        {}
func (*Call) exprNode()         {}
func (*Lambda) exprNode()       {}
func (*Block) exprNode()        {}
func (*If) exprNode()           {}
func (*Match) exprNode()        {}
func (*RecordLit) exprNode()    {}
func (*RecordUpdate) exprNode() {}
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
// (Type set, Pattern a *VarPat), or "(a, b) = e" / "{ id, name } = e"
// (Pattern irrefutable). A step is a binding exactly when it has an "="
// at bracket depth 0. Binding a name already bound locally is an error
// (check.CodeRebinding); "_ = e" discards.
type BindStmt struct {
	Loc
	Type    Type
	Pattern Pattern
	Value   Expr
}

// ExprStmt is an expression used as a step; its type must be Unit.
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

// LitPat is a literal pattern: Lit is an *IntLit, *FloatLit, *StringLit,
// *BoolLit or *UnitLit. Neg is set for a negative number ("-1").
type LitPat struct {
	Loc
	Lit Expr
	Neg bool
}

// VariantPat is "C(p, ...)" or "C" (Args nil), possibly qualified.
type VariantPat struct {
	Loc
	Variant *QualName
	Args    []Pattern
}

// TuplePat is "(p1, p2, ...)" with two or more elements.
type TuplePat struct {
	Loc
	Elems []Pattern
}

// RecordPat is "{ f = p, g }". Record patterns are open: fields not named
// are ignored.
type RecordPat struct {
	Loc
	Fields []*FieldPat
}

// FieldPat is "name = p", or "name" alone (Punned), in which case the
// parser sets Pattern to a *VarPat of the same name and span.
type FieldPat struct {
	Loc
	Name    *Name
	Pattern Pattern
	Punned  bool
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

// ---------------------------------------------------------------------------
// Error placeholders (added by the parser engineer; additive)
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
