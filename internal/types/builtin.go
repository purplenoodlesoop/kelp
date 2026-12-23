package types

import "strconv"

// Module paths of the standard modules the compiler knows by name.
const (
	PreludeModule = "Std.Prelude"
	GoModule      = "Std.Go"
	TaskModule    = "Std.Task"
	ChanModule    = "Std.Chan"
	MapModule     = "Std.Map"
	JSONModule    = "Std.Json"
)

func prelude(name string) QName { return QName{Module: PreludeModule, Name: name} }
func stdGo(name string) QName   { return QName{Module: GoModule, Name: name} }
func stdChan(name string) QName { return QName{Module: ChanModule, Name: name} }

// Built-in type constructors. They belong to Std.Prelude (Int ... Array)
// and Std.Go (the Go types of SPEC.md section 9). The checker adds the
// matching Builtins descriptors to those modules' scopes and interfaces,
// so they are imported like any other type: unqualified everywhere through
// the Prelude, and as Go.Ptr etc. after "import Std.Go".
var (
	// Int is 64-bit; the others have their width in their name, and Float is
	// 64-bit. Byte is an alias of UInt8, declared in Std.Prelude.
	Int     = &Con{Name: prelude("Int"), Kind: KStar}
	Int8    = &Con{Name: prelude("Int8"), Kind: KStar}
	Int16   = &Con{Name: prelude("Int16"), Kind: KStar}
	Int32   = &Con{Name: prelude("Int32"), Kind: KStar}
	UInt8   = &Con{Name: prelude("UInt8"), Kind: KStar}
	UInt16  = &Con{Name: prelude("UInt16"), Kind: KStar}
	UInt32  = &Con{Name: prelude("UInt32"), Kind: KStar}
	UInt64  = &Con{Name: prelude("UInt64"), Kind: KStar}
	Float   = &Con{Name: prelude("Float"), Kind: KStar}
	Float32 = &Con{Name: prelude("Float32"), Kind: KStar}
	// Char is one Unicode scalar value.
	Char   = &Con{Name: prelude("Char"), Kind: KStar}
	String = &Con{Name: prelude("String"), Kind: KStar}
	Bool   = &Con{Name: prelude("Bool"), Kind: KStar}
	// Unit is the type (), written so in source and in every message. Its
	// QName is Std.Prelude.(), which no source name can spell.
	Unit = &Con{Name: prelude("()"), Kind: KStar}
	// Never has no values.
	Never = &Con{Name: prelude("Never"), Kind: KStar}
	Array = &Con{Name: prelude("Array"), Kind: Arrow(KStar, KStar)}

	GoError = &Con{Name: stdGo("Error"), Kind: KStar}
	GoPtr   = &Con{Name: stdGo("Ptr"), Kind: Arrow(KStar, KStar)}
	GoBytes = &Con{Name: stdGo("Bytes"), Kind: KStar}
	GoSlice = &Con{Name: stdGo("Slice"), Kind: Arrow(KStar, KStar)}
	GoMap   = &Con{Name: stdGo("Map"), Kind: Arrow(KStar, KStar, KStar)}
	// GoAny is the Kelp type of a Go result of type any / interface{}.
	GoAny = &Con{Name: stdGo("Any"), Kind: KStar}
	// GoInt is Go's int inside a pointer, slice or map ([]int is
	// Go.Slice<Go.Int>), where Kelp holds the Go value itself and Int
	// (Go's int64) would be a different Go type. A direct int parameter
	// or result is Int, converted at the boundary.
	GoInt = &Con{Name: stdGo("Int"), Kind: KStar}
	// GoArray is a Go array of any fixed size. Its values are copies, so
	// nothing changes them.
	GoArray = &Con{Name: stdGo("Array"), Kind: Arrow(KStar, KStar)}
	// GoUInt is Go's uint in the same places; a direct one is UInt64.
	GoUInt = &Con{Name: stdGo("UInt"), Kind: KStar}
	// GoInterface is written with a record of function types, and stands for the
	// unnamed Go interface with those methods. It never occurs in a type: the
	// checker replaces it (goexact.go).
	GoInterface = &Con{Name: stdGo("Interface"), Kind: Arrow(KStar, KStar)}
	// GoComplex is complex128, and complex64 where it is converted.
	GoComplex = &Con{Name: stdGo("Complex"), Kind: KStar}

	// Task is a started task, and Chan, ChanReceive and ChanSend are Go's
	// channels: chan A, <-chan A and chan<- A. ChanCase is a case of a select.
	Task        = &Con{Name: QName{Module: TaskModule, Name: "Task"}, Kind: Arrow(KStar, KStar)}
	Chan        = &Con{Name: stdChan("Chan"), Kind: Arrow(KStar, KStar)}
	ChanReceive = &Con{Name: stdChan("Receive"), Kind: Arrow(KStar, KStar)}
	ChanSend    = &Con{Name: stdChan("Send"), Kind: Arrow(KStar, KStar)}
	ChanCase    = &Con{Name: stdChan("Case"), Kind: Arrow(KStar, KStar)}
	// JSONReader and JSONWriter are what Std.Json reads values from and
	// writes them to: rt.JSONReader and rt.JSONWriter.
	JSONReader = &Con{Name: QName{Module: JSONModule, Name: "JsonReader"}, Kind: KStar}
	JSONWriter = &Con{Name: QName{Module: JSONModule, Name: "JsonWriter"}, Kind: KStar}

	// Cells is the array under Map and Set, private to Std.Map: *rt.Cells[A].
	Cells = &Con{Name: QName{Module: MapModule, Name: "_Cells"}, Kind: Arrow(KStar, KStar)}
	// Cell is the variable that a release build keeps a State in: *A. Only the
	// optimizer makes it.
	Cell = &Con{Name: QName{Module: PreludeModule, Name: "_Cell"}, Kind: Arrow(KStar, KStar)}
)

