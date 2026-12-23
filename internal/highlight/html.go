package highlight

import (
	"fmt"
	"io"
	"strings"
)

// Style is how a kind looks on a dark and on a light ground.
type Style struct {
	Dark, Light  string
	Bold, Italic bool
}

// The ground and the plain text of the recommended colours.
var (
	ground = Style{Dark: "#06222d", Light: "#fbfdf9"}
	ink    = Style{Dark: "#d6e8df", Light: "#06242c"}
)

// Styles are the recommended colours, as in doc/highlighting.md.
var Styles = map[Kind]Style{
	Keyword:       {Dark: "#a9b8f5", Light: "#4a55b8"},
	Operator:      {Dark: "#8fb3ad", Light: "#4f6e6c"},
	Punctuation:   {Dark: "#7d9f9b", Light: "#5e7775"},
	Comment:       {Dark: "#7a9c97", Light: "#627a77"},
	Doc:           {Dark: "#9dbfb0", Light: "#4a6d61"},
	Number:        {Dark: "#f3c6a5", Light: "#8f5217"},
	Character:     {Dark: "#b9e4a0", Light: "#3b7526"},
	String:        {Dark: "#b9e4a0", Light: "#3b7526"},
	Escape:        {Dark: "#e8f2a0", Light: "#646f00"},
	Interpolation: {Dark: "#f2fff8", Light: "#06242c"},
	External:      {Dark: "#9fd6b0", Light: "#25704c"},
	Type:          {Dark: "#7fccbd", Light: "#0b6b73"},
	TypeVar:       {Dark: "#b5ded6", Light: "#35787a", Italic: true},
	Effect:        {Dark: "#ff9d78", Light: "#b03a1a", Bold: true},
	Class:         {Dark: "#8cc4ee", Light: "#1f66a5"},
	Module:        {Dark: "#9ab6c6", Light: "#526b7a"},
	Variant:       {Dark: "#eeb0d4", Light: "#a0357a"},
	Literal:       {Dark: "#f3c6a5", Light: "#8f5217"},
	Declaration:   {Dark: "#f0c95a", Light: "#7a5a0a", Bold: true},
	Function:      {Dark: "#f0c95a", Light: "#7a5a0a"},
	Constant:      {Dark: "#f3c6a5", Light: "#8f5217"},
	Parameter:     {Dark: "#efe3c8", Light: "#5c4a1e"},
	Local:         ink,
	Field:         {Dark: "#c2d8ea", Light: "#35506a"},
}

// HTML writes src as a "pre" element after a "style" element with the
// recommended colours, which follow the reader's dark or light setting. Every
// piece that is not Plain is a "span" whose class is its kind.
func HTML(out io.Writer, src []byte, pieces []Piece) error {
	var b strings.Builder
	b.WriteString("<style>\n")
	rule := func(at, color, more string) { fmt.Fprintf(&b, "%s { color: %s%s }\n", at, color, more) }
	sheet := func(pick func(Style) string, weights bool) {
		rule(".kelp", pick(ink), "; background: "+pick(ground))
		for _, k := range Kinds {
			s, more := Styles[k], ""
			if weights && s.Bold {
				more += "; font-weight: 600"
			}
			if weights && s.Italic {
				more += "; font-style: italic"
			}
			rule(".kelp ."+string(k), pick(s), more)
		}
	}
	sheet(func(s Style) string { return s.Light }, true)
	b.WriteString("@media (prefers-color-scheme: dark) {\n")
	sheet(func(s Style) string { return s.Dark }, false)
	b.WriteString("}\n</style>\n<pre class=\"kelp\"><code>")
	for _, p := range pieces {
		text := escaper.Replace(string(src[p.Start:p.End]))
		if p.Kind == Plain {
			b.WriteString(text)
		} else {
			fmt.Fprintf(&b, "<span class=\"%s\">%s</span>", p.Kind, text)
		}
	}
	b.WriteString("</code></pre>\n")
	_, err := io.WriteString(out, b.String())
	return err
}

var escaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
