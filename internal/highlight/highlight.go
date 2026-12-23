// Package highlight says of every byte of a Kelp file what it is, from the
// compiler's own tokens and syntax tree (doc/highlighting.md). It is the
// reference: a highlighter without the compiler is right when it agrees.
package highlight

import (
	"cmp"
	"strings"

	"kelp/internal/syntax"
)

// Kind is what a piece of a file is. Its text is also its name in the output
// of "kelp highlight" and the class of its element in HTML.
type Kind string

// The kinds, with their meaning and colours, are listed in doc/highlighting.md.
const (
	Plain         Kind = ""
	Keyword       Kind = "keyword"
	Operator      Kind = "operator"
	Punctuation   Kind = "punctuation"
	Comment       Kind = "comment"
	Doc           Kind = "doc"
	Number        Kind = "number"
	Character     Kind = "character"
	String        Kind = "string"
	Escape        Kind = "escape"
	Interpolation Kind = "interpolation"
	External      Kind = "external"
	Type          Kind = "type"
	TypeVar       Kind = "typevar"
	Effect        Kind = "effect"
	Class         Kind = "class"
	Module        Kind = "module"
	Variant       Kind = "variant"
	Literal       Kind = "literal"
	Declaration   Kind = "declaration"
	Function      Kind = "function"
	Constant      Kind = "constant"
	Parameter     Kind = "parameter"
	Local         Kind = "local"
	Field         Kind = "field"
)

// Kinds lists every kind but Plain, in the order of doc/highlighting.md.
var Kinds = []Kind{
	Keyword, Operator, Punctuation,
	Comment, Doc,
	Number, Character, String, Escape, Interpolation, External,
	Type, TypeVar, Effect, Class, Module, Variant, Literal,
	Declaration, Function, Constant, Parameter, Local, Field,
}

// Piece is the text src[Start:End] of one kind.
type Piece struct {
	Kind       Kind
	Start, End int
}

// File splits src into pieces that follow each other and cover all of it.
// White space outside texts and comments, and what is no part of Kelp, is
// Plain. A file that does not parse gets the same kinds wherever the parser
// recovered; the names it passed over are told by what stands beside them.
func File(name string, src []byte) []Piece {
	m, _ := syntax.Parse(name, src)
	toks, _ := syntax.Lex(name, src)
	kinds := make([]Kind, len(src))
	w := newWalker(m, toks)
	w.module()
	for i, t := range toks {
		w.paint(kinds, i, t)
	}
	for _, c := range m.Comments {
		k := Comment
		if strings.HasPrefix(c.Text, "///") && !strings.HasPrefix(c.Text, "////") {
			k = Doc
		}
		fill(kinds, c.Range.Start.Offset, c.Range.End.Offset, k)
	}
	pieces := []Piece{}
	for i, k := range kinds {
		if n := len(pieces); n > 0 && pieces[n-1].Kind == k {
			pieces[n-1].End = i + 1
		} else {
			pieces = append(pieces, Piece{Kind: k, Start: i, End: i + 1})
		}
	}
	return pieces
}

func fill(kinds []Kind, from, to int, k Kind) {
	for i := from; i < to; i++ {
		kinds[i] = k
	}
}

// paint gives the bytes of one token their kinds.
func (w *walker) paint(kinds []Kind, i int, t syntax.Token) {
	from, to := t.Span.Start.Offset, t.Span.End.Offset
	k, marked := w.marks[from]
	switch t.Kind {
	case syntax.EOF, syntax.Newline, syntax.Other:
		return
	case syntax.String, syntax.StrHead, syntax.StrMid, syntax.StrTail:
		if marked {
			fill(kinds, from, to, k)
			return
		}
		body := to
		if t.Kind == syntax.StrMid || t.Kind == syntax.StrTail {
			kinds[from] = Interpolation
			from++
		}
		if t.Kind == syntax.StrHead || t.Kind == syntax.StrMid {
			body -= 2
			fill(kinds, body, to, Interpolation)
		}
		paintText(kinds, w.src, from, body, String)
		return
	case syntax.Char:
		paintText(kinds, w.src, from, to, Character)
		return
	}
	if !marked {
		k = w.unmarked(i, t)
	}
	fill(kinds, from, to, k)
}

// paintText paints a text or character and the escapes in it.
func paintText(kinds []Kind, src string, from, to int, k Kind) {
	fill(kinds, from, to, k)
	for i := from; i < to-1; i++ {
		if src[i] != '\\' {
			continue
		}
		n := 1
		switch {
		case strings.IndexByte(`ntr0"'\$`, src[i+1]) >= 0:
			n = 2
		case strings.HasPrefix(src[i:to], `\u{`):
			if j := strings.IndexByte(src[i:to], '}'); j > 3 && j <= 9 && isHex(src[i+3:i+j]) {
				n = j + 1
			}
		}
		if n > 1 {
			fill(kinds, i, i+n, Escape)
			i += n - 1
		} else {
			i++ // an unknown escape stays text
		}
	}
}

func isHex(s string) bool {
	return strings.Trim(s, "0123456789abcdefABCDEF") == ""
}

// unmarked is the kind of a token that the tree says nothing about: what its
// spelling alone decides, and a guess for the names in a part of the file
// that does not parse.
func (w *walker) unmarked(i int, t syntax.Token) Kind {
	near := func(d int) syntax.Token {
		for i += d; i >= 0 && i < len(w.toks); i += d {
			if w.toks[i].Kind != syntax.Newline {
				return w.toks[i]
			}
		}
		return syntax.Token{Kind: syntax.EOF}
	}
	at := i
	next := near(1)
	i = at
	prev := near(-1)
	switch t.Kind {
	case syntax.LParen, syntax.RParen, syntax.LBracket, syntax.RBracket, syntax.LBrace, syntax.RBrace,
		syntax.Comma, syntax.Dot, syntax.Underscore, syntax.Lt, syntax.Gt:
		return Punctuation
	case syntax.Int, syntax.Float:
		return Number
	case syntax.UpperIdent:
		switch {
		case t.Text == "True" || t.Text == "False":
			return Literal
		case next.Kind == syntax.Dot:
			return w.names.qualifier(t.Text, "")
		case next.Kind == syntax.LParen:
			return Variant
		}
		return w.names.alone(t.Text)
	case syntax.LowerIdent:
		switch {
		case next.Kind == syntax.LParen || next.Kind == syntax.LBracket:
			return Function
		case prev.Kind == syntax.Dot:
			return Field
		}
		return cmp.Or(w.names.bare(t.Text), Local)
	}
	if syntax.Keywords[t.Text] == t.Kind && t.Text != "" {
		return Keyword
	}
	return Operator
}
