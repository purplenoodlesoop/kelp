package types

// This file holds the descriptors of declarations. They are produced by the
// checker, stored in module interfaces (internal/iface) and referenced from
// core (internal/core). All slices are in declaration order unless stated
// otherwise; that order is significant (constructor tags, dictionary
// layout, operation indices).

// AliasInfo describes "type Name<params> = Type". Aliases are expanded
// away; the descriptor exists so that other modules can expand exported
// aliases.
type AliasInfo struct {
	Name   QName
	Params []*Var
	Type   Type
	// Record is set when the alias comes from a record type declaration
	// ("type User { String id, String name }"), whose Type is a closed
	// *Record. Record declarations are structural: User is exactly that
	// record type.
	Record bool
}

// DataInfo describes a variant type ("type Option<a> { Some(a), None }")
// or a built-in opaque type.
type DataInfo struct {
	Name   QName
	Params []*Var
	// Ctors are the constructors; Ctors[i].Tag == i.
	Ctors []*CtorInfo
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
	// Fields are the positional field types, in terms of the data type's
	// Params.
	Fields []Type
	// FieldNames holds the written field names ("Circle(Float radius)"),
	// one per field, "" where none was written; nil when no field is named.
	// Names are documentary: construction and patterns are positional.
	FieldNames []string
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

// CtorScheme returns the type scheme of constructor c used as a value: a
// function from its fields to the data type, or the data type itself for a
// constructor without fields. Constructors are pure.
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
// (Params) -> Result ! {E<effect params> | r} for a fresh row r.
type OpInfo struct {
	Name  string
	Index int
	// Vars are the operation's own quantified variables (the a in
	// fail: (e) -> a), excluding the effect's parameters.
	Vars   []*Var
	Params []Type
	Result Type
}

// ClassInfo describes "class Name<param>: Supers { methods }".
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

// InstanceInfo describes "instance Class<Type> where Context { methods }".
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
// t for instance lookup: the QName of a *Con head, TupleHead(n) for tuples.
// It reports false for types with no head (variables, records, functions).
func HeadName(t Type) (QName, bool) {
	h, _ := Spine(t)
	switch h := h.(type) {
	case *Con:
		return h.Name, true
	case *Tuple:
		return TupleHead(len(h.Elems)), true
	}
	return QName{}, false
}