// IsChan reports whether q is one of the channel types.
func IsChan(q QName) bool { return q == Chan.Name || q == ChanReceive.Name || q == ChanSend.Name }

// Builtins lists, per module, the opaque data descriptors of the built-in
// types declared by that module.
var Builtins = map[string][]*DataInfo{
	PreludeModule: builtinData(Int, Int8, Int16, Int32, UInt8, UInt16, UInt32, UInt64, Float, Float32, Char, String, Bool, Unit, Never, Array),
	GoModule:      builtinData(GoError, GoPtr, GoBytes, GoSlice, GoMap, GoAny, GoInt, GoUInt, GoComplex, GoArray, GoInterface),
	TaskModule:    builtinData(Task),
	ChanModule:    builtinData(Chan, ChanReceive, ChanSend, ChanCase),
	MapModule:     builtinData(Cells),
	JSONModule:    builtinData(JSONReader, JSONWriter),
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

// Built-in effects. Go is declared "effect Go {}" in Std.Prelude; Fail,
// State and Test are declared there in Kelp. The compiler refers to them by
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
	// BenchEffect marks benchmarks as TestEffect marks tests.
	BenchEffect = prelude("Bench")
	// AsyncEffect is the requirement of functions that start or await tasks
	// (SPEC.md section 15). Only the runtime handles it.
	AsyncEffect = prelude("Async")
)

// OptionName is the type Option of the prelude.
var OptionName = prelude("Option")

// ResultName is the type Result of the prelude.
var ResultName = prelude("Result")

// GoSpecials are the declarations of Std.Go that the checker implements
// itself: their types say less than their documentation, and nothing calls
// them at run time.
var GoSpecials = map[QName]bool{stdGo("nil"): true, stdGo("update"): true, stdGo("optional"): true, stdGo("underlying"): true, stdGo("any"): true}

// GoWrites are the functions of Std.Go that write to a Go container, or make
// one of what they are given.
var GoWrites = map[string]bool{"sliceSet": true, "sliceAppend": true, "arrayToSlice": true, "arrayToMap": true, "mapSet": true, "mapRemove": true, "ptr": true}

// GoPure is Go.pure, which declares Go code pure. The checker holds each call
// to its rules (doc/decisions-check.md, "Go values").
var GoPure = stdGo("pure")

// GoErasing is Go.erasing, for wrappers only too.
var GoErasing = stdGo("erasing")

// Operation indices of the Fail and State effects, fixed by their
// declaration order in std/Std/Prelude.kelp.
const (
	FailRaise   = 0 // a raise(e error)
	StateGet    = 0 // s get()
	StateUpdate = 1 // update(s fn(s) change)
	StateModify = 2 // b modify((b, s) fn(s) change)
)

// Operation indices of the Test effect, fixed by its declaration order in
// std/Std/Prelude.kelp.
const (
	TestAssert         = 0 // assert(Bool condition)
	TestAssertEqual    = 1 // assertEqual(a expected, a actual)
	TestAssertNotEqual = 2 // assertNotEqual(a unexpected, a actual)
)

// Prelude classes the compiler refers to by name.
var (
	EqClass        = prelude("Eq")
	OrdClass       = prelude("Ord")
	ShowClass      = prelude("Show")
	BitsClass      = QName{Module: "Std.Bits", Name: "Bits"}
	ToJSONClass    = QName{Module: "Std.Json", Name: "ToJson"}
	FromJSONClass  = QName{Module: "Std.Json", Name: "FromJson"}
	ArbitraryClass = QName{Module: "Std.Test", Name: "Arbitrary"}
	HashClass      = prelude("Hash")
	NumClass       = prelude("Num")
	IntegralClass  = prelude("Integral")
	AppendClass    = prelude("Append")
	// FractionalClass is for the types of float literals.
	FractionalClass = prelude("Fractional")
	BoundedClass    = prelude("Bounded")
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
	"%":   {IntegralClass, "mod"},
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
// is a type variable constrained by Num: "a fromInt(Int value)". At a known
// type (Int, Int32, Float) the literal is emitted directly.
var FromInt = MethodRef{NumClass, "fromInt"}

// FromFloat is the same for float literals: "a fromFloat(Float value)" of
// Fractional.
var FromFloat = MethodRef{FractionalClass, "fromFloat"}

// JoinStrings is the native "String _joinStrings(Array<String>)" that string
// interpolation elaborates to.
var JoinStrings = prelude("_joinStrings")

// TupleHead is the pseudo constructor name that identifies tuples of n
// elements as an instance head ("Std.Prelude.Tuple2"). Instances on tuples
// may only be declared in Std.Prelude.
func TupleHead(n int) QName { return prelude("Tuple" + strconv.Itoa(n)) }

// FuncHead is the pseudo constructor name that identifies pure functions of n
// parameters as an instance head ("Std.Prelude.Fn1"). As for tuples, such an
// instance is declared with its class or in Std.Prelude.
func FuncHead(n int) QName { return prelude("Fn" + strconv.Itoa(n)) }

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
