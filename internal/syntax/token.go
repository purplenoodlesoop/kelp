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
	// tokens: inside (...) or [...], after a line ending in a binary
	// operator, ",", "=", "->" or an opening bracket, and before a line
	// beginning with "." or "|>". Consecutive newlines collapse into one
	// token. The parser skips Newline tokens between the comma-separated
	// members of braces (records, type bodies, effect, class and instance
	// bodies, match arms, requirements), because only it knows which kind
	// of brace it is in (doc/architecture.md, "Braces").
	Newline

	// Literals and names.
	LowerIdent // lower-case identifier, including "_": x, map, _tmp, _, go, js
	UpperIdent // upper-case identifier: Option, Some, Std, Http
	Int        // 42
	Float      // 1.5
	String     // "text"; Token.Text is the raw source including quotes

	// The 11 reserved keywords. True and False are not keywords: they are
	// UpperIdent tokens that the parser turns into boolean literals (and
	// that may not be declared). "go" and "js" are LowerIdent tokens that the
	// import scanner recognises directly after "import".
	KwImport
	KwAs
	KwExport
	KwType
	KwEffect
	KwClass
	KwInstance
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
	Arrow    // ->  (function types, lambdas, match arms, results)
	Bang     // !  (logical not)
	Bar      // |  (open record tail)
	PipeGt   // |>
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
	numKinds
)

var kindNames = [...]string{
	EOF: "end of file", Newline: "newline",
	LowerIdent: "identifier", UpperIdent: "upper-case identifier",
	Int: "integer", Float: "float", String: "string",
	KwImport: "import", KwAs: "as", KwExport: "export", KwType: "type",
	KwEffect: "effect", KwClass: "class", KwInstance: "instance",
	KwMatch: "match", KwIf: "if", KwElse: "else", KwAbort: "abort",
	LParen: "(", RParen: ")", LBracket: "[", RBracket: "]", LBrace: "{", RBrace: "}",
	Comma: ",", Dot: ".", Ellipsis: "...", Assign: "=",
	Arrow: "->", Bang: "!", Bar: "|", PipeGt: "|>", OrOr: "||", AndAnd: "&&",
	EqEq: "==", NotEq: "!=", Lt: "<", LtEq: "<=", Gt: ">", GtEq: ">=",
	PlusPlus: "++", Plus: "+", Minus: "-", Star: "*", Slash: "/", Percent: "%",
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
	"import": KwImport, "as": KwAs, "export": KwExport, "type": KwType,
	"effect": KwEffect, "class": KwClass, "instance": KwInstance,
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
// the lexer continues. Owned by the parser engineer.
func Lex(filename string, src []byte) ([]Token, []diag.Diagnostic) {
	l := newLexer(filename, string(src), 0, 1)
	l.skipBOM()
	l.run()
	return l.toks, l.diags
}
