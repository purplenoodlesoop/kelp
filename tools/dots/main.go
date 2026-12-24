// Command dots rewrites a project once: x |> f(y) and f(x, y) become x.f(y) where
// the compiler finds the same f and the text reads at least as well, and a pipe
// becomes an ordinary call elsewhere.
//
//	go run ./tools/dots [-n] [-library <repository>] <project directory> [file or directory ...]
//
// The Go code stays the same but for positions, and every run proves it: a file
// whose Go changes, or that no longer checks, gets its changes in halves until
// the one that makes the difference is found and left as it was. A second run
// changes nothing. -n only counts. -with <directory> takes std/ and lib/ from there. With -library it rewrites std/ and lib/ of a
// repository of Kelp, as far as the project imports them, and not the project.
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
	line       int
}

type edit struct {
	from, to int
	text     string
}

type round struct {
	sites []*site
	pipes []*site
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

// library is the repository whose std/ and lib/ are rewritten, or "".
var library string

// sources is a directory with another std/ and lib/ than the compiler's, or "".
var sources string

// wanted reports whether a file is one to rewrite, and where it is.
func pathOf(dir, file string) (string, bool) {
	if rest, ok := strings.CutPrefix(file, "$std/"); ok {
		return filepath.Join(library, "std", rest), library != ""
	}
	if rest, ok := strings.CutPrefix(file, "$lib/"); ok {
		return filepath.Join(library, "lib", rest), library != ""
	}
	if strings.HasPrefix(file, "$") {
		return "", false
	}
	return filepath.Join(dir, file), library == ""
}

func run(dir string, paths []string) *round {
	r := &round{goOf: map[string]string{}, files: map[string]string{}, src: map[string][]byte{}}
	var mu sync.Mutex
	check.OnCall = func(c check.CallSite) {
		file := c.Call.Range.File
		if _, ok := pathOf(dir, file); !ok {
			return
		}
		mu.Lock()
		r.sites = append(r.sites, &site{CallSite: c, file: file, line: c.Call.Range.Start.Line})
		mu.Unlock()
	}
	check.OnPipe = func(module string, p *syntax.Pipe, text string, whole bool) {
		if _, ok := pathOf(dir, p.Range.File); !ok {
			return
		}
		s := &site{file: p.Range.File, line: p.Range.Start.Line, edits: []edit{{p.Range.Start.Offset, p.Range.End.Offset, text}}}
		s.Module, s.Name = module, "|>"
		if !whole {
			s.why = "a comment in between"
		}
		mu.Lock()
		r.pipes = append(r.pipes, s)
		mu.Unlock()
	}
	check.OnChecked = func(module string, m *core.Module) {
		if _, ok := pathOf(dir, m.File); !ok {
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
	opt := &driver.Options{Dir: dir, NoCache: true, Stdout: io.Discard, Stderr: io.Discard}
	if library != "" {
		sources = library
	}
	if sources != "" {
		opt.WithSources(os.DirFS(filepath.Join(sources, "std")), os.DirFS(filepath.Join(sources, "lib")))
	}
	var err error
	r.ds, err = driver.Check(context.Background(), opt, paths)
	fatal(err)
	return r
}

func fatal(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func main() {
	check.AllowTuples()
	check.AllowPipes = true
	dry := false
	args := os.Args[1:]
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "-n":
			dry = true
		case "-with":
			args = args[1:]
			sources = args[0]
		case "-library":
			args = args[1:]
			library = args[0]
		}
		args = args[1:]
	}
	dir, paths := args[0], args[1:]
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
	first.read(dir, first.pipes)
	before := first
	if !dry && len(first.pipes) > 0 {
		apply(dir, paths, before, first, first.pipes)
		first = run(dir, paths)
	}
	first.read(dir, first.sites)
	byFile := map[string][]*site{}
	for _, s := range first.sites {
		byFile[s.file] = append(byFile[s.file], s)
	}
	for file, ss := range byFile {
		var comments [][2]int
		m, _ := syntax.Parse(file, first.src[file])
		for _, c := range m.Comments {
			comments = append(comments, [2]int{c.Range.Start.Offset, c.Range.End.Offset})
		}
		choose(ss, comments)
	}
	report(first)
	if !dry {
		apply(dir, paths, before, first, first.sites)
	}
}

// read reads the files that sites are in.
func (r *round) read(dir string, ss []*site) {
	for _, s := range ss {
		if r.src[s.file] == nil {
			path, _ := pathOf(dir, s.file)
			b, err := os.ReadFile(path)
			fatal(err)
			r.src[s.file] = b
		}
	}
}

// apply writes the sites that have no reason to stay into the files of now, as
// far as the Go code stays that of before.
func apply(dir string, paths []string, before, now *round, sites []*site) {
	good, todo := map[string][]*site{}, map[string][][]*site{}
	for _, s := range sites {
		if s.why != "" {
			continue
		}
		if todo[s.file] == nil {
			todo[s.file] = [][]*site{nil}
		}
		todo[s.file][0] = append(todo[s.file][0], s)
	}
	moduleOf := map[string]string{}
	for m, f := range before.files {
		moduleOf[f] = m
	}
	write := func(f string, ss []*site) {
		path, _ := pathOf(dir, f)
		fatal(os.WriteFile(path, rewritten(f, now.src[f], ss), 0o644))
	}
	for n := 0; len(todo) > 0; n++ {
		for f, chunks := range todo {
			write(f, append(slices.Clone(good[f]), chunks[0]...))
		}
		r := run(dir, paths)
		said := map[string]string{}
		for _, d := range r.ds {
			if d.Severity == diag.Error && said[d.Span.File] == "" {
				said[d.Span.File] = d.Message
			}
		}
		fmt.Fprintf(os.Stderr, "round %d: %d files, %d with errors\n", n, len(todo), len(said))
		moved := false
		for f, chunks := range todo {
			chunk, rest, m := chunks[0], chunks[1:], moduleOf[f]
			if said[f] == "" && r.goOf[m] == "" && len(said) > 0 {
				continue // a module below has errors: this one is not known yet
			}
			moved = true
			switch {
			case said[f] == "" && r.goOf[m] == before.goOf[m]:
				good[f] = append(good[f], chunk...)
			case len(chunk) == 1:
				why := said[f]
				if why == "" {
					why = "other Go code" + firstDifference(before.goOf[m], r.goOf[m])
				}
				fmt.Printf("left %s:%d %s: %s\n", f, chunk[0].line, chunk[0].Name, why)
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
		if !moved {
			fmt.Println("errors in files that are not rewritten:", said)
			os.Exit(1)
		}
	}
	last, bad, n := run(dir, paths), 0, 0
	for m, text := range before.goOf {
		if last.goOf[m] != text {
			bad++
			fmt.Printf("DIFFERENT %s%s\n", m, firstDifference(text, last.goOf[m]))
		}
	}
	for _, ss := range good {
		n += len(ss)
	}
	fmt.Printf("rewrote %d places in %d files; %d modules compared, %d differ; errors: %v\n", n, len(good), len(before.goOf), bad, diag.HasErrors(last.ds))
	if bad > 0 {
		os.Exit(1)
	}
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
	if diag.HasErrors(ds) || len(m.Pipes) > 0 || !canonical(file, src) {
		return text // a layout of its own, as some tests have
	}
	// In the standard library an import is what gives a built-in type its functions.
	if !strings.HasPrefix(file, "$std/") {
		text = withoutUnused(src, text, m)
		m, _ = syntax.Parse(file, text)
	}
	var b bytes.Buffer
	if err := syntax.Format(&b, m); err != nil {
		return text
	}
	return b.Bytes()
}

// canonical reports whether a file has the layout of kelp fmt.
func canonical(file string, src []byte) bool {
	m, _ := syntax.Parse(file, src)
	var b bytes.Buffer
	return syntax.Format(&b, m) == nil && bytes.Equal(b.Bytes(), src)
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
