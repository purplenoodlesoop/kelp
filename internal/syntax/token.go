package syntax

import "kelp/internal/diag"

// Kind is the kind of a token.
type Kind uint8

// Token kinds. The lexer produces exactly these; nothing else. Comments
// are not tokens: Parse collects them into Module.Comments.
const (
	EOF Kind = iota
	// Newline is a significant line break: one that ends a step of a block
	// or a declaration. The lexer drops line breaks that SPEC.md section 2
	// "Braces, commas and newlines" makes insignificant by looking only at
	// tokens: inside (...), [...] or the ${...} of a string, after a line
	// ending in a binary operator other than ">", ",", "=", "->" or an
	// opening bracket, and before a line beginning with "." or "|".
	// Consecutive newlines collapse into one token. The parser skips Newline
	// tokens between the comma-separated members of braces (effect, class and
	// instance bodies, match arms), because only it knows which kind of brace
	// it is in.
	Newline

	// Literals and names.
	LowerIdent // lower-case identifier: x, map, _tmp, go, js
	UpperIdent // upper-case identifier: Option, Some, Std, Http, _Row
	Underscore // _
	Int        // 42, 1_000, 0xFF, 0b1010, 0o17
	Float      // 1.5, 1e9, 1.5e-9
	Char       // 'a'; Token.Text is the raw source including quotes
	String     // "text" or """text"""; Token.Text is the raw source including quotes

	// A string with interpolation, "a ${x} b ${y} c", is StrHead `"a ${`, the
	// tokens of x, StrMid `} b ${`, the tokens of y, StrTail `} c"`. The three
	// nest like brackets and are always balanced.
	StrHead
	StrMid
	StrTail

	// The 13 reserved keywords. True and False are not keywords: they are
	// UpperIdent tokens that the parser turns into boolean literals (and
	// that may not be declared). "go" and "js" are LowerIdent tokens that the
	// import scanner recognises directly after "import".
	KwImport
	KwAs
	KwExport
	KwOpaque
	KwType
	KwEffect
	KwClass
	KwInstance
	KwFn
	KwMatch
	KwIf
	KwElse
	KwAbort

	// Punctuation.
	LParen   // (
	RParen   // )
	LBracket // [
	RBracket // ]
	LBrace   // {
	RBrace   // }
	Comma    // ,
	Dot      // .
	Ellipsis // ...
	Assign   // =
	Arrow    // ->  (lambdas and match arms)
	Bang     // !  (logical not)
	Bar      // |  (variants and pattern alternatives)
	PipeGt   // |>, no part of the language (Pipe)
	OrOr     // ||
	AndAnd   // &&
	EqEq     // ==
	NotEq    // !=
	Lt       // <  (also opens type arguments)
	LtEq     // <=
	Gt       // >  (also closes type arguments; the lexer never emits ">>")
	GtEq     // >=
	PlusPlus // ++
	Plus     // +
	Minus    // -
	Star     // *
	Slash    // /
	Percent  // %

	// Other is a printable character that no token of Kelp has, "?" or "$". The
	// parser never accepts one, and reports it where it stands.
	Other
	numKinds
)

var kindNames = [...]string{
	EOF: "end of file", Newline: "newline",
	LowerIdent: "identifier", UpperIdent: "upper-case identifier",
	Underscore: "_",
	Int:        "integer", Float: "float", Char: "character", String: "string",
	StrHead: "string", StrMid: "string", StrTail: "string",
	KwImport: "import", KwAs: "as", KwExport: "export", KwOpaque: "opaque", KwType: "type",
	KwEffect: "effect", KwClass: "class", KwInstance: "instance", KwFn: "fn",
	KwMatch: "match", KwIf: "if", KwElse: "else", KwAbort: "abort",
	LParen: "(", RParen: ")", LBracket: "[", RBracket: "]", LBrace: "{", RBrace: "}",
	Comma: ",", Dot: ".", Ellipsis: "...", Assign: "=",
	Arrow: "->", Bang: "!", Bar: "|", PipeGt: "|>", OrOr: "||", AndAnd: "&&",
	EqEq: "==", NotEq: "!=", Lt: "<", LtEq: "<=", Gt: ">", GtEq: ">=",
	PlusPlus: "++", Plus: "+", Minus: "-", Star: "*", Slash: "/", Percent: "%", Other: "character",
}

// String returns the source spelling of punctuation and keywords and a
// description of other kinds; it is meant for diagnostics.
func (k Kind) String() string {
	if k < numKinds {
		return kindNames[k]
	}
	return "token"
}

// Keywords maps every reserved keyword spelling to its kind.
var Keywords = map[string]Kind{
	"import": KwImport, "as": KwAs, "export": KwExport, "opaque": KwOpaque,
	"type": KwType, "effect": KwEffect, "class": KwClass, "instance": KwInstance, "fn": KwFn,
	"match": KwMatch, "if": KwIf, "else": KwElse, "abort": KwAbort,
}

// Token is one lexical token.
type Token struct {
	Kind Kind
	// Text is the exact source text of the token (for String, including the
	// quotes and escapes; for Newline, empty).
	Text string
	Span diag.Span
}

// Lex splits src into tokens, ending with EOF. Lexical errors (bad escape,
// unterminated string, stray character) are reported as diagnostics and
// the lexer continues.
func Lex(filename string, src []byte) ([]Token, []diag.Diagnostic) {
	l := newLexer(filename, string(src), 0, 1)
	l.toks = make([]Token, 0, len(src)/4+8)
	l.skipBOM()
	l.run()
	return l.toks, l.diags
}
