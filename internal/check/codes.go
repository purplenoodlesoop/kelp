package check

import (
	"kelp/internal/diag"
	"kelp/internal/goimport"
)

// Diagnostic codes of the checker: E0200-E0499.
//
//	E0200-E0299  names, modules, declarations, exports, instances
//	E0300-E0399  types, kinds, classes
//	E0400-E0449  effects, handlers, tests
//	E0450-E0499  patterns and exhaustiveness
//
// Go-import problems use the goimport codes (E0500-E0599). Add codes at
// the end of each sub-range; never renumber.
const (
	codeBug diag.Code = "E0009" // the checker broke its contract; driver.CodeInternal

	CodeUnknownName            diag.Code = "E0200" // a name not in scope
	CodeUnknownImport          diag.Code = "E0201" // an imported module missing from Config.Deps
	CodeDuplicateDefinition    diag.Code = "E0202" // a name defined twice in one namespace
	CodeNotExported            diag.Code = "E0203" // a name of another module that does not exist there or is private
	CodeExportWithoutSignature diag.Code = "E0204" // retired: separate signatures no longer exist
	CodeMissingDefinition      diag.Code = "E0205" // a function or constant without a body (a native) outside the standard library
	CodeAmbiguousName          diag.Code = "E0206" // an unqualified name brought in by two imports
	CodeOrphanInstance         diag.Code = "E0207" // an instance outside its class's and its head's modules
	CodeDuplicateInstance      diag.Code = "E0208" // two instances for one class and head
	CodeBadMain                diag.Code = "E0209" // main not declared as main[Go, Async](), or with fewer requirements
	CodeMisplacedSignature     diag.Code = "E0210" // retired: separate signatures no longer exist

	CodeTypeMismatch        diag.Code = "E0300" // two types that do not unify
	CodeKindMismatch        diag.Code = "E0301" // a type used at the wrong kind
	CodeInfiniteType        diag.Code = "E0302" // occurs check
	CodeArityMismatch       diag.Code = "E0303" // wrong number of arguments or type arguments
	CodeNoInstance          diag.Code = "E0304" // no instance for a constraint
	CodeAmbiguousType       diag.Code = "E0305" // a constraint on a variable that appears nowhere else
	CodeResultDiscarded     diag.Code = "E0306" // a non-last block step whose type is not ()
	CodeMissingElse         diag.Code = "E0307" // if without else at a type other than ()
	CodeUnknownField        diag.Code = "E0308" // a type has no such field
	CodeNotDerived          diag.Code = "E0316" // an instance without a body that cannot be derived
	CodeMissingMethod       diag.Code = "E0309" // an instance lacks a method without default
	CodeSignatureTooGeneral diag.Code = "E0310" // a definition less polymorphic than its signature
	CodeDuplicateField      diag.Code = "E0311" // a label twice in a record type, literal or pattern
	CodeLiteralRange        diag.Code = "E0312" // an integer literal that does not fit its type
	CodeUnknownMethod       diag.Code = "E0313" // an instance defines a method its class lacks

	CodeUnhandledEffect     diag.Code = "E0400" // an effect left in a row that must not have it
	CodeIncompleteHandler   diag.Code = "E0401" // a handling match missing an arm for an operation of an effect it handles
	CodeAbortOutsideHandler diag.Code = "E0402" // abort outside an operation arm
	CodeUnknownOperation    diag.Code = "E0403" // an operation arm for an unknown operation
	CodeEffectfulTest       diag.Code = "E0404" // a test requiring anything but Test, Go and Async
	CodeAssertOutsideTest   diag.Code = "E0405" // retired: assert is now an operation of the Test effect
	CodeEffectfulTopLevel   diag.Code = "E0406" // a constant whose value performs effects

	CodeNonExhaustive  diag.Code = "E0450" // a match that misses a case (named in the message)
	CodeRefutable      diag.Code = "E0451" // a refutable pattern in a binding, a lambda or an operation arm
	CodePatternArity   diag.Code = "E0452" // a constructor pattern with the wrong number of fields
	CodeUnreachableArm diag.Code = "E0453" // a match arm no value can reach (an error: there are no warnings)
	CodeFloatPattern   diag.Code = "E0454" // a float literal, or an integer literal at type Float, in a pattern
)

// Codes added by the checker engineer (appended to their sub-ranges).
const (
	CodeBadInstanceHead diag.Code = "E0211" // an instance head that is not a constructor applied to distinct variables
	CodeBadNative       diag.Code = "E0212" // a native signature with constraints, or a native outside a function type
	CodeDuplicateClause diag.Code = "E0407" // two operation arms for one operation
	CodeBadTestBody     diag.Code = "E0408" // a test with a result
)

// Codes added for the redesigned syntax (doc/architecture.md, "Checking
// conventions").
const (
	CodeNotEffectOrClass diag.Code = "E0213" // a requirement naming something that is neither an effect nor a class
	CodeRebinding        diag.Code = "E0214" // binding a name already bound locally
	CodeJSImport         diag.Code = "E0215" // import js, reserved for the JavaScript backend
	CodeInstanceOnRecord diag.Code = "E0216" // an instance for a record type
	CodeBadRequirement   diag.Code = "E0217" // an effect where only classes are allowed, a class in a function type's brackets, or two row variables
)

// Codes added in milestone 2.
const (
	CodeAmbiguousEffect diag.Code = "E0409" // an operation whose type arguments never tell which of several labels of its effect it reaches
	CodeExportsPrivate  diag.Code = "E0218" // a visible declaration that mentions a private type, effect or class
	CodeConstantCycle   diag.Code = "E0219" // constants that depend on each other in a cycle
)

// Codes added for the language of 2026-12-22.
const (
	CodeOpaque         diag.Code = "E0220" // building, matching or reading a field of an opaque type outside its module
	CodeNotBuilt       diag.Code = "E0221" // a construct of SPEC.md that the compiler does not support yet
	CodeBadLibrary     diag.Code = "E0223" // an entry function library that Go cannot use
	CodeUnusedImport   diag.Code = "E0224" // an import of which the module uses nothing
	CodeInfiniteData   diag.Code = "E0222" // a declared type that no finite value can have
	CodeMissingField   diag.Code = "E0314" // a product built or matched without one of its fields and without "..."
	CodeFieldNaming    diag.Code = "E0315" // a named field given by position, or a name given where there is none
	CodeAlternatives   diag.Code = "E0455" // alternatives of a pattern that bind different names
	CodeTypeTest       diag.Code = "E0456" // a type test on a value, or for a type, that cannot be tested
	CodeMustAbort      diag.Code = "E0410" // an arm that returns where the operation has no value to return to its caller
	CodeUnneededEffect diag.Code = "E0411" // an effect in the requirements of a function that nothing in it needs
)

// Go-import codes, reported by the checker with spans.
const (
	codeUnknownMember     = goimport.CodeUnknownMember
	codeUnsupportedMember = goimport.CodeUnsupportedMember
	codeUnknownSelector   = goimport.CodeUnknownSelector
	codeNotAssignable     = goimport.CodeNotAssignable
	codeNotAFunction      = goimport.CodeNotAFunction
	codeCannotBuild       = goimport.CodeCannotBuild
	codeBadNil            = goimport.CodeBadNil
	codeTypeArgument      = goimport.CodeTypeArgument
	codeWritesArray       = goimport.CodeWritesArray
	codeBadPure           = goimport.CodeBadPure
	codeWritesValue       = goimport.CodeWritesValue
	codeWritesCopy        = goimport.CodeWritesCopy
)
