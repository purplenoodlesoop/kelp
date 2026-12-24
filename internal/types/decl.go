package types

// This file holds the descriptors of declarations. They are produced by the
// checker, stored in module interfaces (internal/iface) and referenced from
// core (internal/core). All slices are in declaration order unless stated
// otherwise; that order is significant (constructor tags, dictionary
// layout, operation indices).

// AliasInfo describes "type Name<params> = Type". Aliases are expanded
// away; the descriptor exists so that other modules can expand visible
// aliases. Type is an *EffectRow for an alias of requirements
// ("type App = [UsersRepository, Go]").
type AliasInfo struct {
	Name   QName
	Params []*Var
	Type   Type
}

// DataInfo describes a declared type, "type Option<a> = None | Some(a)" or
// "type User(String id, String name)", or a built-in opaque type. Declared
// types are nominal: two with the same fields are different types.
//
// A type with one variant is an ordinary data type whose only constructor
// has the type's name.
type DataInfo struct {
	Name   QName
	Params []*Var
	// Ctors are the constructors; Ctors[i].Tag == i.
	Ctors []*CtorInfo
	// Opaque is set for "opaque type": only the declaring module may build
	// a value, match it or read its fields. Ctors are present all the same,
	// because other modules need them to compute the type's layout.
	Opaque bool
	// Builtin is set for the compiler-defined opaque types of Builtins
	// (Int, Array, Go.Ptr, ...): they have no constructors and their runtime
	// representation is fixed by doc/architecture.md.
	Builtin bool
}

// CtorInfo describes one variant (a constructor of a data type).
type CtorInfo struct {
	Name string
	// Tag is the constructor's index in its data type's Ctors.
	Tag int
	// Fields are the field types in declaration order, in terms of the data
	// type's Params.
	Fields []Type
	// FieldNames holds the field names in declaration order, one per field
	// ("Circle(Float radius)"); nil when the fields are unnamed, which only
	// a constructor with at most one field may have ("Some(a)"). Named
	// fields are built and matched by name, an unnamed one by position.
	FieldNames []string
	// Externals holds the external names ("String id as \"user_id\""), one
	// per field, "" where none is stated; nil when no field states one.
	// Derived instances use them.
	Externals []string
	// External is the external name of the variant itself ("Low as \"low\""),
	// nil when none is stated.
	External *string
}

// Named reports whether the constructor's fields are named.
func (c *CtorInfo) Named() bool { return c.FieldNames != nil }

// FieldIndex returns the position of the field with the given name, or -1.
func (c *CtorInfo) FieldIndex(name string) int {
	for i, n := range c.FieldNames {
		if n == name {
			return i
		}
	}
	return -1
}

// Single returns the only constructor of a type with one variant whose
// fields are named, the types that have field access and may follow "..."
// when building; nil for every other type.
func (d *DataInfo) Single() *CtorInfo {
	if len(d.Ctors) == 1 && d.Ctors[0].Named() {
		return d.Ctors[0]
	}
	return nil
}

// Kind returns the kind of the data type's constructor, from its
// parameters' kinds.
func (d *DataInfo) Kind() Kind {
	ks := make([]Kind, len(d.Params))
	for i, p := range d.Params {
		ks[i] = p.Kind
	}
	return Arrow(KStar, ks...)
}

// Con returns the data type's constructor.
func (d *DataInfo) Con() *Con { return &Con{Name: d.Name, Kind: d.Kind()} }

// Applied returns the data type applied to its own parameters: Option<a>.
func (d *DataInfo) Applied() Type {
	args := make([]Type, len(d.Params))
	for i, p := range d.Params {
		args[i] = p
	}
	return Apply(d.Con(), args...)
}

// CtorScheme returns the type scheme of constructor c: a function from its
// fields to the data type, or the data type itself for a constructor
// without fields. Constructors are pure. Only a constructor with an unnamed
// field is a function value in the language.
func (d *DataInfo) CtorScheme(c *CtorInfo) *Scheme {
	var t Type = d.Applied()
	if len(c.Fields) > 0 {
		t = &Func{Params: c.Fields, Result: t, Effects: PureRow()}
	}
	return &Scheme{Vars: d.Params, Type: t}
}

