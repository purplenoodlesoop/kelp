package syntax

import "line/internal/diag"

// Kind is the kind of a token.
type Kind uint8

// Token kinds. The lexer produces exactly these; nothing else.
const (
	EOF Kind = iota
	// Newline is a significant line break: one that ends a step or a
	// declaration. The lexer drops line breaks that SPEC.md section 2
	// "Newlines" makes insignificant by looking only at tokens: inside (...)
	// or [...], after a line ending in a binary operator, ",", "=", "=>",
	// "->", "!" or an opening bracket, and before a line beginning with "."
	// or "|>". Consecutive newlines collapse into one token. The parser skips
	// Newline tokens inside braces that hold comma-separated items (record,
	// match, handler and declaration bodies), because only it knows which
	// kind of brace it is in.
	Newline

	// Literals and names.
	LowerIdent // lower-case identifier, including "_": x, map, _tmp, _
	UpperIdent // upper-case identifier: Option, Some, Std, Http
	Int        // 42
	Float      // 1.5
	String     // "text"; Token.Text is the raw source including quotes

	// Keywords. True and False are not keywords: they are UpperIdent tokens
	// that the parser turns into boolean literals (and that may not be
	// declared). "deriving" is contextual: a LowerIdent accepted only after a
	// data declaration's body.
	KwImport
	KwGo
	KwAs
	KwExport
	KwType
	KwData
	KwEffect
	KwClass
	KwInstance
	KwWhere
	KwLet
	KwIf
	KwElse
	KwMatch
	KwHandle
	KwAbort
	KwReturn
	KwTest
	KwAssert // not in SPEC.md's keyword list; see doc/decisions.md

	// Punctuation.
	LParen   // (
	RParen   // )
	LBracket // [
	RBracket // ]
	LBrace   // {
	RBrace   // }
	Comma    // ,
	Colon    // :
	Dot      // .
	Ellipsis // ...
	Assign   // =
	FatArrow // =>
	Arrow    // ->
	Bang     // !  (effect row marker in types; logical not in expressions)
	Bar      // |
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
	KwImport: "import", KwGo: "go", KwAs: "as", KwExport: "export", KwType: "type",
	KwData: "data", KwEffect: "effect", KwClass: "class", KwInstance: "instance",
	KwWhere: "where", KwLet: "let", KwIf: "if", KwElse: "else", KwMatch: "match",
	KwHandle: "handle", KwAbort: "abort", KwReturn: "return", KwTest: "test",
	KwAssert: "assert",
	LParen:   "(", RParen: ")", LBracket: "[", RBracket: "]", LBrace: "{", RBrace: "}",
	Comma: ",", Colon: ":", Dot: ".", Ellipsis: "...", Assign: "=", FatArrow: "=>",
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

// Keywords maps every keyword spelling to its kind.
var Keywords = map[string]Kind{
	"import": KwImport, "go": KwGo, "as": KwAs, "export": KwExport, "type": KwType,
	"data": KwData, "effect": KwEffect, "class": KwClass, "instance": KwInstance,
	"where": KwWhere, "let": KwLet, "if": KwIf, "else": KwElse, "match": KwMatch,
	"handle": KwHandle, "abort": KwAbort, "return": KwReturn, "test": KwTest,
	"assert": KwAssert,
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
