package driver

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"

	"kelp/internal/diag"
	"kelp/internal/highlight"
)

// HighlightItem is one line of "kelp highlight --json": a piece of the file and
// what it is. Lines and columns begin at 1 and columns count bytes, as in
// diagnostics; what stands between two pieces is plain.
type HighlightItem struct {
	Kind  highlight.Kind `json:"kind"`
	Text  string         `json:"text"`
	Start int            `json:"start"`
	End   int            `json:"end"`
	Line  int            `json:"line"`
	Col   int            `json:"col"`
}

// Highlight writes what every part of one file is, as HTML or, with
// opt.JSON, as one JSON object per piece. Like Fmt it needs no project, and a
// file with syntax errors is no failure: nothing is reported about it.
func Highlight(ctx context.Context, opt *Options, path string) ([]diag.Diagnostic, error) {
	s, err := newSession(ctx, opt, modeCheck)
	if err != nil {
		return nil, err
	}
	name := filepath.ToSlash(path)
	src, err := os.ReadFile(absIn(s.dir, path))
	if err != nil {
		s.diags.Add(diag.Errorf(CodeFileNotFound, diag.Span{}, "cannot read %s: %v", name, err))
		return s.finish(), nil
	}
	s.tm.start("highlight")
	defer s.tm.stop()
	var pieces []highlight.Piece
	if d := guard("highlight", "", name, func() { pieces = highlight.File(name, src) }); d != nil {
		s.bug(*d)
		return s.finish(), nil
	}
	if opt.JSON {
		return s.finish(), writePieces(opt.Stdout, src, pieces)
	}
	return s.finish(), highlight.HTML(opt.Stdout, src, pieces)
}

func writePieces(out io.Writer, src []byte, pieces []highlight.Piece) error {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	line, start := 1, 0
	for _, p := range pieces {
		text := src[p.Start:p.End]
		if p.Kind != highlight.Plain {
			if err := enc.Encode(HighlightItem{p.Kind, string(text), p.Start, p.End, line, p.Start - start + 1}); err != nil {
				return err
			}
		}
		if n := bytes.LastIndexByte(text, '\n'); n >= 0 {
			line += bytes.Count(text, []byte("\n"))
			start = p.Start + n + 1
		}
	}
	_, err := out.Write(b.Bytes())
	return err
}
