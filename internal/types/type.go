// Package types holds the representations of Kelp kinds, types, rows,
// schemes and the descriptors of data types, aliases, effects, classes and
// instances; the Go type descriptors that carry Go-import information; the
// unification API; and a deterministic printer.
//
// Ownership: the data shapes in this package are the shared contract
// (doc/architecture.md). The checker engineer owns the behaviour of the
// unification and substitution functions in unify.go. The printer is part
// of the contract because diagnostics and golden files depend on it.
//
// Identity: a *Var is identified by its pointer, a *Meta by its pointer
// (its ID only orders and prints it), a *Con by its QName (two *Con values
// with equal QName are the same type constructor).
package types

import "strings"

// QName is a canonical, fully qualified name of a top-level entity: a type,
// constructor-bearing data type, class, effect or value.
//
// Module is the dotted Kelp module path ("Std.Prelude", "Main"), or
// "go:" followed by a Go import path for Go named types ("go:net/http").
type QName struct {
	Module string
	Name   string
}

// GoModulePrefix prefixes the Module of a QName that names a Go type.
const GoModulePrefix = "go:"

// GoQName returns the QName of the Go named type pkgPath.name.
func GoQName(pkgPath, name string) QName {
	return QName{Module: GoModulePrefix + pkgPath, Name: name}
}

// GoPackage returns the Go import path of a Go type's QName.
func (q QName) GoPackage() (string, bool) {
	if strings.HasPrefix(q.Module, GoModulePrefix) {
		return q.Module[len(GoModulePrefix):], true
	}
	return "", false
}

// String renders "Module.Name" (or "go:path.Name"), or Name when Module is
// empty. It is the canonical key used for sorting and maps.
func (q QName) String() string {
	if q.Module == "" {
		return q.Name
	}
	return q.Module + "." + q.Name
}

// Less orders QNames by module, then name.
func (q QName) Less(r QName) bool {
	if q.Module != r.Module {
		return q.Module < r.Module
	}
	return q.Name < r.Name
}

// ---------------------------------------------------------------------------
// Kinds

// Kind is the kind of a type.
type Kind interface {
	kindNode()
}

// BaseKind is a kind without structure.
type BaseKind uint8

const (
	// KStar is the kind of types that have values: Int, Option<Int>, records.
	KStar BaseKind = iota
	// KEffect is the kind of an effect label: UsersRepository, Fail<String>. Effect
	// constructors with parameters have kind KStar -> ... -> KEffect.
	KEffect
	// KEffectRow is the kind of effect rows and of the row variables written
	// in requirement brackets: the r of "b fn[r](a)".
	KEffectRow
)

// KArrow is the kind of a type constructor: From -> To. Application is
// curried, so Map has kind KStar -> (KStar -> KStar).
type KArrow struct {
	From, To Kind
}

// KMeta is a kind unification variable. Ref is nil until solved.
type KMeta struct {
	ID  int
	Ref Kind
}

func (BaseKind) kindNode() {}
func (*KArrow) kindNode()  {}
func (*KMeta) kindNode()   {}

// Arrow builds the curried kind k1 -> k2 -> ... -> result.
func Arrow(result Kind, params ...Kind) Kind {
	k := result
	for i := len(params) - 1; i >= 0; i-- {
		k = &KArrow{From: params[i], To: k}
	}
	return k
}

// ---------------------------------------------------------------------------
// Types

// Type is a Kelp type. The concrete types are *Con, *App, *Var, *Meta,
// *Func, *Tuple, *Record, *Each and *EffectRow.
//
// Type aliases never appear: the checker expands them when it converts
// syntax to types. The unit type () is the constructor Unit, not an empty
// tuple.
type Type interface {
	typeNode()
}

// Con is a type constructor: a built-in type, a data type, an effect
// (whose fully applied form has kind KEffect) or a Go named type. Kind is
// always set (fully solved) in interfaces and core.
type Con struct {
	Name QName
	Kind Kind
}

// App is the application of a type constructor to one argument. Option<Int>
// is App{Con Option, Int}; Map<K, V> is App{App{Con Map, K}, V}. Partial
// application (Result<e> as a Functor) is an App whose kind is an arrow.
type App struct {
	Fun, Arg Type
}

// Var is a rigid type variable: a variable bound by a Scheme, a type
// parameter of a declaration, or a skolem while checking a signature.
// Name is the source name or a generated one; ID disambiguates distinct
// variables that share a name (0 when not needed).
type Var struct {
	Name string
	ID   int
	Kind Kind
}

