package driver

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"kelp/internal/check"
	"kelp/internal/diag"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// module is a node of the module graph.
type module struct {
	*source
	imports     []syntax.Import   // from syntax.ParseImports
	importDiags []diag.Diagnostic // diagnostics of syntax.ParseImports
	deps        []string          // direct Kelp dependencies, sorted, including the implicit Prelude
	goPaths     []string          // "import go" paths, sorted, unique
	// seesGo is set when checking the module may need what Go packages declare:
	// it imports one, or a module that it depends on may give it a Go value.
	// The standard library gives none but the unnamed types of Std.Go. It says when to load Go packages early and
	// which steps of a Nix build get them; the cache goes by what was asked
	// (cacheRecord.Go).
	seesGo bool
	// broken is set when the module cannot be checked: it imports a
	// missing module, is on an import cycle, or depends on such a module.
	broken bool
	root   bool // named on the command line
}

// graph is the module graph of one command.
type graph struct {
	mods  map[string]*module
	order []string // dependencies before dependents; ties by name
}

// graphSource provides what graph building needs; the session implements
// it with the project and the frontend, tests with fakes.
type graphSource interface {
	resolve(module string) (*source, bool, error)
	parseImports(s *source) ([]syntax.Import, []diag.Diagnostic)
}

// buildGraph reads the import headers of roots and, transitively, of every
// module they import. Files are scanned in parallel, one wave per level.
func buildGraph(gs graphSource, roots []*source, par int) (*graph, []diag.Diagnostic) {
	g := &graph{mods: map[string]*module{}}
	var ds []diag.Diagnostic
	var wave []*module
	for _, s := range roots {
		if m, ok := g.mods[s.module]; ok {
			m.root = true
			continue
		}
		m := &module{source: s, root: true}
		g.mods[s.module] = m
		wave = append(wave, m)
	}
	missing := map[string]bool{}
	for len(wave) > 0 {
		parallel(len(wave), par, func(i int) {
			m := wave[i]
			m.imports, m.importDiags = gs.parseImports(m.source)
		})
		var next []*module
		for _, m := range wave {
			deps := map[string]bool{}
			gos := map[string]bool{}
			for i := range m.imports {
				im := &m.imports[i]
				switch im.Kind {
				case syntax.ImportGo:
					gos[im.Path] = true
					continue
				case syntax.ImportJS:
					// Not a module dependency; the checker reports it as
					// unsupported in v0.
					continue
				}
				if known := g.mods[im.Path]; known != nil && !m.sees(known.source) {
					ds = append(ds, notSeen(m, im))
					m.broken = true
					continue
				}
				if _, ok := g.mods[im.Path]; ok || deps[im.Path] && !missing[im.Path] {
					deps[im.Path] = true
					continue
				}
				if missing[im.Path] {
					ds = append(ds, notFound(im))
					m.broken = true
					continue
				}
				s, found, err := gs.resolve(im.Path)
				switch {
				case err == nil && found && !m.sees(s):
					// Not missing: another module may see it.
					ds = append(ds, notSeen(m, im))
					m.broken = true
				case err != nil:
					ds = append(ds, diag.Errorf(CodeFileNotFound, im.PathSpan, "cannot read module %s: %v", im.Path, err))
					m.broken = true
					missing[im.Path] = true
				case !found:
					ds = append(ds, notFound(im))
					m.broken = true
					missing[im.Path] = true
				default:
					deps[im.Path] = true
					n := &module{source: s}
					g.mods[s.module] = n
					next = append(next, n)
				}
			}
			for _, implicit := range implicitDeps(m.module, len(gos) > 0) {
				deps[implicit] = true
				if g.mods[implicit] == nil && !missing[implicit] {
					s, found, err := gs.resolve(implicit)
					if err != nil || !found {
						missing[implicit] = true
						if implicit == types.PreludeModule {
							ds = append(ds, diag.Errorf(CodeModuleNotFound, diag.Span{File: m.file}, "the standard library has no module %s (the compiler is broken)", implicit))
						}
					} else {
						n := &module{source: s}
						g.mods[s.module] = n
						next = append(next, n)
					}
				}
				if missing[types.PreludeModule] {
					m.broken = true
				}
			}
			for d := range deps {
				if !missing[d] {
					m.deps = append(m.deps, d)
				}
			}
			for p := range gos {
				m.goPaths = append(m.goPaths, p)
			}
			slices.Sort(m.deps)
			slices.Sort(m.goPaths)
		}
		wave = next
	}
	ds = append(ds, g.findCycles()...)
	g.topoSort()
	return g, ds
}

// implicitDeps are the modules that a module sees without importing them: the
// prelude, and outside the standard library those with the functions of the
// built-in types, which a value has after a dot. Who imports a Go package gets
// values of the types of Std.Go.
func implicitDeps(module string, importsGo bool) []string {
	switch {
	case module == types.PreludeModule:
		return nil
	case isStdModule(module):
		return []string{types.PreludeModule}
	}
	deps := append([]string{types.PreludeModule}, check.TypeModules()...)
	if importsGo {
		deps = append(deps, types.GoModule)
	}
	return deps
}

// notSeen is the diagnostic for an import of a module that m may not see.
func notSeen(m *module, im *syntax.Import) diag.Diagnostic {
	if isInternalModule(im.Path) {
		return diag.Errorf(CodeModuleNotFound, im.PathSpan, "%s is only for the wrapper libraries themselves", im.Path).
			WithNote("a wrapper library shows what a program may use of it, with Kelp types")
	}
	if m.pkg != nil {
		return diag.Errorf(CodeModuleNotFound, im.PathSpan, "module %s not found: the package %s sees its own modules and those of other packages, not the project's", im.Path, m.pkg.name)
	}
	return notFound(im)
}

