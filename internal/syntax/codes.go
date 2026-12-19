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
	// CodeTrailingComma: a comma before a closing brace, bracket or
	// parenthesis. Members are separated by commas with no trailing comma.
	CodeTrailingComma diag.Code = "E0116"
	// CodeMixedTypeBody: a type body mixing record fields and variants.
	CodeMixedTypeBody diag.Code = "E0117"
	// CodeMissingResult: a function, method or operation without "-> Type".
	CodeMissingResult diag.Code = "E0118"
	// CodeMissingParamName: a parameter without a name where there is a
	// body.
	CodeMissingParamName diag.Code = "E0119"
	// CodeBareArm: a match arm that is a bare variable or "_"; write
	// "else -> e" or "else name -> e".
	CodeBareArm diag.Code = "E0120"
	// CodeElseArmNotLast: an else arm that is not the last arm, or two
	// else arms.
	CodeElseArmNotLast diag.Code = "E0121"
	// CodeExportInstance: "export" before "instance"; instances are always
	// exported.
	CodeExportInstance diag.Code = "E0122"
	// CodeOldSyntax: a construct of the earlier syntax ("let", "=>",
	// "handle", "data", a "where" clause, an effect row after "!"), with a
	// message naming the current form. Reported once per construct.
	CodeOldSyntax diag.Code = "E0123"
)
