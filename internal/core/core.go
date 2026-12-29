// Package core is the typed intermediate representation that the checker
// produces (internal/check) and the emitter consumes (internal/emit). It
// makes explicit everything the emitter needs without re-running
// inference:
//
//   - type class dictionaries are explicit parameters (Def.Dicts,
//     Instance.Context) and explicit arguments (DictApp), and methods are
//     selected from dictionaries (Method);
//   - operators are resolved to method calls, or to BoolOp for && || !;
//   - every call is classified: Call (a Kelp function value), Perform (an
//     effect operation) or GoCall (a Go function or method, carrying the Go
//     object with its full conversion plan);
//   - pattern matches are exhaustive (checked) and keep nested patterns;
//     the emitter tests arms top to bottom (see Match);
//   - pattern parameters, pipes, bare field names, constructor values and Go
//     members used as values are desugared;
//   - the fields of a declared type are in declaration order wherever a
//     constructor is built or matched, whatever order the source names them
//     in; a Block of Lets around a Construct keeps the source's evaluation
//     order;
//   - a function given where one with more requirements is expected is
//     wrapped in a Lambda of the expected type, so a function value's type
//     always says how it is called;
//   - every expression carries its source span and its zonked type.
//
// Core values are trees: a node is never shared between two parents. Core
// is not serialized; Dump renders it for golden tests.
package core

import (
	"kelp/internal/diag"
	"kelp/internal/types"
)

// Module is the core of one checked module.
type Module struct {
	// Name is the module path, "Std.Prelude" or "Main".
	Name string
	// Whole is set on the module that the release optimizer makes of a whole
	// program: it holds the declarations of every module under their own
	// QNames, and so refers to no other.
	Whole bool
	// Optimized is set on a module that the optimizer has made: what is left in
	// its functions without type variables is what it could not improve.
	Optimized bool
	// File is the source file's span name (diag.Span.File).
	File string
	// Imports are the direct Kelp imports, sorted, including Std.Prelude
	// for every module but itself.
	Imports []string
	// GoImports are the module's "import go" lines in source order, and those of
	// a whole program without their names.
	GoImports []GoImport
	// Data are the data types the module declares, in source order;
	// built-in opaque descriptors are not included.
	Data []*types.DataInfo
	// Effects are the effects the module declares, in source order.
	Effects []*types.EffectInfo
	// Classes are the classes the module declares, in source order.
	Classes []*Class
	// Instances are the instances the module declares, in source order.
	Instances []*Instance
	// Defs are the top-level values, in source order, including natives.
	Defs []*Def
	// Roots are the definitions that Go code outside the module calls
	// (Whole): the program's main.
	Roots []types.QName
	// Benches mark the Defs that are benchmarks, in source order.
	Benches []*Bench
	// Tests mark the Defs that are tests, in source order.
	Tests []*Test
	// Library are the functions that Go can call, in the entry module of a
	// library. LibraryStart is then among the Defs.
	Library []*LibraryFunc

	// Named are the instances of the module that the code in it names, set by
	// check.Views: that code is written out in other modules, which then need
	// these too, also the derived ones, which are in no interface.
	Named map[types.InstanceID]bool

	// Fields tells the fields of declared types to the Each types in the core
	// (types.Each); KnowFields sets what it knows.
	Fields *types.Fields

	// ForeignData holds the descriptor of every variant type declared in
	// another module that this module's core mentions anywhere (a type,
	// a constructor, a pattern, a type argument, a field of another
	// descriptor), closed under the field types of those descriptors, so
	// that the emitter can compute every variant's layout from this module
	// alone. Built-in opaque types are not included. Sorted by QName.
	ForeignData []*types.DataInfo
	// ForeignEffects holds the descriptor of every effect declared in
	// another module that this module's core mentions (a Perform, a
	// handler, a label in any row), closed under the types of their
	// operations. Sorted by QName.
	ForeignEffects []*types.EffectInfo
	// ForeignClasses holds the descriptor of every class declared in
	// another module that this module's core mentions (a dictionary, a
	// method selection, a constraint), closed under superclasses and the
	// types of their methods. Sorted by QName.
	ForeignClasses []*types.ClassInfo
}

// LibraryFunc is a function of a library that Go calls.
type LibraryFunc struct {
	// Name is its Kelp name, under which the runtime keeps it, and Exported
	// the one it has in the Go package.
	Name, Exported string
	Doc            string
	// Params are the names of the parameters, "" for one without; nil when none
	// is known.
	Params []string
	// Plan is how a Kelp function becomes the Go one: ConvWrapKelpFunc.
	Plan types.GoValue
}

// LibraryStart is the name of the function that makes a library and hands its
// functions to the runtime. No Kelp name has a $.
const LibraryStart = "library$start"

// RuntimePackage stands for the import path of the runtime in a GoObject.
const RuntimePackage = "kelp/rt"

// GoImport is an "import go" line.
type GoImport struct {
	Path  string
	Alias string
	Span  diag.Span
}

