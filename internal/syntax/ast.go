package syntax

import "line/internal/diag"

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
// letter (a type, constructor, class, effect or Go member name).
func (q *QualName) IsUpper() bool { return q.Name != "" && q.Name[0] >= 'A' && q.Name[0] <= 'Z' }

// String renders the name as written.
func (q *QualName) String() string {
	if q.Qualifier == "" {
		return q.Name
	}
	return q.Qualifier + "." + q.Name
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
}

// ImportKind distinguishes the four import forms of SPEC.md section 3.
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
)

// Import is one import line. Imports come before every declaration, one
// per line, so that ParseImports can find them with a line-based scan.
type Import struct {
	Loc
	Kind ImportKind
	// Path is the dotted module path ("Std.Map") for Line imports and the Go
	// import path ("net/http") for ImportGo.
	Path     string
	PathSpan diag.Span
	// Alias is the "as" name; empty when absent. Always set for ImportGo.
	Alias     string
	AliasSpan diag.Span
	// Names lists the parenthesized names of ImportNames. A listed name
	// brings every exported entity of that exact name into scope: a value, a
	// constructor, a type, a class or an effect (see doc/decisions.md).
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

// Decl is a top-level declaration.
type Decl interface {
	Node
	declNode()
}

// TypeParam is a type parameter of a type, data, effect or class
// declaration. Kinds are never written; the checker infers them.
type TypeParam struct {
	Loc
	Name string
}

// Constraint is a class constraint "Class<Type>", as in "where Show<a>" or
// a superclass list.
type Constraint struct {
	Loc
	Class *QualName
	Type  Type
}

// TypeAliasDecl is "type Name<params> = Type".
type TypeAliasDecl struct {
	Loc
	Export bool
	Name   *Name
	Params []*TypeParam
	Type   Type
}

// DataDecl is "data Name<params> { C1(T, ...), C2, ... } deriving (Eq, Show)".
type DataDecl struct {
	Loc
	Export bool
	Name   *Name
	Params []*TypeParam
	Ctors  []*CtorDecl
	// Deriving lists the classes of an optional deriving clause; nil when
	// absent. Support beyond parsing is optional in v0.
	Deriving []*QualName
}

// CtorDecl is one constructor of a data declaration. Fields are positional;
// a constructor without parentheses has no fields.
type CtorDecl struct {
	Loc
	Name   *Name
	Fields []Type
}

// EffectDecl is "effect Name<params> { op: (T, ...) -> R, ... }". An
// effect may have no operations (the built-in Go effect is declared so).
type EffectDecl struct {
	Loc
	Export bool
	Name   *Name
	Params []*TypeParam
	Ops    []*OpDecl
}

// OpDecl is one operation of an effect. Type is written as a function type
// without an effect row; type variables in it other than the effect's
// parameters are quantified per operation (fail: (e) -> a).
type OpDecl struct {
	Loc
	Name *Name
	Type Type
}

// ClassDecl is "class Name<param>: Super<param>, ... { sigs and defaults }".
type ClassDecl struct {
	Loc
	Export bool
	Name   *Name
	Param  *TypeParam
	Supers []*Constraint
	// Methods are the method signatures, in declaration order. The order is
	// the dictionary layout order.
	Methods []*SigDecl
	// Defaults are default method definitions; each names a method of
	// Methods.
	Defaults []*DefDecl
}

// InstanceDecl is "instance Class<Type> where Ctx<a>, ... { defs }".
type InstanceDecl struct {
	Loc
	Class   *QualName
	Type    Type
	Context []*Constraint
	Methods []*DefDecl
}

// SigDecl is a value signature "export name: Type where C<a>, ...". It is
// also used for class method signatures (Export is then false).
type SigDecl struct {
	Loc
	Export      bool
	Name        *Name
	Type        Type
	Constraints []*Constraint
}

// DefDecl is a value definition, either "name = expr" (Params == nil) or
// "name(p, ...) = expr" (Params non-nil, possibly empty for "name() = e").
// It is also used for instance methods and class defaults.
type DefDecl struct {
	Loc
	// Export is set when "export" was written on a definition; that is
	// always an error (exported values need a signature, which carries
	// export), reported by the checker so the parser can stay permissive.
	Export bool
	Name   *Name
	Params []Pattern
	Body   Expr
}

// IsFunc reports whether the definition used the function form.
func (d *DefDecl) IsFunc() bool { return d.Params != nil }

// TestDecl is `test "name" { block }`.
type TestDecl struct {
	Loc
	Name     string // decoded string literal
	NameSpan diag.Span
	Body     *Block
}

func (*TypeAliasDecl) declNode() {}
func (*DataDecl) declNode()      {}
func (*EffectDecl) declNode()    {}
func (*ClassDecl) declNode()     {}
func (*InstanceDecl) declNode()  {}
func (*SigDecl) declNode()       {}
func (*DefDecl) declNode()       {}
func (*TestDecl) declNode()      {}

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
// "->". Kept so that spans and pretty-printing are faithful.
type ParenType struct {
	Loc
	Inner Type
}

// FuncType is "(T, ...) -> R" or "(T, ...) -> R ! Row". Effects is nil for
// a pure function (no "!"): its row is empty and closed.
type FuncType struct {
	Loc
	Params  []Type
	Result  Type
	Effects *RowType
}

// RecordType is "{ f: T, ... }" (closed, Tail nil) or "{ f: T, ... | r }"
// (open). "{}" in type position parses as an empty closed RecordType; the
// checker reinterprets it as the empty effect row where the kind requires
// a row (for example as a type argument of row kind).
type RecordType struct {
	Loc
	Fields []*FieldType
	Tail   *Name
}

// FieldType is "name: T" inside a record type.
type FieldType struct {
	Loc
	Name *Name
	Type Type
}

// RowType is an effect row: "{E1, E2<T>}" (closed), "{E1 | r}" (open) or a
// row variable alone, "r" (Effects empty, Bare true). It appears after "!"
// and, as a type argument, wherever "{" is followed by an upper-case name
// that is not followed by ":".
type RowType struct {
	Loc
	Effects []*TypeName
	Tail    *Name
	// Bare is set for the "! r" form written without braces.
	Bare bool
}

func (*TypeName) typeNode()   {}
func (*TypeVar) typeNode()    {}
func (*TupleType) typeNode()  {}
func (*UnitType) typeNode()   {}
func (*ParenType) typeNode()  {}
func (*FuncType) typeNode()   {}
func (*RecordType) typeNode() {}
func (*RowType) typeNode()    {}

// ---------------------------------------------------------------------------
// Expressions

// Expr is an expression.
type Expr interface {
	Node
	exprNode()
}

// IntLit is an integer literal. Text is the source text; Value its value.
// Literals that do not fit in uint64 are reported by the parser. Negative
// numbers are Unary{Op: Neg} around an IntLit.
type IntLit struct {
	Loc
	Text  string
	Value uint64
}

// FloatLit is a floating-point literal.
type FloatLit struct {
	Loc
	Text  string
	Value float64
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

// Ident is a reference to a value, constructor, effect operation or Go
// member: "x", "Some", "Map.insert", "Http.Get". What it refers to is
// decided by the checker.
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

// Lambda is "(p, ...) => body".
type Lambda struct {
	Loc
	Params []Pattern
	Body   Expr
}

// Block is "{ step\n step\n result }". Stmts are the steps before the
// final expression; Result is the final expression. A block whose last step
// is not an expression is a parse error, as is an empty block.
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

// Match is "match e { p => e, ... }".
type Match struct {
	Loc
	Scrutinee Expr
	Arms      []*MatchArm
}

// MatchArm is one "pattern => body" arm.
type MatchArm struct {
	Loc
	Pattern Pattern
	Body    Expr
}

// RecordLit is "{ f: e, g }". Field order is source order.
type RecordLit struct {
	Loc
	Fields []*FieldInit
}

// FieldInit is "name: value", or "name" alone (Punned), in which case the
// parser sets Value to an *Ident for the same name with the same span.
type FieldInit struct {
	Loc
	Name   *Name
	Value  Expr
	Punned bool
}

// RecordUpdate is "{ ...base, f: e, ... }". The spread comes first.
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

// Paren is "(e)". Kept so spans and pretty-printing are faithful.
type Paren struct {
	Loc
	Inner Expr
}

// Pipe is "x |> f(y)" (meaning f(x, y)) or "x |> f" (meaning f(x)). The
// checker desugars it; the AST keeps it for error spans.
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

// Handle is "handle action { clauses }". Action is any expression; it is
// evaluated under the handler (it is not a thunk that is called).
type Handle struct {
	Loc
	Action  Expr
	Clauses []*OpClause
	// Return is the optional "return(x) => e" clause.
	Return *ReturnClause
}

// OpClause is "op(p, ...) => body" in a handler. Op may be qualified when
// the effect's module is imported qualified ("Users.find(id) => ...").
type OpClause struct {
	Loc
	Op     *QualName
	Params []Pattern
	Body   Expr
}

// ReturnClause is "return(p) => body".
type ReturnClause struct {
	Loc
	Param Pattern
	Body  Expr
}

// Abort is "abort e". Valid only inside a handler clause body.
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
func (*Handle) exprNode()       {}
func (*Abort) exprNode()        {}

// ---------------------------------------------------------------------------
// Block steps

// Stmt is a step of a block other than its final expression.
type Stmt interface {
	Node
	stmtNode()
}

// LetStmt is "let p = e" with an irrefutable pattern.
type LetStmt struct {
	Loc
	Pattern Pattern
	Value   Expr
}

// ExprStmt is an expression used as a step; its type must be Unit.
type ExprStmt struct {
	Loc
	X Expr
}

// AssertStmt is "assert e", valid only in test bodies. The checker
// recognises "assert a == b" by looking at X.
type AssertStmt struct {
	Loc
	X Expr
}

func (*LetStmt) stmtNode()    {}
func (*ExprStmt) stmtNode()   {}
func (*AssertStmt) stmtNode() {}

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

// CtorPat is "C(p, ...)" or "C" (Args nil), possibly qualified.
type CtorPat struct {
	Loc
	Ctor *QualName
	Args []Pattern
}

// TuplePat is "(p1, p2, ...)" with two or more elements.
type TuplePat struct {
	Loc
	Elems []Pattern
}

// RecordPat is "{ f: p, g }". Record patterns are open: fields not named
// are ignored.
type RecordPat struct {
	Loc
	Fields []*FieldPat
}

// FieldPat is "name: p", or "name" alone (Punned), in which case the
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
func (*CtorPat) patternNode()     {}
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
