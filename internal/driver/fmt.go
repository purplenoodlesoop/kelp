package driver

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"kelp/internal/diag"
	"kelp/internal/syntax"
)

// Fmt rewrites the .kelp files named by paths (files, or directories
// searched recursively) in the canonical layout of syntax.Format. With
// check set it writes nothing. It returns the files that changed (or would
// change), slash-separated and relative to opt.Dir, sorted.
//
// Fmt needs no project: any .kelp file can be formatted. A file with
// syntax errors is reported and left alone. As a safety net the formatted
// text is parsed again; if it does not parse cleanly, or formatting it
// again changes it, the file is left alone and the formatter bug is
// reported as an internal error.
func Fmt(ctx context.Context, opt *Options, paths []string, check bool) ([]string, []diag.Diagnostic, error) {
	s, err := newSession(ctx, opt, modeCheck)
	if err != nil {
		return nil, nil, err
	}
	s.tm.start("discover")
	files, ds := fmtFiles(s.dir, paths)
	s.diags.Add(ds...)
	s.tm.stop()

	s.tm.start("format")
	changed := make([]bool, len(files))
	errs := make([]error, len(files))
	parallel(len(files), s.par, func(i int) {
		if s.ctx.Err() != nil {
			return
		}
		changed[i], errs[i] = s.formatFile(files[i], check)
	})
	s.tm.stop()
	var out []string
	for i, f := range files {
		if errs[i] != nil && err == nil {
			err = errs[i]
		}
		if changed[i] {
			out = append(out, f.name)
		}
	}
	if err == nil {
		err = ctx.Err()
	}
	return out, s.finish(), err
}

type fmtFile struct {
	path string // absolute
	name string // span name: relative to the working directory, slash-separated
}

// fmtFiles expands command-line paths into .kelp files. Directories are
// walked like Go's ./... pattern: names starting with "." or "_",
// testdata and vendor are skipped; nested Go modules are not.
func fmtFiles(dir string, args []string) ([]fmtFile, []diag.Diagnostic) {
	var files []fmtFile
	var ds []diag.Diagnostic
	seen := map[string]bool{}
	add := func(abs string) {
		if seen[abs] {
			return
		}
		seen[abs] = true
		name := abs
		if rel, err := filepath.Rel(dir, abs); err == nil && !strings.HasPrefix(rel, "..") {
			name = rel
		}
		files = append(files, fmtFile{path: abs, name: filepath.ToSlash(name)})
	}
	for _, a := range args {
		abs := absIn(dir, a)
		st, err := os.Stat(abs)
		if err != nil {
			ds = append(ds, diag.Errorf(CodeFileNotFound, diag.Span{}, "%s: no such file or directory", a))
			continue
		}
		if !st.IsDir() {
			add(abs)
			continue
		}
		_ = filepath.WalkDir(abs, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			name := d.Name()
			if d.IsDir() {
				if p != abs && (strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "testdata" || name == "vendor") {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(name, ".kelp") {
				add(p)
			}
			return nil
		})
	}
	slices.SortFunc(files, func(a, b fmtFile) int { return strings.Compare(a.name, b.name) })
	return files, ds
}

// formatFile formats one file and reports whether its content changes.
func (s *session) formatFile(f fmtFile, check bool) (bool, error) {
	src, err := os.ReadFile(f.path)
	if err != nil {
		s.diags.Add(diag.Errorf(CodeFileNotFound, diag.Span{File: f.name}, "cannot read %s: %v", f.name, err))
		return false, nil
	}
	out, ok := s.format(f.name, src, true)
	if !ok || bytes.Equal(out, src) {
		return false, nil
	}
	if check {
		return true, nil
	}
	if err := writeAtomic(f.path, out); err != nil {
		return false, err
	}
	return true, nil
}

// format returns the canonical form of src. ok is false when src has
// syntax errors (reported when report is set) or the formatter misbehaved
// (always reported).
func (s *session) format(name string, src []byte, report bool) ([]byte, bool) {
	m, ds, d := s.parseGuarded(name, src)
	if d != nil {
		s.bug(*d)
		return nil, false
	}
	if len(m.Pipes) > 0 {
		ds = append(ds, diag.Errorf(syntax.CodeOldSyntax, m.Pipes[0].Range, "Kelp has no |>, so there is no layout for it").
			WithNote("kelp check says how it is written"))
	}
	if diag.HasErrors(ds) {
		if report {
			s.diags.Add(ds...)
		}
		return nil, false
	}
	var b bytes.Buffer
	var ferr error
	if d := guard("format", "", name, func() { ferr = s.fe.Format(&b, m) }); d != nil {
		s.bug(*d)
		return nil, false
	}
	if ferr != nil {
		s.bug(internalError("format", "", name, ferr.Error()))
		return nil, false
	}
	out := b.Bytes()
	// The formatted text must parse cleanly and be a fixed point.
	m2, ds2, d2 := s.parseGuarded(name, out)
	if d2 != nil || diag.HasErrors(ds2) {
		msg := "the formatted text does not parse"
		if len(ds2) > 0 {
			msg += ": " + ds2[0].Error()
		}
		s.bug(internalError("format", "", name, msg))
		return nil, false
	}
	var again bytes.Buffer
	if d := guard("format", "", name, func() { ferr = s.fe.Format(&again, m2) }); d != nil || ferr != nil || !bytes.Equal(again.Bytes(), out) {
		s.bug(internalError("format", "", name, "formatting is not idempotent on this file"))
		return nil, false
	}
	return out, true
}

func (s *session) parseGuarded(name string, src []byte) (m *syntax.Module, ds []diag.Diagnostic, d *diag.Diagnostic) {
	d = guard("parse", "", name, func() { m, ds = s.fe.Parse(name, src) })
	return
}
