package core

import (
	"strconv"
	"strings"

	"kelp/internal/types"
)

// This file fixes how Kelp names become Go package paths, package names and
// identifiers in emitted code (doc/architecture.md, "Names in Go"). The
// emitter must use these functions rather than inventing names, so that
// separately emitted modules agree.

// Escape turns an arbitrary string into a fragment of a Go identifier,
// injectively: ASCII letters and digits are kept, '_' becomes "__", '.'
// followed by an upper-case letter becomes "_" (so "Std.Prelude" reads
// "Std_Prelude"), any other '.' becomes "_d", and any other byte b becomes
// "_x" followed by two lower-case hex digits.
//
// Decoding is unambiguous: in a run of underscores, pairs are literal
// underscores, and an odd one out starts an escape whose next byte is an
// upper-case letter, 'd', 'x', or the '0' of Sep.
func Escape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
			b.WriteByte(c)
		case c == '_':
			b.WriteString("__")
		case c == '.' && i+1 < len(s) && s[i+1] >= 'A' && s[i+1] <= 'Z':
			b.WriteByte('_')
		case c == '.':
			b.WriteString("_d")
		default:
			const hex = "0123456789abcdef"
			b.WriteString("_x")
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
		}
	}
	return b.String()
}

// Sep joins escaped fragments; the result stays injective (see Escape).
const Sep = "_0"

// PackageDir returns the directory of a module's generated package
// relative to the gen directory: "Std/Prelude" for Std.Prelude.
func PackageDir(module string) string { return strings.ReplaceAll(module, ".", "/") }

// PackagePath returns the Go import path of a module's generated package,
// given the import path of the gen directory (for example
// "example.org/app/_kelp/gen").
func PackagePath(genImportPath, module string) string {
	return genImportPath + "/" + PackageDir(module)
}

// RuntimePath returns the Go import path of the runtime package.
func RuntimePath(genImportPath string) string { return genImportPath + "/rt" }

// PackageName returns the package clause name of a module's generated
// package, also used as its import name: "L" + Escape(module), for
// example "LStd_Prelude". It cannot collide with Go keywords, the runtime
// ("rt") or Go-import aliases chosen by GoImportName.
func PackageName(module string) string { return "L" + Escape(module) }

// GoImportName returns the import name the emitter gives to the Go package
// imported by a module with the given Kelp alias, e.g. "G_Http". Using the
// Kelp alias keeps emitted code readable; the prefix avoids collisions.
func GoImportName(alias string) string { return "G_" + Escape(alias) }

// ValueIdent returns the Go identifier of a top-level value: "V_" + name.
func ValueIdent(name string) string { return "V_" + Escape(name) }

// CtorIdent returns the Go struct type of a constructor: "C_" + name.
// Constructor names are unique within a module.
func CtorIdent(ctor string) string { return "C_" + Escape(ctor) }

// DictTypeIdent returns the Go struct type of a class's dictionaries:
// "D_" + class name, declared in the class's module.
func DictTypeIdent(class string) string { return "D_" + Escape(class) }

// InstanceIdent returns the Go identifier of an instance's dictionary
// (a variable when the instance has no context, a constructor function
// taking the context dictionaries otherwise), declared in the instance's
// module.
func InstanceIdent(id types.InstanceID) string {
	return "I_" + Escape(id.Class.Module) + Sep + Escape(id.Class.Name) + Sep +
		Escape(id.Head.Module) + Sep + Escape(id.Head.Name)
}

// DataIdent returns the Go type of a variant type in the typed
// representation: "A_" + name, declared in the type's module.
func DataIdent(name string) string { return "A_" + Escape(name) }

// HandlerIdent returns the Go struct type of an effect's handler in the
// typed representation: "H_" + name, declared in the effect's module.
func HandlerIdent(effect string) string { return "H_" + Escape(effect) }

// OpField returns the field of a handler struct holding an operation's
// clause: "O_" + operation name.
func OpField(op string) string { return "O_" + Escape(op) }

// InstanceMethodIdent returns the Go function implementing one method of
// an instance in the typed representation, declared in the instance's
// module next to InstanceIdent(id). It has one fragment more than every
// InstanceIdent, so the two never collide.
func InstanceMethodIdent(id types.InstanceID, method string) string {
	return InstanceIdent(id) + Sep + Escape(method)
}

// BoxConvIdent returns the generic function converting the type arguments
// of a variant type, used to box and unbox values at the boundary of
// higher-kinded code: "B_" + name, declared in the type's module.
func BoxConvIdent(name string) string { return "B_" + Escape(name) }

// DictConvIdent returns the generic function converting the type that a
// class's dictionaries are for: "DC_" + name, declared in the class's module.
func DictConvIdent(class string) string { return "DC_" + Escape(class) }

// ErasedIdent returns the Go function behind a public one whose type
// variables Go generics cannot express: "E_" + the public identifier. Only
// the declaring module calls it.
func ErasedIdent(ident string) string { return "E_" + ident }

// DefaultMethodName returns the Kelp-level name of a class's default
// method Def ("Show$default$show"); it cannot clash with a source name.
func DefaultMethodName(class, method string) string { return class + "$default$" + method }

// DefaultMethodIdent returns the Go identifier of a default method Def.
func DefaultMethodIdent(class, method string) string {
	return "M_" + Escape(class) + Sep + Escape(method)
}

// LocalIdent returns the Go identifier of a local variable or dictionary
// parameter: Escape(name) + "_" + id. It starts with a lower-case letter
// or '_', so it never collides with the upper-case prefixed top-level
// identifiers, and the numeric suffix keeps it off Go's keywords.
func LocalIdent(name string, id int) string { return Escape(name) + "_" + strconv.Itoa(id) }

// EffectKey returns the runtime identity of an effect: its canonical QName
// string, "Main.Users" or "Std.Prelude.Fail".
func EffectKey(effect types.QName) string { return effect.String() }
