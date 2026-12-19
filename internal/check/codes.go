package check

import (
	"line/internal/diag"
	"line/internal/goimport"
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
	CodeUnknownName            diag.Code = "E0200" // a name not in scope
	CodeUnknownImport          diag.Code = "E0201" // an imported module missing from Config.Deps
	CodeDuplicateDefinition    diag.Code = "E0202" // a name defined twice in one namespace
	CodeNotExported            diag.Code = "E0203" // an imported name the module does not export
	CodeExportWithoutSignature diag.Code = "E0204" // "export" on a value without a signature
	CodeMissingDefinition      diag.Code = "E0205" // a signature without a definition outside the standard library
	CodeAmbiguousName          diag.Code = "E0206" // an unqualified name brought in by two imports
	CodeOrphanInstance         diag.Code = "E0207" // an instance outside its class's and its head's modules
	CodeDuplicateInstance      diag.Code = "E0208" // two instances for one class and head
	CodeBadMain                diag.Code = "E0209" // main without the type () -> Unit ! {Go}
	CodeMisplacedSignature     diag.Code = "E0210" // a signature not followed by its definition

	CodeTypeMismatch        diag.Code = "E0300" // two types that do not unify
	CodeKindMismatch        diag.Code = "E0301" // a type used at the wrong kind
	CodeInfiniteType        diag.Code = "E0302" // occurs check
	CodeArityMismatch       diag.Code = "E0303" // wrong number of arguments or type arguments
	CodeNoInstance          diag.Code = "E0304" // no instance for a constraint
	CodeAmbiguousType       diag.Code = "E0305" // a constraint on a variable that appears nowhere else
	CodeResultDiscarded     diag.Code = "E0306" // a non-last block step whose type is not Unit
	CodeMissingElse         diag.Code = "E0307" // if without else at a type other than Unit
	CodeUnknownField        diag.Code = "E0308" // a record has no such field
	CodeMissingMethod       diag.Code = "E0309" // an instance lacks a method without default
	CodeSignatureTooGeneral diag.Code = "E0310" // a definition less polymorphic than its signature
	CodeDuplicateField      diag.Code = "E0311" // a label twice in a record type, literal or pattern
	CodeLiteralRange        diag.Code = "E0312" // an integer literal that does not fit its type
	CodeUnknownMethod       diag.Code = "E0313" // an instance defines a method its class lacks

	CodeUnhandledEffect     diag.Code = "E0400" // an effect left in a row that must not have it
	CodeIncompleteHandler   diag.Code = "E0401" // a handle missing a clause for an operation
	CodeAbortOutsideHandler diag.Code = "E0402" // abort outside a handler clause
	CodeUnknownOperation    diag.Code = "E0403" // a handler clause for an unknown operation
	CodeEffectfulTest       diag.Code = "E0404" // a test performing effects other than Go
	CodeAssertOutsideTest   diag.Code = "E0405" // assert outside a test body
	CodeEffectfulTopLevel   diag.Code = "E0406" // a top-level value (not a function) with effects

	CodeNonExhaustive  diag.Code = "E0450" // a match that misses a case (named in the message)
	CodeRefutable      diag.Code = "E0451" // a refutable pattern in let, a parameter or a clause
	CodePatternArity   diag.Code = "E0452" // a constructor pattern with the wrong number of fields
	CodeUnreachableArm diag.Code = "E0453" // a match arm no value can reach (warning)
)

// Codes added by the checker engineer (appended to their sub-ranges).
const (
	CodeBadInstanceHead diag.Code = "E0211" // an instance head that is not a constructor applied to distinct variables
	CodeBadNative       diag.Code = "E0212" // a native signature with constraints, or a native outside a function type
	CodeDuplicateClause diag.Code = "E0407" // two handler clauses for one operation
	CodeBadTestBody     diag.Code = "E0408" // a test body whose value is not Unit
)

// Go-import codes, reported by the checker with spans.
const (
	codeUnknownMember     = goimport.CodeUnknownMember
	codeUnsupportedMember = goimport.CodeUnsupportedMember
	codeUnknownSelector   = goimport.CodeUnknownSelector
	codeNotAssignable     = goimport.CodeNotAssignable
	codeNotAFunction      = goimport.CodeNotAFunction
)
