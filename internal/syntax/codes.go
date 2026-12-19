package syntax

import "line/internal/diag"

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
	// CodeSemicolon: a ";" in the source. Line has no semicolons; the lexer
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
