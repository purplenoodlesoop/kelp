package types

import "strconv"

// Module paths of the standard modules the compiler knows by name.
const (
	PreludeModule = "Std.Prelude"
	GoModule      = "Std.Go"
)

func prelude(name string) QName { return QName{Module: PreludeModule, Name: name} }
func stdGo(name string) QName   { return QName{Module: GoModule, Name: name} }

// Built-in type constructors. They belong to Std.Prelude (Int ... Array)
// and Std.Go (the Go types of SPEC.md section 9). The checker adds the
// matching Builtins descriptors to those modules' scopes and interfaces,
// so they are imported like any other type: unqualified everywhere through
// the Prelude, and as Go.Ptr etc. after "import Std.Go".
var (
	Int    = &Con{Name: prelude("Int"), Kind: KStar}
	Int64  = &Con{Name: prelude("Int64"), Kind: KStar}
	Float  = &Con{Name: prelude("Float"), Kind: KStar}
	String = &Con{Name: prelude("String"), Kind: KStar}
	Bool   = &Con{Name: prelude("Bool"), Kind: KStar}
	Unit   = &Con{Name: prelude("Unit"), Kind: KStar}
	Array  = &Con{Name: prelude("Array"), Kind: Arrow(KStar, KStar)}

	GoError = &Con{Name: stdGo("Error"), Kind: KStar}
	GoPtr   = &Con{Name: stdGo("Ptr"), Kind: Arrow(KStar, KStar)}
	GoBytes = &Con{Name: stdGo("Bytes"), Kind: KStar}
	GoSlice = &Con{Name: stdGo("Slice"), Kind: Arrow(KStar, KStar)}
	GoMap   = &Con{Name: stdGo("Map"), Kind: Arrow(KStar, KStar, KStar)}
	// GoAny is the Kelp type of a Go result of type any / interface{}.
	GoAny = &Con{Name: stdGo("Any"), Kind: KStar}
	// GoInt is Go's int inside a pointer, slice or map ([]int is
	// Go.Slice<Go.Int>), where Kelp holds the Go value itself and Int64
	// (Go's int64) would be a different Go type. A direct int parameter
	// or result is still Int64, converted at the boundary.
	GoInt = &Con{Name: stdGo("Int"), Kind: KStar}
)

// Builtins lists, per module, the opaque data descriptors of the built-in
// types declared by that module.
var Builtins = map[string][]*DataInfo{
	PreludeModule: builtinData(Int, Int64, Float, String, Bool, Unit, Array),
	GoModule:      builtinData(GoError, GoPtr, GoBytes, GoSlice, GoMap, GoAny, GoInt),
}

func builtinData(cons ...*Con) []*DataInfo {
	ds := make([]*DataInfo, len(cons))
	for i, c := range cons {
		var params []*Var
		for k, j := c.Kind, 0; ; j++ {
			a, ok := k.(*KArrow)
			if !ok {
				break
			}
			params = append(params, &Var{Name: string(rune('a' + j)), Kind: a.From})
			k = a.To
		}
		ds[i] = &DataInfo{Name: c.Name, Params: params, Builtin: true}
	}
	return ds
}

// Built-in effects. Go is declared "export effect Go {}" in Std.Prelude;
// Fail, State and Test are declared there in Kelp. The compiler refers to them by
// these names: every Go call adds GoEffect, an error result adds
// Fail<Go.Error>, and runState is the native State handler.
var (
	GoEffect    = prelude("Go")
	FailEffect  = prelude("Fail")
	StateEffect = prelude("State")
	// TestEffect marks tests: a top-level function with no parameters whose
	// requirements include Test is a test. Its operations are assert and
	// assertEqual (TestAssert, TestAssertEqual); every Perform of them
	// carries its call site to the runtime (doc/architecture.md, "Tests").
	TestEffect = prelude("Test")
)

// Operation indices of the Test effect, fixed by its declaration order in
// std/Std/Prelude.kelp.
const (
	TestAssert      = 0 // assert(Bool condition) -> Unit
	TestAssertEqual = 1 // assertEqual(a expected, a actual) -> Unit
)

// Prelude classes the compiler refers to by name.
var (
	EqClass     = prelude("Eq")
	OrdClass    = prelude("Ord")
	ShowClass   = prelude("Show")
	NumClass    = prelude("Num")
	AppendClass = prelude("Append")
)

// MethodRef names a class method.
type MethodRef struct {
	Class  QName
	Method string
}

// Operators maps the spelling of each overloaded operator to the class
// method it calls (SPEC.md section 6). Unary minus is "neg". The Prelude
// must declare these methods with these names. &&, || and ! are not
// overloaded.
var Operators = map[string]MethodRef{
	"+":   {NumClass, "add"},
	"-":   {NumClass, "sub"},
	"*":   {NumClass, "mul"},
	"/":   {NumClass, "div"},
	"%":   {NumClass, "mod"},
	"neg": {NumClass, "negate"},
	"==":  {EqClass, "eq"},
	"!=":  {EqClass, "neq"},
	"<":   {OrdClass, "lt"},
	"<=":  {OrdClass, "le"},
	">":   {OrdClass, "gt"},
	">=":  {OrdClass, "ge"},
	"++":  {AppendClass, "append"},
}

// FromInt is the Num method an integer literal elaborates to when its type
// is a type variable constrained by Num: fromInt: (Int64) -> a. At a known
// type (Int, Int64, Float) the literal is emitted directly.
var FromInt = MethodRef{NumClass, "fromInt"}

// TupleHead is the pseudo constructor name that identifies tuples of n
// elements as an instance head ("Std.Prelude.Tuple2"). Instances on tuples
// may only be declared in Std.Prelude.
func TupleHead(n int) QName { return prelude("Tuple" + strconv.Itoa(n)) }

// Natives are functions or constants declared without a body, allowed only
// in standard-library modules. Their implementation lives in the runtime as
// rt.<NativeName(q)> (doc/architecture.md, "Natives").
func NativeName(q QName) string {
	b := []byte("N_")
	for i := 0; i < len(q.Module); i++ {
		if q.Module[i] == '.' {
			b = append(b, '_')
		} else {
			b = append(b, q.Module[i])
		}
	}
	return string(append(append(b, '_'), q.Name...))
}
