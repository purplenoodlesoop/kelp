package diag

import (
	"bytes"
	"encoding/json"
	"io"
	"strconv"
	"strings"
)

// WriteJSON writes ds to w in the --json format: one JSON object per
// diagnostic, one per line, and nothing else.
func WriteJSON(w io.Writer, ds []Diagnostic) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	for _, d := range ds {
		if err := enc.Encode(d); err != nil {
			return err
		}
	}
	return nil
}

// ReadJSON parses the --json format back into diagnostics. Blank lines are
// skipped. End-to-end tests use it to compare expected diagnostics.
func ReadJSON(r io.Reader) ([]Diagnostic, error) {
	dec := json.NewDecoder(r)
	var ds []Diagnostic
	for dec.More() {
		var d Diagnostic
		if err := dec.Decode(&d); err != nil {
			return ds, err
		}
		ds = append(ds, d)
	}
	return ds, nil
}

// HumanOptions configures WriteHuman.
type HumanOptions struct {
	// Source, if non-nil, returns the contents of a file named in a span so
	// that the primary line can be quoted with an underline. Returning nil
	// omits the excerpt.
	Source func(file string) []byte
}

// WriteHuman writes ds to w in the human format. The first line of every
// diagnostic is exactly
//
//	file:line:col: error[E0001]: message
//
// followed, when available, by the quoted source line with an underline,
// one "file:line:col: note: message" line per related span, one indented
// "note: ..." line per note, and an indented "fix: ..." line.
func WriteHuman(w io.Writer, ds []Diagnostic, opt HumanOptions) error {
	var b bytes.Buffer
	for _, d := range ds {
		b.WriteString(headline(d))
		b.WriteByte('\n')
		if opt.Source != nil {
			excerpt(&b, d.Span, opt.Source(d.Span.File))
		}
		for _, r := range d.Related {
			b.WriteString(location(r.Span))
			b.WriteString("note: ")
			b.WriteString(r.Message)
			b.WriteByte('\n')
		}
		for _, n := range d.Notes {
			b.WriteString("    note: ")
			b.WriteString(n)
			b.WriteByte('\n')
		}
		if d.Fix != nil {
			b.WriteString("    fix: ")
			b.WriteString(d.Fix.Message)
			b.WriteByte('\n')
		}
	}
	_, err := w.Write(b.Bytes())
	return err
}

func location(s Span) string {
	switch {
	case s.File == "":
		return ""
	case !s.IsValid():
		return s.File + ": "
	}
	return s.String() + ": "
}

func headline(d Diagnostic) string {
	return location(d.Span) + d.Severity.String() + "[" + string(d.Code) + "]: " + d.Message
}

// excerpt quotes the first line of s from src and underlines the spanned
// columns. Tabs in the prefix are kept so the underline lines up.
func excerpt(b *bytes.Buffer, s Span, src []byte) {
	if src == nil || !s.IsValid() {
		return
	}
	lines := strings.Split(string(src), "\n")
	if s.Start.Line > len(lines) {
		return
	}
	text := strings.TrimRight(lines[s.Start.Line-1], "\r")
	start := min(max(s.Start.Col-1, 0), len(text))
	end := len(text)
	if s.End.Line == s.Start.Line {
		end = min(max(s.End.Col-1, start), len(text))
	}
	width := max(end-start, 1)
	gutter := strconv.Itoa(s.Start.Line)
	pad := strings.Repeat(" ", len(gutter))
	b.WriteString(gutter + " | " + text + "\n")
	b.WriteString(pad + " | ")
	for _, r := range text[:start] {
		if r == '\t' {
			b.WriteByte('\t')
		} else {
			b.WriteByte(' ')
		}
	}
	b.WriteString("^" + strings.Repeat("~", width-1) + "\n")
}
