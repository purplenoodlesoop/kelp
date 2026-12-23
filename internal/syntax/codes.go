package syntax

import "kelp/internal/diag"

// Diagnostic codes of the lexer and parser: range E0100-E0199. Add new
// codes at the end of the range in use; never renumber.
const (
	// CodeUnexpectedToken: the parser found a token it cannot use here.
	CodeUnexpectedToken diag.Code = "E0100"
	// CodeBadCharacter: a character that starts no token.
	CodeBadCharacter diag.Code = "E0101"
	// CodeUnterminatedString: a string literal without its closing quote.
	CodeUnterminatedString diag.Code = "E0102"
	// CodeBadEscape: an unknown escape or malformed \u{...} in a string.
	CodeBadEscape diag.Code = "E0103"
	// CodeBadNumber: a malformed or out-of-range numeric literal.
	CodeBadNumber diag.Code = "E0104"
	// CodeImportAfterDecl: an import after the first declaration.
	CodeImportAfterDecl diag.Code = "E0105"
	// CodeEmptyBlock: "{ }" where a block is required.
	CodeEmptyBlock diag.Code = "E0106"
	// CodeBlockEndsWithLet: a block whose last step is not an expression.
	CodeBlockEndsWithLet diag.Code = "E0107"
	// CodeNonAssociative: chained comparison operators ("a < b < c").
	CodeNonAssociative diag.Code = "E0108"
	// CodeReservedName: True or False declared as a name.
	CodeReservedName diag.Code = "E0109"
)

// Codes added with the parser implementation.
const (
	// CodeSemicolon: a ";" in the source. Kelp has no semicolons; the lexer
	// treats it as a line break so that parsing continues as intended.
	CodeSemicolon diag.Code = "E0110"
	// CodeUnclosed: an opening bracket that is never closed.
	CodeUnclosed diag.Code = "E0111"
	// CodeTooDeep: expressions, types or patterns nested too deeply to
	// parse; the rest of the file is skipped.
	CodeTooDeep diag.Code = "E0112"
	// CodeImportForm: an import line that is not one of the four forms of
	// SPEC.md section 3, or that spans more than one line.
	CodeImportForm diag.Code = "E0113"
	// CodeElseOnNewLine: "else" at the start of a line, after the "}" of its
	// "if"; the newline already ended the "if".
	CodeElseOnNewLine diag.Code = "E0114"
)

// Codes added for the redesigned syntax (SPEC.md sections 2 to 7).
const (
	// CodeColon: a ":" in the source. Kelp has no colons; the message
	// points at the type-first form ("String id", not "id: String").
	CodeColon diag.Code = "E0115"
	// E0116 is retired: a trailing comma is accepted.
	// E0117 is retired: type declarations have no braces.
	// E0118 is retired: a missing result type means "returns nothing".
	// CodeMissingParamName: a parameter without a name where there is a
	// body.
	CodeMissingParamName diag.Code = "E0119"
	// CodeBareArm: a match arm that is a bare variable or "_"; write
	// "else -> e" or "else name -> e".
	CodeBareArm diag.Code = "E0120"
	// CodeElseArmNotLast: an else arm that is not the last arm, or two
	// else arms.
	CodeElseArmNotLast diag.Code = "E0121"
	// E0122 is retired: "export" before any declaration is CodeOldSyntax.

	// CodeOldSyntax: a construct of an earlier syntax or of another language
	// ("let", "=>", "return", "for", a result type after "->", a record in
	// braces, ...), with a message naming Kelp's form. Reported once per
	// construct.
	CodeOldSyntax diag.Code = "E0123"
)

// Codes added with the syntax of 2026-12-22.
const (
	// CodeBadName: underscores without a letter ("_1", "__"), or "_" where a
	// name is required.
	CodeBadName diag.Code = "E0124"
	// CodeImportLowerName: a function or constant in an import list.
	CodeImportLowerName diag.Code = "E0125"
	// CodeMixedFields: a product with both named and unnamed fields, or a
	// lambda with both typed and untyped parameters.
	CodeMixedFields diag.Code = "E0126"
	// CodeUnnamedFields: a declared type or variant with several unnamed
	// fields.
	CodeUnnamedFields diag.Code = "E0127"
	// CodeUnitResult: "()" written as the result of a function or function
	// type.
	CodeUnitResult diag.Code = "E0128"
	// CodeSingleVariant: "type T = V(...)", a single variant after "=".
	CodeSingleVariant diag.Code = "E0129"
	// CodeEmptyRequirements: "[]" as a list of requirements.
	CodeEmptyRequirements diag.Code = "E0130"
	// CodeNamedArgument: "name = value" or "...value" in the arguments of an
	// ordinary function.
	CodeNamedArgument diag.Code = "E0131"
	// CodeRest: a "..." in a place or form that is not allowed.
	CodeRest diag.Code = "E0132"
	// E0133 is unused: a float pattern is check.CodeFloatPattern, which also
	// covers an integer literal at type Float.
	// CodePatternForm: a pattern form used where it is not allowed:
	// alternatives outside a match arm, a nested type test, interpolation, or
	// "|" and "as" mixed without parentheses.
	CodePatternForm diag.Code = "E0134"
	// CodeDocComment: a "///" comment that documents nothing.
	CodeDocComment diag.Code = "E0135"
	// CodeBadChar: a character literal that does not hold exactly one
	// character.
	CodeBadChar diag.Code = "E0136"
	// CodeMultilineString: a multi-line string whose lines or quotes are not
	// laid out as required.
	CodeMultilineString diag.Code = "E0137"
	// CodeExternalName: an external name ("as \"x\"") where none is allowed.
	CodeExternalName diag.Code = "E0138"
	// CodeGuard: a guard on an operation arm or an else arm.
	CodeGuard diag.Code = "E0139"
	// CodeEmptyParens: "None()", a variant or type without fields written
	// with parentheses.
	CodeEmptyParens diag.Code = "E0140"
	// CodeOpaqueAlias: "opaque" before an alias.
	CodeOpaqueAlias diag.Code = "E0141"
	// CodeInterpolation: an unclosed "${" in a string, or interpolation where
	// a plain string is required.
	CodeInterpolation diag.Code = "E0142"
	// CodeWith: a step "with" without anything after it, without a call, or in a
	// place that is no step.
	CodeWith diag.Code = "E0143"
)