// EffectInfo describes "effect Name<params> { ops }".
type EffectInfo struct {
	Name   QName
	Params []*Var
	// Ops are the operations; Ops[i].Index == i. The index identifies the
	// operation at runtime (doc/architecture.md, "Effects at runtime").
	Ops []*OpInfo
}

// Label returns the effect label for the given arguments: Fail<String>.
func (e *EffectInfo) Label(args ...Type) Type {
	ks := make([]Kind, len(e.Params))
	for i, p := range e.Params {
		ks[i] = p.Kind
	}
	return Apply(&Con{Name: e.Name, Kind: Arrow(KEffect, ks...)}, args...)
}

// OpInfo describes one effect operation. Its type, when called, is
// Result fn[E<effect params>, r](Params) for a fresh row r.
type OpInfo struct {
	Name  string
	Index int
	// Vars are the operation's own quantified variables (the a in
	// "a raise(e error)"), excluding the effect's parameters.
	Vars   []*Var
	Params []Type
	Result Type
}

// ClassInfo describes "class Name<param>[Supers] { methods }".
type ClassInfo struct {
	Name  QName
	Param *Var
	// Supers are the superclass constraints, each on Param. Their order is
	// the order of superclass dictionaries in a dictionary.
	Supers []Constraint
	// Methods are in declaration order, which is the dictionary layout
	// order; Methods[i].Index == i.
	Methods []*MethodInfo
}

// MethodInfo describes one class method.
type MethodInfo struct {
	Name  string
	Index int
	// Scheme is the method's type with the class parameter free: its Vars
	// are the method's own variables and its Constraints the method's own
	// extra constraints (which become extra dictionary parameters of the
	// method, after the class dictionary). The full type of the method as a
	// value is: for all Param and Scheme.Vars, Class<Param> and
	// Scheme.Constraints => Scheme.Type.
	Scheme *Scheme
	// HasDefault is set when the class gives a default definition, which an
	// instance may then omit (doc/architecture.md, "Dictionaries").
	HasDefault bool
}

// InstanceID identifies an instance: by coherence there is at most one
// instance per class and head type constructor.
type InstanceID struct {
	Class QName
	Head  QName
}

// String renders "Class@Head", used in dumps and as a sort key.
func (id InstanceID) String() string { return id.Class.String() + "@" + id.Head.String() }

// InstanceInfo describes "instance Class<Type>[Context] { methods }".
type InstanceInfo struct {
	ID InstanceID
	// Module is the module that declares the instance; its generated Go
	// package holds the dictionary.
	Module string
	// Vars are the type variables of Type, in order of first occurrence.
	Vars []*Var
	// Type is the instance head: Option (Functor<Option>) or Option<a>
	// (Show<Option<a>>).
	Type Type
	// Context are the instance's constraints, in canonical order; they
	// become the dictionary parameters of the instance's dictionary
	// constructor.
	Context []Constraint
}

// HeadName returns the QName that identifies the head type constructor of
// t for instance lookup: the QName of a *Con head, TupleHead(n) for tuples,
// FuncHead(n) for pure functions of n parameters. A function with effects
// has no head: no instance is for it.
func HeadName(t Type) (QName, bool) {
	h, _ := Spine(t)
	switch h := h.(type) {
	case *Con:
		return h.Name, true
	case *Tuple:
		return TupleHead(len(h.Elems)), true
	case *Func:
		if pure(h.Effects) {
			return FuncHead(len(h.Params)), true
		}
	}
	return QName{}, false
}

// HeadArgs returns what the head HeadName names is applied to: the elements
// of a tuple, the parameters and then the result of a function, and the
// arguments of a constructor.
func HeadArgs(t Type) []Type {
	h, args := Spine(t)
	switch h := h.(type) {
	case *Tuple:
		return h.Elems
	case *Func:
		return append(append([]Type(nil), h.Params...), h.Result)
	}
	return args
}

func pure(r *EffectRow) bool {
	if r == nil {
		return true
	}
	if len(r.Labels) > 0 {
		return false
	}
	if r.Tail == nil {
		return true
	}
	t, ok := Resolve(r.Tail).(*EffectRow)
	return ok && pure(t)
}