func notFound(im *syntax.Import) diag.Diagnostic {
	where := "the project"
	switch {
	case isStdModule(im.Path):
		where = "the standard library"
	case isLibModule(im.Path):
		where = "the wrapper libraries"
	}
	file := strings.ReplaceAll(im.Path, ".", "/") + ".kelp"
	d := diag.Errorf(CodeModuleNotFound, im.PathSpan, "module %s not found: there is no file %s in %s", im.Path, file, where)
	if hint := check.ModuleHint(im.Path); hint != "" {
		d = d.WithNote("%s", hint)
	}
	return d
}

func (g *graph) names() []string {
	ns := make([]string, 0, len(g.mods))
	for n := range g.mods {
		ns = append(ns, n)
	}
	slices.Sort(ns)
	return ns
}

// findCycles marks every module on an import cycle as broken and reports
// one diagnostic per strongly connected component, naming the cycle
// through its alphabetically first module.
func (g *graph) findCycles() []diag.Diagnostic {
	// Tarjan's algorithm, iterating in sorted order for determinism.
	index := map[string]int{}
	low := map[string]int{}
	onStack := map[string]bool{}
	var stack []string
	var sccs [][]string
	var visit func(v string)
	visit = func(v string) {
		index[v] = len(index)
		low[v] = index[v]
		stack = append(stack, v)
		onStack[v] = true
		for _, w := range g.mods[v].deps {
			if _, ok := index[w]; !ok {
				visit(w)
				low[v] = min(low[v], low[w])
			} else if onStack[w] {
				low[v] = min(low[v], index[w])
			}
		}
		if low[v] == index[v] {
			var scc []string
			for {
				w := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				onStack[w] = false
				scc = append(scc, w)
				if w == v {
					break
				}
			}
			if len(scc) > 1 || slices.Contains(g.mods[v].deps, v) {
				slices.Sort(scc)
				sccs = append(sccs, scc)
			}
		}
	}
	for _, n := range g.names() {
		if _, ok := index[n]; !ok {
			visit(n)
		}
	}
	slices.SortFunc(sccs, func(a, b []string) int { return cmp.Compare(a[0], b[0]) })
	var ds []diag.Diagnostic
	for _, scc := range sccs {
		for _, n := range scc {
			g.mods[n].broken = true
		}
		cycle := g.cyclePath(scc)
		d := diag.Errorf(CodeImportCycle, g.importSpan(cycle[0], cycle[1]), "import cycle: %s", strings.Join(cycle, " -> "))
		for i := 1; i+1 < len(cycle); i++ {
			d = d.WithRelated(g.importSpan(cycle[i], cycle[i+1]), "%s imports %s here", cycle[i], cycle[i+1])
		}
		ds = append(ds, d)
	}
	return ds
}

// cyclePath returns the shortest cycle through the first module of scc,
// as a list that starts and ends with that module.
func (g *graph) cyclePath(scc []string) []string {
	start := scc[0]
	in := map[string]bool{}
	for _, n := range scc {
		in[n] = true
	}
	prev := map[string]string{}
	queue := []string{start}
	seen := map[string]bool{}
	for len(queue) > 0 {
		v := queue[0]
		queue = queue[1:]
		for _, w := range g.mods[v].deps {
			if w == start {
				path := []string{start}
				for x := v; x != start; x = prev[x] {
					path = append(path, x)
				}
				path = append(path, start)
				slices.Reverse(path[1 : len(path)-1])
				return path
			}
			if in[w] && !seen[w] {
				seen[w] = true
				prev[w] = v
				queue = append(queue, w)
			}
		}
	}
	return []string{start, start}
}

// importSpan is the span of the import of to in from, or from's file.
func (g *graph) importSpan(from, to string) diag.Span {
	m := g.mods[from]
	for _, im := range m.imports {
		if (im.Kind == syntax.ImportModule || im.Kind == syntax.ImportAlias || im.Kind == syntax.ImportNames) && im.Path == to {
			return im.PathSpan
		}
	}
	return diag.Span{File: m.file}
}

// topoSort orders modules dependencies first and propagates broken and
// seesGo to dependents.
func (g *graph) topoSort() {
	state := map[string]int{} // 0 new, 1 visiting, 2 done
	var visit func(n string)
	visit = func(n string) {
		if state[n] != 0 {
			return
		}
		state[n] = 1
		m := g.mods[n]
		m.seesGo = len(m.goPaths) > 0
		for _, d := range m.deps {
			if state[d] == 1 { // a cycle, already reported
				continue
			}
			visit(d)
			if g.mods[d].broken {
				m.broken = true
			}
			m.seesGo = m.seesGo || g.mods[d].seesGo && !g.mods[d].std
		}
		state[n] = 2
		g.order = append(g.order, n)
	}
	for _, n := range g.names() {
		visit(n)
	}
}

// dependents returns, for every module, the modules that import it
// directly.
func (g *graph) dependents() map[string][]string {
	r := map[string][]string{}
	for _, n := range g.order {
		for _, d := range g.mods[n].deps {
			r[d] = append(r[d], n)
		}
	}
	return r
}

func (m *module) String() string { return fmt.Sprintf("%s (%s)", m.module, m.file) }