// Def is a top-level value definition.
//
// Calling convention (doc/architecture.md, "Calling convention"): if
// Scheme.Type is a *types.Func with n parameters, the definition is a
// function of arity n and len(Params) == n; the checker eta-expands
// definitions such as "f = g" to make this so. Otherwise Params is nil and
// the definition is a value. Either way len(Dicts) ==
// len(Scheme.Constraints) and dictionaries come first.
type Def struct {
	Name types.QName
	Span diag.Span
	// Scheme is the generalized (or declared) type.
	Scheme *types.Scheme
	// Exported is set for a name visible to other modules (one that does
	// not begin with "_").
	Exported bool
	Dicts    []*DictVar
	Params   []*Var
	// Body is nil exactly when Native is set.
	Body Expr
	// Native marks a signature without definition in a standard-library
	// module; the runtime implements it as rt.<types.NativeName(Name)>.
	Native bool

	// Inline and Total are facts written only by the release optimizer;
	// false means "not known". Inline asks the emitter to inline the
	// definition; Total says that evaluating its body cannot crash or
	// diverge, so an unused call may be dropped (doc/typed-representation.md,
	// B1).
	Inline bool
	Total  bool

	// Elsewhere marks a function of another module that the optimizer has no body
	// of. It is only called.
	Elsewhere bool
}

// IsFunc reports whether the definition is a function (see Def).
func (d *Def) IsFunc() bool {
	_, ok := d.Scheme.Type.(*types.Func)
	return ok
}

// Class is a class declaration with its default method implementations.
type Class struct {
	Info *types.ClassInfo
	Span diag.Span
	// Defaults holds one Def per method with a default, in method order.
	// Its Name is QName{module, DefaultMethodName(class, method)}; its
	// Dicts are the class's own dictionary first, then the method's own
	// constraint dictionaries; its Params follow Def's convention for the
	// method's type.
	Defaults []*Def
}

// Instance is an instance declaration.
type Instance struct {
	Info *types.InstanceInfo
	Span diag.Span
	// Context holds one dictionary parameter per Info.Context constraint.
	Context []*DictVar
	// Supers holds one dictionary per superclass of the class, in the
	// class's Supers order, built from Context and other instances.
	Supers []Dict
	// Methods holds one entry per class method, in the class's method
	// order. A derived instance has those that internal/derive wrote out.
	Methods []*MethodImpl
	// Derived is set for an instance the compiler derived, until internal/derive
	// has written all of its methods out.
	Derived *Derived
	// Unnamed is set for one that the module does not declare. Each module has
	// its own of those it uses; they are in no interface.
	Unnamed bool
}

// Method returns the implementation of the class's method index, nil when it
// goes through the view.
func (in *Instance) Method(index int) *MethodImpl {
	for _, m := range in.Methods {
		if m.Index == index && !m.Viewed {
			return m
		}
	}
	return nil
}

// Derived makes an instance from the one for the type's view (SPEC.md
// section 8, "Derivation").
type Derived struct {
	// View is the type built from the parts of the instance's type.
	View types.Type
	// Dict is the dictionary of the class at View, over the instance's
	// Context.
	Dict Dict
	// To and From convert between the instance's type and View.
	To, From *Lambda
}

// MethodImpl is one method implementation in an instance.
type MethodImpl struct {
	Name  string
	Index int
	Span  diag.Span
	// Default is set when the instance omits the method: the emitter uses
	// the class's default Def, passing this instance's own dictionary as its
	// first dictionary argument. Dicts, Params and Body are then empty.
	Default bool
	// Viewed is set in an instance that is derived and declared ("instance
	// Eq<Pin>") while the method is not written out: it goes through the view
	// at run time, but other modules call it like a method of any instance.
	// Dicts, Params and Body are empty.
	Viewed bool
	// Dicts are the method's own extra constraint dictionaries (rare).
	Dicts []*DictVar
	// Params follow Def's convention for the method's instantiated type.
	Params []*Var
	Body   Expr
}

// Bench is a benchmark: a top-level function with no parameters and result ()
// whose requirements include the Bench effect.
type Bench struct {
	Name string
	// Module is as in Test.
	Module string
	Def    types.QName
	Span   diag.Span
}

// Test is a test: a top-level function with no parameters and result
// () whose requirements include the Test effect (SPEC.md "Tests"). The
// function itself is an ordinary Def of the module; Test only marks it.
type Test struct {
	// Name is the function's name, unique within its module.
	Name string
	// Module is the module that declares the test, when it is not the one
	// that holds it (Module.Whole).
	Module string
	// Def is the QName of the test's Def.
	Def  types.QName
	Span diag.Span
	// Effects is the function's row without Test; it contains at most Go
	// and Async.
	Effects *types.EffectRow
	// Pure is set when Effects is empty: the result may be cached, and
	// The results of tests report purity either way.
	Pure bool
}

// Var is a local variable: a parameter, a let or pattern binding, a clause
// parameter. ID is unique within the module, so Name and ID together give a
// collision-free Go identifier (LocalIdent).
type Var struct {
	Name string
	ID   int
	Type types.Type
}

// DictVar is a dictionary parameter: of a Def, of an instance's dictionary
// constructor, or of a method. ID is unique within the module.
type DictVar struct {
	Name       string
	ID         int
	Constraint types.Constraint
}
