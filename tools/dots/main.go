// Command dots rewrites calls f(x, y) of a project into x.f(y), once, where
// the compiler finds the same f and the text reads at least as well. It works in
// the directory that it is given, which has to be a copy.
//
//	go run ./tools/dots <project directory> [-n]
//
// What it writes gives the same Go code as before but for positions: a file
// whose Go changes, or that no longer checks, gets its calls in halves until
// the one that makes the difference is found and left as it was.
package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"

	"kelp/internal/check"
	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/driver"
	"kelp/internal/emit"
	"kelp/internal/syntax"
)

type site struct {
	check.CallSite
	file       string
	start, end int
	edits      []edit
	why        string // why it stays, "" for one to rewrite
}

type edit struct {
	from, to int
	text     string
}

type round struct {
	sites []*site
	pipes map[*syntax.Pipe]string
	goOf  map[string]string // by module
	files map[string]string // module -> file
	ds    []diag.Diagnostic
	src   map[string][]byte
}

// Positions are the only difference that is allowed.
var positions = regexp.MustCompile(`/\*line [^*]*\*/|rt\.Sp\([^)]*\)|\.kelp:[0-9]+:[0-9]+|\s+`)

func normal(files []emit.File) string {
	var b strings.Builder
	for _, f := range files {
		b.WriteString("== " + f.Path + "\n")
		for _, l := range strings.Split(string(f.Content), "\n") {
			if !strings.HasPrefix(strings.TrimSpace(l), "//line") {
				b.WriteString(positions.ReplaceAllString(l, "") + "\n")
			}
		}
	}
	return b.String()
}

func run(dir string, paths []string) *round {
	r := &round{pipes: map[*syntax.Pipe]string{}, goOf: map[string]string{}, files: map[string]string{}, src: map[string][]byte{}}
	var mu sync.Mutex
	check.OnCall = func(c check.CallSite) {
		file := c.Call.Range.File
		if c.Pipe != nil {
			file = c.Pipe.Range.File
		}
		if strings.HasPrefix(file, "$") {
			return
		}
		mu.Lock()
		r.sites = append(r.sites, &site{CallSite: c, file: file})
		mu.Unlock()
	}
	check.OnPipe = func(module string, p *syntax.Pipe) {
		if strings.HasPrefix(p.Range.File, "$") {
			return
		}
		mu.Lock()
		r.pipes[p] = module
		mu.Unlock()
	}
	check.OnChecked = func(module string, m *core.Module) {
		if strings.HasPrefix(m.File, "$") {
			return
		}
		files, err := emit.Module(m, emit.Options{GenImportPath: "x/gen", ProjectFromGen: "../.."})
		text := normal(files)
		if err != nil {
			text = "error " + err.Error()
		}
		mu.Lock()
		r.goOf[module], r.files[module] = text, m.File
		mu.Unlock()
	}
	var err error
	r.ds, err = driver.Check(context.Background(), &driver.Options{Dir: dir, NoCache: true, Stdout: io.Discard, Stderr: io.Discard}, paths)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	return r
}

func parens(e syntax.Expr) syntax.Expr {
	for {
		p, ok := e.(*syntax.Paren)
		if !ok {
			return e
		}
		e = p.Inner
	}
}