// Meta is a unification variable. Ref is nil until Unify solves it; a
// solved Meta is equivalent to its Ref. Level is the let-nesting depth at
// which it was created, for generalization.
type Meta struct {
	ID    int
	Kind  Kind
	Level int
	Ref   Type
}

// Func is a function type, "Result fn[Effects](Params)". Functions take an
// argument list and are not curried. Effects is never nil: a pure function
// has an empty closed row, which is what a function type written without
// brackets means everywhere.
type Func struct {
	Params  []Type
	Result  Type
	Effects *EffectRow
}

// Tuple is a tuple type with two or more elements.
type Tuple struct {
	Elems []Type
}

// Field is one named field of an anonymous record.
type Field struct {
	Label string
	Type  Type
	// External is the external name that Each carries over from a declared
	// type; HasExternal is false for the fields of every other record. It is
	// not part of the type's identity: a record written out fits.
	External    string
	HasExternal bool
}

// Record is an anonymous record type, "(Int x, Int y)". It is structural
// and closed: it lists all its fields, one or more. Labels are unique and
// sorted by label in normalized form. A declared type with named fields is
// not a Record but a data type with one variant (DataInfo).
type Record struct {
	Fields []Field
	// Hidden is set for Each<f, T> of a type T that is opaque here: the record is
	// known, so that it equals what T's module made, but its fields may not be
	// used or named to the user.
	Hidden *Each
}

// EffectRow is an effect row. Each label is a type of kind KEffect whose
// head is the effect's *Con (UsersRepository, Fail<String>). Labels may repeat
// (scoped labels); the label that a handler removes is the first one with
// the effect's QName. Go and Async are the exception: no program handles
// them, and a row counts each once however often it is listed. In normalized
// form labels are stably sorted by the
// QName of their head, so duplicates keep their relative order. Tail is
// nil for a closed row and a *Var or *Meta of kind KEffectRow for an open
// one. A row variable written alone ("fn[r](a)") is an EffectRow with no
// labels and Tail r.
type EffectRow struct {
	Labels []Type
	Tail   Type
}

func (*Con) typeNode()       {}
func (*App) typeNode()       {}
func (*Var) typeNode()       {}
func (*Meta) typeNode()      {}
func (*Func) typeNode()      {}
func (*Tuple) typeNode()     {}
func (*Record) typeNode()    {}
func (*EffectRow) typeNode() {}

// Apply builds the curried application of f to args.
func Apply(f Type, args ...Type) Type {
	for _, a := range args {
		f = &App{Fun: f, Arg: a}
	}
	return f
}

// Spine splits an application into its head and arguments:
// Map<K, V> yields (Map, [K, V]). Solved metas in head position are
// followed.
func Spine(t Type) (Type, []Type) {
	var args []Type
	for {
		t = Resolve(t)
		a, ok := t.(*App)
		if !ok {
			break
		}
		args = append(args, a.Arg)
		t = a.Fun
	}
	for i, j := 0, len(args)-1; i < j; i, j = i+1, j-1 {
		args[i], args[j] = args[j], args[i]
	}
	return t, args
}

// Resolve follows solved metas until it reaches a type that is not a
// solved *Meta, and gives the record in place of an *Each whose fields are
// known. It does not descend into the type.
func Resolve(t Type) Type {
	switch t.(type) { // most are neither, and this much is inlined
	case *Meta, *Each:
		return resolve(t)
	}
	return t
}

func resolve(t Type) Type {
	for {
		switch x := t.(type) {
		case *Meta:
			if x.Ref == nil {
				return t
			}
			t = x.Ref
		case *Each:
			if r := x.record(); r != nil {
				return r
			}
			return t
		default:
			return t
		}
	}
}

// ResolveKind follows solved kind metas.
func ResolveKind(k Kind) Kind {
	for {
		m, ok := k.(*KMeta)
		if !ok || m.Ref == nil {
			return k
		}
		k = m.Ref
	}
}

// PureRow returns a new empty closed effect row.
func PureRow() *EffectRow { return &EffectRow{} }

// ---------------------------------------------------------------------------
// Schemes and constraints

// Constraint is a class constraint Class<Type>.
type Constraint struct {
	Class QName
	Type  Type
}

// Scheme is a type scheme: for all Vars, Constraints => Type. A
// monomorphic type has no Vars and no Constraints. Constraints are in a
// canonical order (by class QName, then by the printed type), which is
// also the order of dictionary parameters (doc/architecture.md,
// "Dictionaries").
type Scheme struct {
	Vars        []*Var
	Constraints []Constraint
	Type        Type
}

// Mono wraps a type in a scheme without quantifiers.
func Mono(t Type) *Scheme { return &Scheme{Type: t} }
