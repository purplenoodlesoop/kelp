// Package diag defines source positions, spans and diagnostics, the two
// output formats of SPEC.md "Diagnostics", and a collector that every phase
// of the compiler uses to report errors without stopping at the first one.
//
// Every other package depends on this one and on nothing it does not need;
// diag itself depends only on the standard library.
package diag

import (
	"fmt"
	"strconv"
)

// Pos is a position in a source file.
//
// Line and Col are 1-based; Col counts bytes of UTF-8 from the start of the
// line (the same unit Go's own tools and //line directives use). Offset is
// the 0-based byte offset from the start of the file. The zero Pos means
// "unknown".
type Pos struct {
	Offset int `json:"offset"`
	Line   int `json:"line"`
	Col    int `json:"col"`
}

// IsValid reports whether p denotes a real position.
func (p Pos) IsValid() bool { return p.Line > 0 }

// Before reports whether p comes strictly before q in the same file.
func (p Pos) Before(q Pos) bool { return p.Offset < q.Offset }

// Span is a half-open range [Start, End) of a source file.
//
// File is the path of the file as the driver named it: slash-separated and
// relative to the project root for project modules, and "$std/<Module/Path>.kelp"
// for modules of the embedded standard library (doc/architecture.md,
// "Spans and file names"). A Span with a File and zero positions refers to a
// whole file.
type Span struct {
	File  string `json:"file"`
	Start Pos    `json:"start"`
	End   Pos    `json:"end"`
}

// IsValid reports whether s has a known start position.
func (s Span) IsValid() bool { return s.Start.IsValid() }

// Join returns the smallest span covering both s and t. If either is
// invalid the other is returned. Spans from different files are not joined;
// s is returned.
func (s Span) Join(t Span) Span {
	switch {
	case !t.IsValid():
		return s
	case !s.IsValid():
		return t
	case s.File != t.File:
		return s
	}
	r := s
	if t.Start.Before(r.Start) {
		r.Start = t.Start
	}
	if r.End.Before(t.End) {
		r.End = t.End
	}
	return r
}

// String renders the start of the span as "file:line:col", or "file" when
// the position is unknown.
func (s Span) String() string {
	if !s.IsValid() {
		return s.File
	}
	return s.File + ":" + strconv.Itoa(s.Start.Line) + ":" + strconv.Itoa(s.Start.Col)
}

// Severity classifies a diagnostic.
type Severity uint8

const (
	// Error makes the compilation fail.
	Error Severity = iota
	// Warning is reported but does not fail the compilation.
	Warning
	// Note is informational.
	Note
)

// String returns the lower-case name used by both output formats.
func (s Severity) String() string {
	switch s {
	case Error:
		return "error"
	case Warning:
		return "warning"
	case Note:
		return "note"
	}
	return "severity(" + strconv.Itoa(int(s)) + ")"
}

// MarshalText implements encoding.TextMarshaler.
func (s Severity) MarshalText() ([]byte, error) { return []byte(s.String()), nil }

// UnmarshalText implements encoding.TextUnmarshaler.
func (s *Severity) UnmarshalText(b []byte) error {
	switch string(b) {
	case "error":
		*s = Error
	case "warning":
		*s = Warning
	case "note":
		*s = Note
	default:
		return fmt.Errorf("diag: unknown severity %q", b)
	}
	return nil
}

// Code is a stable diagnostic code: "E" followed by four digits, for every
// severity. Codes are never reused for a different meaning. Each package
// declares its codes in its own codes.go, inside the range assigned to it in
// doc/architecture.md.
type Code string

// Related is a secondary location that explains a diagnostic, for example
// the earlier definition in a "defined twice" error.
type Related struct {
	Span    Span   `json:"span"`
	Message string `json:"message"`
}

// TextEdit replaces the text of Span with NewText. An empty span (Start ==
// End) inserts.
type TextEdit struct {
	Span    Span   `json:"span"`
	NewText string `json:"newText"`
}

// Fix is a suggested change that resolves a diagnostic.
type Fix struct {
	Message string     `json:"message"`
	Edits   []TextEdit `json:"edits"`
}

// Diagnostic is one message from the compiler.
//
// The JSON encoding of a Diagnostic is the --json wire format: field names
// and order are part of the contract (doc/architecture.md, "Diagnostics").
type Diagnostic struct {
	Code     Code      `json:"code"`
	Severity Severity  `json:"severity"`
	Message  string    `json:"message"`
	Span     Span      `json:"span"`
	Notes    []string  `json:"notes,omitempty"`
	Related  []Related `json:"related,omitempty"`
	Fix      *Fix      `json:"fix,omitempty"`
}

// Errorf builds an error diagnostic.
func Errorf(code Code, span Span, format string, args ...any) Diagnostic {
	return Diagnostic{Code: code, Severity: Error, Span: span, Message: fmt.Sprintf(format, args...)}
}

// Warningf builds a warning diagnostic.
func Warningf(code Code, span Span, format string, args ...any) Diagnostic {
	return Diagnostic{Code: code, Severity: Warning, Span: span, Message: fmt.Sprintf(format, args...)}
}

// WithNote returns d with a note appended.
func (d Diagnostic) WithNote(format string, args ...any) Diagnostic {
	d.Notes = append(append([]string(nil), d.Notes...), fmt.Sprintf(format, args...))
	return d
}

// WithRelated returns d with a related span appended.
func (d Diagnostic) WithRelated(span Span, format string, args ...any) Diagnostic {
	d.Related = append(append([]Related(nil), d.Related...), Related{Span: span, Message: fmt.Sprintf(format, args...)})
	return d
}

// WithFix returns d with the given fix.
func (d Diagnostic) WithFix(message string, edits ...TextEdit) Diagnostic {
	d.Fix = &Fix{Message: message, Edits: edits}
	return d
}

// Error implements the error interface with the human first line, so a
// Diagnostic can travel through APIs that return error.
func (d Diagnostic) Error() string { return headline(d) }

// HasErrors reports whether any diagnostic in ds has severity Error.
func HasErrors(ds []Diagnostic) bool {
	for _, d := range ds {
		if d.Severity == Error {
			return true
		}
	}
	return false
}