func main() {
	check.AllowTuples()
	dir := os.Args[1]
	dry := slices.Contains(os.Args[2:], "-n")
	var paths []string
	for _, a := range os.Args[2:] {
		if a != "-n" {
			paths = append(paths, a)
		}
	}
	if len(paths) == 0 {
		paths = []string{"."}
	}
	first := run(dir, paths)
	if diag.HasErrors(first.ds) {
		for _, d := range first.ds {
			fmt.Println(d)
		}
		os.Exit(1)
	}
	byFile := map[string][]*site{}
	for _, s := range first.sites {
		if first.src[s.file] == nil {
			b, err := os.ReadFile(filepath.Join(dir, s.file))
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			first.src[s.file] = b
		}
		byFile[s.file] = append(byFile[s.file], s)
	}
	comments := map[string][][2]int{}
	for file, src := range first.src {
		m, _ := syntax.Parse(file, src)
		for _, c := range m.Comments {
			comments[file] = append(comments[file], [2]int{c.Range.Start.Offset, c.Range.End.Offset})
		}
	}
	for _, ss := range byFile {
		choose(ss, comments[ss[0].file])
	}
	report(first)
	if dry {
		return
	}

	// Rewrite, in halves where something goes wrong.
	good := map[string][]*site{}
	todo := map[string][][]*site{}
	for f, ss := range byFile {
		var out []*site
		for _, s := range ss {
			if s.why == "" {
				out = append(out, s)
			}
		}
		if len(out) > 0 {
			todo[f] = [][]*site{out}
		}
	}
	moduleOf := map[string]string{}
	for m, f := range first.files {
		moduleOf[f] = m
	}
	write := func(f string, ss []*site) {
		if err := os.WriteFile(filepath.Join(dir, f), rewritten(f, first.src[f], ss), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	for n := 0; len(todo) > 0; n++ {
		for f, chunks := range todo {
			write(f, append(slices.Clone(good[f]), chunks[0]...))
		}
		r := run(dir, paths)
		wrong := map[string]bool{}
		said := map[string]string{}
		for _, d := range r.ds {
			if d.Severity == diag.Error {
				wrong[d.Span.File] = true
				if said[d.Span.File] == "" {
					said[d.Span.File] = d.Message
				}
			}
		}
		fmt.Fprintf(os.Stderr, "round %d: %d files, %d with errors\n", n, len(todo), len(wrong))
		for f, chunks := range todo {
			chunk, rest := chunks[0], chunks[1:]
			m := moduleOf[f]
			switch ok := !wrong[f] && r.goOf[m] == first.goOf[m]; {
			case ok:
				good[f] = append(good[f], chunk...)
			case len(chunk) == 1:
				why := said[f]
				if why == "" {
					why = "other Go code" + firstDifference(first.goOf[m], r.goOf[m])
					if r.goOf[m] == "" {
						why = "a module below has errors"
					}
				}
				chunk[0].why = "fails: " + why
				fmt.Printf("left %s:%d %s: %s\n", f, chunk[0].Call.Range.Start.Line, chunk[0].Name, why)
			default:
				rest = append([][]*site{chunk[:len(chunk)/2], chunk[len(chunk)/2:]}, rest...)
			}
			if len(rest) == 0 {
				delete(todo, f)
				write(f, good[f])
			} else {
				todo[f] = rest
			}
		}
	}
	last := run(dir, paths)
	bad := 0
	for m, text := range first.goOf {
		if last.goOf[m] != text {
			bad++
			fmt.Printf("DIFFERENT %s\n", m)
		}
	}
	n := 0
	for _, ss := range good {
		n += len(ss)
	}
	fmt.Printf("rewrote %d calls in %d files; %d modules compared, %d differ; errors: %v\n", n, len(good), len(first.goOf), bad, diag.HasErrors(last.ds))
}

// rewritten applies the edits and removes the imports that nothing names any more.
func rewritten(file string, src []byte, ss []*site) []byte {
	var es []edit
	for _, s := range ss {
		es = append(es, s.edits...)
	}
	sort.SliceStable(es, func(i, j int) bool {
		if es[i].from != es[j].from {
			return es[i].from < es[j].from
		}
		return es[i].to < es[j].to
	})
	var out bytes.Buffer
	at := 0
	for _, e := range es {
		out.Write(src[at:e.from])
		out.WriteString(e.text)
		at = e.to
	}
	out.Write(src[at:])
	text := out.Bytes()
	m, ds := syntax.Parse(file, text)
	if diag.HasErrors(ds) {
		return text
	}
	if text = withoutUnused(src, text, m); true {
		m, _ = syntax.Parse(file, text)
	}
	var b bytes.Buffer
	if err := syntax.Format(&b, m); err != nil {
		return text
	}
	return b.Bytes()
}

var qualified = regexp.MustCompile(`\b([A-Z][A-Za-z0-9_]*)\b`)

// withoutUnused drops "import Std.X" when the new text no longer names X and the
// old one did.
func withoutUnused(old, text []byte, m *syntax.Module) []byte {
	names := func(src []byte) map[string]bool {
		out := map[string]bool{}
		m, _ := syntax.Parse("", src)
		end := 0
		if n := len(m.Imports); n > 0 {
			end = m.Imports[n-1].Range.End.Offset
		}
		body := slices.Clone(src)
		for _, c := range m.Comments {
			for i := c.Range.Start.Offset; i < c.Range.End.Offset; i++ {
				body[i] = ' '
			}
		}
		for _, w := range qualified.FindAll(body[end:], -1) {
			out[string(w)] = true
		}
		return out
	}
	before, now := names(old), names(text)
	for i := len(m.Imports) - 1; i >= 0; i-- {
		im := &m.Imports[i]
		if im.Export || len(im.Names) > 0 || im.Kind == syntax.ImportGo {
			continue
		}
		if q := im.Qualifier(); before[q] && !now[q] {
			end := im.Range.End.Offset
			for end < len(text) && text[end] != '\n' {
				end++
			}
			text = slices.Concat(text[:im.Range.Start.Offset], text[min(end+1, len(text)):])
		}
	}
	return text
}

func firstDifference(a, b string) string {
	x, y := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := range min(len(x), len(y)) {
		if x[i] != y[i] {
			return "\n  before " + x[i] + "\n  after  " + y[i]
		}
	}
	return ""
}
