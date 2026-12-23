package goimport

import (
	"fmt"
	"go/ast"
	"go/token"
	gotypes "go/types"
	"slices"
	"sort"
	"strings"

	"golang.org/x/tools/go/packages"
)

// Purity analysis (SPEC.md section 9, section 12 "Purity of Go functions";
// doc/decisions-goimport.md "Purity" explains the rules and why they are
// sound).
//
// Every function and method of every package in the import closure is
// summarized bottom-up (dependencies first, a fixpoint inside each
// package). A summary says whether the body has an effect that is
// observable outside the call, which parameters' memory it may write,
// which parameters and results may alias each other or memory of unknown
// origin, and which func-typed parameters it calls. Memory is modelled by
// a flow-insensitive union-find over the variables and allocations of one
// function (including its function literals): a class is "a value and
// everything reachable from it", so storing a pointer into memory merges
// the two classes. This over-approximates aliasing, which is the safe
// direction.
//
// Default deny: every Go construct that the walker does not recognise
// explicitly makes the function effectful.

// summary is the analysis result for one function.
type summary struct {
	// effect is the reason the function is effectful, "" if it is not.
	effect string
	// writes[i]: the function may write memory reachable from position i
	// (receiver first, then parameters).
	writes []bool
	// groups are the alias classes over positions (parameters, then
	// results at len(writes)+j) that contain more than one position or
	// unknown memory (position -1).
	groups [][]int
	// callsParam lists func-typed parameter positions the function calls.
	callsParam []int
	// kept[i]: the memory of position i may be written or kept by code the
	// analysis cannot see, or be memory of a package variable. Unlike the
	// rest of a summary, writes and kept are meaningful for a function with an
	// effect too.
	kept []bool
}

// readOnly reports whether a call leaves the memory of position i as it is,
// and keeps no way to change it later but through its results.
func (s *summary) readOnly(i int) bool { return !s.writes[i] && !s.kept[i] }

// untouched is readOnly without the exception for results.
func (s *summary) untouched(i int) bool {
	if !s.readOnly(i) {
		return false
	}
	for _, g := range s.groups {
		if len(g) > 0 && g[len(g)-1] >= len(s.writes) && slices.Contains(g, i) {
			return false
		}
	}
	return true
}

// resultsShared reports whether a result may be, or hold, memory that
// something besides the parameters copied for the call holds after it.
func (s *summary) resultsShared(copied func(pos int) bool) bool {
	for _, g := range s.groups {
		if g[len(g)-1] < len(s.writes) {
			continue
		}
		for _, pos := range g {
			if pos < 0 || pos < len(s.writes) && !copied(pos) {
				return true
			}
		}
	}
	return false
}

// opaqueSummary is that of a function the analysis cannot see into.
func opaqueSummary(effect string, n int) *summary {
	s := &summary{effect: effect, writes: make([]bool, n), kept: make([]bool, n)}
	for i := range n {
		s.writes[i], s.kept[i] = true, true
	}
	return s
}

func (s *summary) equal(t *summary) bool {
	if (s.effect == "") != (t.effect == "") || len(s.writes) != len(t.writes) || fmt.Sprint(s.groups) != fmt.Sprint(t.groups) || fmt.Sprint(s.callsParam) != fmt.Sprint(t.callsParam) {
		return false
	}
	for i := range s.writes {
		if s.writes[i] != t.writes[i] || s.kept[i] != t.kept[i] {
			return false
		}
	}
	return true
}

// analyzer holds the summaries of every function analysed so far, across
// packages (go/packages type-checks them in one universe, so a callee's
// *types.Func is the same object in every caller).
type analyzer struct {
	sums map[*gotypes.Func]*summary
	// mutable records, for every package-level variable seen, whether it
	// may change after initialization.
	mutable map[*gotypes.Var]bool
	// foundOut are the mutable ones that only their first value makes so (see
	// findOut).
	foundOut map[*gotypes.Var]bool
	// assigned holds the package variables that some package other than
	// their own writes, or takes the address of, in the whole program.
	assigned map[*gotypes.Var]bool
	// inits holds the initial value of package variables, and where it is.
	inits map[*gotypes.Var]initial
	list  *factList
	// base holds the summaries that the compiler carries of the standard
	// library, whose bodies are then not loaded; nil when all are.
	base *shippedStd
	// broken packages (type errors): every function in them is effectful.
	broken map[*gotypes.Package]string
	done   map[*packages.Package]bool
}

// initial is the initial value of a package variable.
type initial struct {
	value ast.Expr
	info  *gotypes.Info
}

func newAnalyzer(list *factList) *analyzer {
	return &analyzer{assigned: map[*gotypes.Var]bool{}, inits: map[*gotypes.Var]initial{}, sums: map[*gotypes.Func]*summary{}, mutable: map[*gotypes.Var]bool{}, foundOut: map[*gotypes.Var]bool{}, list: list, broken: map[*gotypes.Package]string{}, done: map[*packages.Package]bool{}}
}

// analyze summarizes every package reachable from roots, dependencies
// first. It reports false when the shipped summaries do not hold for this
// program, and has then done nothing.
func (a *analyzer) analyze(roots []*packages.Package) bool {
	packages.Visit(roots, nil, a.scan)
	if a.base != nil && a.overrules() {
		return false
	}
	packages.Visit(roots, nil, func(p *packages.Package) {
		if a.done[p] {
			return
		}
		a.done[p] = true
		a.pkg(p)
	})
	return true
}

func isPkgLevel(v *gotypes.Var) bool {
	return v.Pkg() != nil && v.Parent() == v.Pkg().Scope()
}

// maxIter bounds the per-package fixpoint; it is never reached in
// practice (the iteration is monotone and finite), and reaching it makes
// every function of the package effectful.
const maxIter = 64

func (a *analyzer) pkg(p *packages.Package) {
	if p.Types == nil || p.TypesInfo == nil {
		return
	}
	if a.base != nil && a.isShipped(p) {
		constant := a.base.summaries(p.PkgPath).constant
		scope := p.Types.Scope()
		for _, name := range scope.Names() {
			if v, ok := scope.Lookup(name).(*gotypes.Var); ok {
				a.mutable[v] = !constant[name]
			}
		}
		return
	}
	var hard []string
	for _, e := range p.TypeErrors {
		if !e.Soft {
			hard = append(hard, e.Msg)
		}
	}
	for _, e := range p.Errors {
		if e.Kind != packages.TypeError {
			hard = append(hard, e.Msg)
		}
	}
	if len(hard) > 0 {
		a.broken[p.Types] = "package " + p.PkgPath + " has errors: " + hard[0]
	}

	var funcs []*ast.FuncDecl
	var inits []ast.Node
	for _, f := range p.Syntax {
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil && d.Name.Name == "init" {
					inits = append(inits, d)
					continue
				}
				funcs = append(funcs, d)
			case *ast.GenDecl:
				if d.Tok == token.VAR {
					inits = append(inits, d)
				}
			}
		}
	}

	// Exported variables can be assigned by any importer; a listed
	// read-only variable is trusted not to be.
	scope := p.Types.Scope()
	for _, name := range scope.Names() {
		if v, ok := scope.Lookup(name).(*gotypes.Var); ok {
			a.mutable[v] = v.Exported() && !a.list.readOnly(v) && !a.neverAssigned(v)
		}
	}
	for _, fd := range funcs {
		obj, _ := p.TypesInfo.Defs[fd.Name].(*gotypes.Func)
		if obj != nil {
			a.sums[obj] = &summary{writes: make([]bool, positions(obj)), kept: make([]bool, positions(obj))}
		}
	}
	for iter := 0; ; iter++ {
		changed := false
		// Initializers and init functions run once before any Kelp code:
		// their writes are not effects, but a variable reachable from an
		// exported (mutable) one, or from a value of unknown origin, is
		// mutable too. They are re-analysed in every round because the
		// summaries of the package's functions they call grow.
		ic := newFctx(a, p, nil, true)
		for _, n := range inits {
			ic.initNode(n)
		}
		if ic.propagateInitMutability() {
			changed = true
		}
		for _, n := range inits {
			if a.findOut(p, n) {
				changed = true
			}
		}
		for _, fd := range funcs {
			obj, _ := p.TypesInfo.Defs[fd.Name].(*gotypes.Func)
			if obj == nil {
				continue
			}
			s, leaked := a.function(p, fd, obj)
			for _, v := range leaked {
				if !a.mutable[v] {
					a.mutable[v] = true
					changed = true
				}
			}
			if !s.equal(a.sums[obj]) {
				changed = true
			}
			a.sums[obj] = s
		}
		if !changed {
			return
		}
		if iter == maxIter {
			for _, fd := range funcs {
				if obj, _ := p.TypesInfo.Defs[fd.Name].(*gotypes.Func); obj != nil {
					a.sums[obj] = opaqueSummary("the purity analysis did not converge", positions(obj))
				}
			}
			return
		}
	}
}

// positions is the number of parameter positions (receiver included).
func positions(f *gotypes.Func) int {
	sig := f.Type().(*gotypes.Signature)
	n := sig.Params().Len()
	if sig.Recv() != nil {
		n++
	}
	return n
}

// function summarizes one declaration; it also returns the package
// variables whose memory the function writes or lets escape.
func (a *analyzer) function(p *packages.Package, fd *ast.FuncDecl, obj *gotypes.Func) (*summary, []*gotypes.Var) {
	n := positions(obj)
	if e := a.list.function(obj); e != nil {
		return a.listedSummary(obj), nil
	}
	if why, ok := a.broken[p.Types]; ok {
		return a.declared(obj, opaqueSummary(why, n)), nil
	}
	if fd.Body == nil {
		return a.declared(obj, opaqueSummary("has no Go body (assembly or linkname)", n)), nil
	}
	c := newFctx(a, p, obj, false)
	c.collectDefs(fd.Body)
	c.declare(fd)
	c.stmt(fd.Body)
	s, leaked := c.finish()
	return a.declared(obj, s), leaked
}

// declared applies the read-only facts of a function to its summary.
func (a *analyzer) declared(f *gotypes.Func, s *summary) *summary {
	first := 0
	if f.Type().(*gotypes.Signature).Recv() != nil {
		first = 1
	}
	if e := a.list.of(f); e != nil && first == 1 && e.has(factReadOnly, -1) {
		s.writes[0], s.kept[0] = false, false
	}
	for _, i := range a.list.readOnlyParams(f) {
		s.writes[first+i], s.kept[first+i] = false, false
	}
	return s
}

// listedSummary is the summary of a listed function: no effect except
// writing through its own pointer-like parameters, which may alias each
// other and its results.
func (a *analyzer) listedSummary(f *gotypes.Func) *summary {
	sig := f.Type().(*gotypes.Signature)
	s := &summary{writes: make([]bool, positions(f)), kept: make([]bool, positions(f))}
	var group []int
	pos := 0
	add := func(t gotypes.Type, param bool) {
		if !a.list.immutable(t) {
			if param {
				s.writes[pos] = true
			}
			group = append(group, pos)
		}
		pos++
	}
	if sig.Recv() != nil {
		add(sig.Recv().Type(), true)
	}
	for i := 0; i < sig.Params().Len(); i++ {
		add(sig.Params().At(i).Type(), true)
	}
	for i := 0; i < sig.Results().Len(); i++ {
		add(sig.Results().At(i).Type(), false)
	}
	if len(group) > 1 {
		s.groups = [][]int{group}
	}
	return a.declared(f, s)
}

// immutable reports whether values of t are immutable: copying one gives
// an independent value that nothing else can change. Basic types (except
// unsafe.Pointer), arrays and structs of immutable types, and types that the
// facts call read-only, with pointers to them; not other pointers, slices,
// maps, channels, funcs, interfaces or type parameters.
func (l *factList) immutable(t gotypes.Type) bool {
	return l.immutableSeen(t, map[gotypes.Type]bool{})
}

func (l *factList) immutableSeen(t gotypes.Type, seen map[gotypes.Type]bool) bool {
	if seen[t] {
		return true
	}
	seen[t] = true
	if l.readOnlyType(t) {
		return true
	}
	if n, ok := gotypes.Unalias(t).(*gotypes.Named); ok && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == "unique" && n.Obj().Name() == "Handle" && n.TypeArgs().Len() > 0 {
		// A pointer inside, to a copy that nobody can reach to write it.
		return l.immutableSeen(n.TypeArgs().At(0), seen)
	}
	switch u := gotypes.Unalias(t).Underlying().(type) {
	case *gotypes.Basic:
		return u.Kind() != gotypes.UnsafePointer && u.Kind() != gotypes.UntypedNil && u.Kind() != gotypes.Invalid
	case *gotypes.Pointer:
		return l.readOnlyType(u.Elem())
	case *gotypes.Array:
		return l.immutableSeen(u.Elem(), seen)
	case *gotypes.Struct:
		for i := 0; i < u.NumFields(); i++ {
			if !l.immutableSeen(u.Field(i).Type(), seen) {
				return false
			}
		}
		return true
	}
	return false
}

// ---------------------------------------------------------------------------
// Function context: the union-find over memory classes.

type node struct {
	parent int
	// attributes, valid on the root
	params  []int          // parameter or result positions in the class
	globals []*gotypes.Var // package variables in the class
	unknown bool           // memory of unknown origin
	closure bool           // holds a function literal value
	written bool           // memory of the class is written
	loaded  bool           // memory of the class is read through a pointer
	sites   []string       // descriptions of writes, for reasons
	funcVal *gotypes.Func  // a static function value (for local calls)
	opaque  bool           // a function value of unknown body (method value, static func)
}

type fctx struct {
	a    *analyzer
	p    *packages.Package
	info *gotypes.Info
	fn   *gotypes.Func // nil for the initializer pseudo-function
	init bool

	nodes   []node
	vars    map[*gotypes.Var]int
	unknown int
	nparams int
	results []int // result nodes (by position), -1 when immutable

	effect     string
	callsParam map[int]bool
	paramPos   map[*gotypes.Var]int
	// litDepth > 0 while inside a function literal: returns go to
	// unknown callers.
	litDepth int
	// localCalls are calls through local func variables, checked at the
	// end: the variable's class must hold only function literals.
	localCalls []int
	globalUse  []*gotypes.Var
	// blind is set when part of the body was not analysed, so that even its
	// writes are not all known.
	blind bool
	// defs holds every value assigned to a local variable; a variable whose
	// values are not all known by their expression has a nil entry.
	defs   map[*gotypes.Var][]ast.Expr
	direct map[*gotypes.Var]bool // package variables assigned directly
}

func newFctx(a *analyzer, p *packages.Package, fn *gotypes.Func, init bool) *fctx {
	c := &fctx{a: a, p: p, info: p.TypesInfo, fn: fn, init: init, vars: map[*gotypes.Var]int{}, callsParam: map[int]bool{}, paramPos: map[*gotypes.Var]int{}, direct: map[*gotypes.Var]bool{}}
	c.unknown = c.newNode()
	c.nodes[c.unknown].unknown = true
	return c
}

func (c *fctx) fail(format string, args ...any) {
	if c.effect == "" {
		c.effect = fmt.Sprintf(format, args...)
	}
}

// unanalysed is fail for a construct whose parts were not looked at.
func (c *fctx) unanalysed(format string, args ...any) {
	c.blind = true
	c.fail("unanalysed "+format, args...)
}

func (c *fctx) newNode() int {
	c.nodes = append(c.nodes, node{parent: len(c.nodes)})
	return len(c.nodes) - 1
}

func (c *fctx) find(n int) int {
	for c.nodes[n].parent != n {
		c.nodes[n].parent = c.nodes[c.nodes[n].parent].parent
		n = c.nodes[n].parent
	}
	return n
}

// union merges two classes (-1 means "no memory": immutable value).
func (c *fctx) union(x, y int) int {
	if x < 0 {
		return y
	}
	if y < 0 {
		return x
	}
	x, y = c.find(x), c.find(y)
	if x == y {
		return x
	}
	if y < x {
		x, y = y, x
	}
	a, b := &c.nodes[x], &c.nodes[y]
	b.parent = x
	a.params = append(a.params, b.params...)
	a.globals = append(a.globals, b.globals...)
	a.unknown = a.unknown || b.unknown
	a.closure = a.closure || b.closure
	a.written = a.written || b.written
	a.loaded = a.loaded || b.loaded
	a.sites = append(a.sites, b.sites...)
	a.opaque = a.opaque || b.opaque || (a.funcVal != nil && b.funcVal != nil && a.funcVal != b.funcVal)
	if a.funcVal == nil {
		a.funcVal = b.funcVal
	}
	return x
}

func (c *fctx) write(n int, site string) {
	if n < 0 {
		return
	}
	r := c.find(n)
	c.nodes[r].written = true
	c.nodes[r].sites = append(c.nodes[r].sites, site)
}

func (c *fctx) load(n int) {
	if n >= 0 {
		c.nodes[c.find(n)].loaded = true
	}
}

func (c *fctx) fresh() int { return c.newNode() }

// varNode returns the class of a variable, creating it.
func (c *fctx) varNode(v *gotypes.Var) int {
	if n, ok := c.vars[v]; ok {
		return n
	}
	n := c.newNode()
	c.vars[v] = n
	// Of an error such as io.EOF only the variable can change, not what it
	// holds: ident notes its use, and assign its assignment.
	if isPkgLevel(v) && !c.a.sentinel(v) {
		c.nodes[n].globals = []*gotypes.Var{v}
	}
	return n
}

// declare creates the parameter and result classes.
func (c *fctx) declare(fd *ast.FuncDecl) {
	sig := c.fn.Type().(*gotypes.Signature)
	pos := 0
	param := func(v *gotypes.Var) {
		c.paramPos[v] = pos
		// A pointer counts although a fact says that nobody writes through it:
		// a write here would contradict the fact.
		if !c.a.list.immutable(v.Type()) || isPointer(v.Type()) {
			n := c.varNode(v)
			c.nodes[n].params = append(c.nodes[n].params, pos)
		}
		pos++
	}
	if sig.Recv() != nil {
		param(sig.Recv())
	}
	for i := 0; i < sig.Params().Len(); i++ {
		param(sig.Params().At(i))
	}
	c.nparams = pos
	for i := 0; i < sig.Results().Len(); i++ {
		v := sig.Results().At(i)
		n := -1
		if !c.a.list.immutable(v.Type()) {
			n = c.varNode(v) // named results are the result classes
			c.nodes[n].params = append(c.nodes[n].params, pos)
		}
		c.results = append(c.results, n)
		pos++
	}
}

// pointerLike reports whether a value of the expression's type can refer
// to memory.
func (c *fctx) pointerLike(e ast.Expr) bool {
	t := c.info.TypeOf(e)
	if t == nil {
		return true
	}
	return !c.a.list.immutable(t)
}

// ---------------------------------------------------------------------------
// Statements

func (c *fctx) stmts(list []ast.Stmt) {
	for _, s := range list {
		c.stmt(s)
	}
}

func (c *fctx) stmt(s ast.Stmt) {
	switch s := s.(type) {
	case nil:
	case *ast.BlockStmt:
		if s != nil {
			c.stmts(s.List)
		}
	case *ast.ExprStmt:
		c.expr(s.X)
	case *ast.AssignStmt:
		c.assignStmt(s)
	case *ast.IncDecStmt:
		c.assign(s.X, -1)
	case *ast.DeclStmt:
		if g, ok := s.Decl.(*ast.GenDecl); ok && g.Tok == token.VAR {
			c.varSpecs(g)
		}
	case *ast.ReturnStmt:
		c.returnStmt(s)
	case *ast.IfStmt:
		c.stmt(s.Init)
		c.expr(s.Cond)
		c.stmt(s.Body)
		c.stmt(s.Else)
	case *ast.ForStmt:
		c.stmt(s.Init)
		if s.Cond != nil {
			c.expr(s.Cond)
		}
		c.stmt(s.Post)
		c.stmt(s.Body)
	case *ast.RangeStmt:
		c.rangeStmt(s)
	case *ast.SwitchStmt:
		c.stmt(s.Init)
		if s.Tag != nil {
			c.expr(s.Tag)
		}
		for _, cl := range s.Body.List {
			cc := cl.(*ast.CaseClause)
			for _, e := range cc.List {
				c.expr(e)
			}
			c.stmts(cc.Body)
		}
	case *ast.TypeSwitchStmt:
		c.stmt(s.Init)
		var x int
		switch a := s.Assign.(type) {
		case *ast.ExprStmt:
			x = c.expr(a.X.(*ast.TypeAssertExpr).X)
		case *ast.AssignStmt:
			x = c.expr(a.Rhs[0].(*ast.TypeAssertExpr).X)
		default:
			c.unanalysed("type switch")
		}
		for _, cl := range s.Body.List {
			cc := cl.(*ast.CaseClause)
			if v, ok := c.info.Implicits[cc].(*gotypes.Var); ok {
				c.union(c.varNode(v), x)
			}
			c.stmts(cc.Body)
		}
	case *ast.LabeledStmt:
		c.stmt(s.Stmt)
	case *ast.BranchStmt, *ast.EmptyStmt:
	case *ast.DeferStmt:
		c.call(s.Call)
	case *ast.GoStmt:
		c.call(s.Call)
		c.fail("starts a goroutine")
	case *ast.SendStmt:
		c.expr(s.Chan)
		c.union(c.expr(s.Value), c.unknown)
		c.fail("sends on a channel")
	case *ast.SelectStmt:
		c.fail("selects on channels")
		for _, cl := range s.Body.List {
			cc := cl.(*ast.CommClause)
			c.stmt(cc.Comm)
			c.stmts(cc.Body)
		}
	default:
		c.unanalysed("statement %T", s)
	}
}

func (c *fctx) varSpecs(g *ast.GenDecl) {
	for _, sp := range g.Specs {
		vs, ok := sp.(*ast.ValueSpec)
		if !ok {
			continue
		}
		c.multiAssign(identExprs(vs.Names), vs.Values)
	}
}

func identExprs(ids []*ast.Ident) []ast.Expr {
	es := make([]ast.Expr, len(ids))
	for i, id := range ids {
		es[i] = id
	}
	return es
}

func (c *fctx) assignStmt(s *ast.AssignStmt) {
	if s.Tok != token.ASSIGN && s.Tok != token.DEFINE {
		// x op= y
		c.assign(s.Lhs[0], c.expr(s.Rhs[0]))
		return
	}
	c.multiAssign(s.Lhs, s.Rhs)
}

func (c *fctx) multiAssign(lhs, rhs []ast.Expr) {
	switch {
	case len(rhs) == 0:
		for _, l := range lhs {
			c.assign(l, -1)
		}
	case len(lhs) == len(rhs):
		vals := make([]int, len(rhs))
		for i, r := range rhs {
			vals[i] = c.expr(r)
		}
		for i, l := range lhs {
			c.assign(l, vals[i])
		}
	case len(rhs) == 1:
		var vals []int
		if call, ok := unparen(rhs[0]).(*ast.CallExpr); ok {
			vals = c.call(call)
		} else {
			v := c.expr(rhs[0]) // comma-ok forms
			vals = []int{v, -1}
		}
		for i, l := range lhs {
			v := -1
			if i < len(vals) {
				v = vals[i]
			}
			c.assign(l, v)
		}
	default:
		c.unanalysed("assignment")
	}
}

func unparen(e ast.Expr) ast.Expr {
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			return e
		}
		e = p.X
	}
}

// assign stores the value of class v into the location lhs.
func (c *fctx) assign(lhs ast.Expr, v int) {
	switch l := unparen(lhs).(type) {
	case *ast.Ident:
		if l.Name == "_" {
			return
		}
		obj := c.info.ObjectOf(l)
		lv, ok := obj.(*gotypes.Var)
		if !ok {
			c.unanalysed("assignment to %s", l.Name)
			return
		}
		n := c.varNode(lv)
		if isPkgLevel(lv) {
			c.direct[lv] = true
			c.write(n, "writes package variable "+qualified(lv))
		}
		c.union(n, v)
	case *ast.SelectorExpr:
		sel := c.info.Selections[l]
		if sel == nil {
			// package-qualified variable
			c.assign(l.Sel, v)
			return
		}
		if sel.Indirect() || isPointer(c.info.TypeOf(l.X)) {
			b := c.expr1(l.X)
			c.write(b, "writes memory through "+exprString(l.X))
			c.union(b, v)
			return
		}
		c.assignStorage(l.X, v)
	case *ast.IndexExpr:
		t := c.info.TypeOf(l.X)
		c.expr(l.Index)
		if t != nil {
			if _, ok := t.Underlying().(*gotypes.Array); ok {
				c.assignStorage(l.X, v)
				return
			}
		}
		b := c.expr1(l.X)
		c.write(b, "writes memory through "+exprString(l.X))
		c.union(b, v)
	case *ast.StarExpr:
		b := c.expr1(l.X)
		c.write(b, "writes memory through "+exprString(l.X))
		c.union(b, v)
	default:
		c.unanalysed("assignment target %T", lhs)
	}
}

// assignStorage writes into the storage of a value-typed location (a
// struct or array variable or field): the same as assigning the location.
func (c *fctx) assignStorage(x ast.Expr, v int) {
	switch unparen(x).(type) {
	case *ast.Ident, *ast.SelectorExpr, *ast.IndexExpr, *ast.StarExpr:
		c.assign(x, v)
	default:
		// a composite literal or call result: a temporary
		c.union(c.expr(x), v)
	}
}

func isPointer(t gotypes.Type) bool {
	if t == nil {
		return false
	}
	_, ok := t.Underlying().(*gotypes.Pointer)
	return ok
}

func (c *fctx) returnStmt(s *ast.ReturnStmt) {
	if c.litDepth > 0 {
		for _, r := range s.Results {
			c.union(c.expr(r), c.unknown)
		}
		return
	}
	if len(s.Results) == 1 && len(c.results) > 1 {
		vals := c.call(unparen(s.Results[0]).(*ast.CallExpr))
		for i, n := range c.results {
			if i < len(vals) {
				c.union(n, vals[i])
			}
		}
		return
	}
	for i, r := range s.Results {
		v := c.expr(r)
		if i < len(c.results) {
			c.union(c.results[i], v)
		}
	}
}

func (c *fctx) rangeStmt(s *ast.RangeStmt) {
	t := c.info.TypeOf(s.X)
	x := c.expr(s.X)
	key, elem := -1, -1
	if t != nil {
		switch u := t.Underlying().(type) {
		case *gotypes.Map:
			c.fail("ranges over a map (iteration order is unspecified)")
			c.load(x)
			key, elem = x, x
		case *gotypes.Chan:
			c.fail("receives from a channel")
			key = c.unknown
		case *gotypes.Signature:
			c.callFuncValue(s.X, nil)
			key, elem = c.unknown, c.unknown
		case *gotypes.Slice:
			c.load(x)
			elem = x
		case *gotypes.Pointer:
			c.load(x)
			elem = x
		case *gotypes.Array:
			elem = x
		case *gotypes.Basic:
		case *gotypes.Interface:
			// a type parameter: string, slice, array or map are possible
			if coreSlice(t) == nil {
				c.fail("ranges over a value of type parameter type (it could be a map)")
			}
			c.load(x)
			key, elem = x, x
		default:
			c.fail("ranges over %s", u)
		}
	}
	if s.Key != nil {
		c.assign(s.Key, key)
	}
	if s.Value != nil {
		c.assign(s.Value, elem)
	}
	c.stmt(s.Body)
}

// ---------------------------------------------------------------------------
// Expressions: expr returns the class of the value, or -1.

func (c *fctx) expr(e ast.Expr) int {
	n := c.expr1(e)
	if n >= 0 && !c.pointerLike(e) {
		return -1
	}
	return n
}

func (c *fctx) expr1(e ast.Expr) int {
	switch e := e.(type) {
	case *ast.Ident:
		return c.ident(e)
	case *ast.BasicLit:
		return -1
	case *ast.ParenExpr:
		return c.expr1(e.X)
	case *ast.CompositeLit:
		n := c.fresh()
		for _, el := range e.Elts {
			if kv, ok := el.(*ast.KeyValueExpr); ok {
				if _, isStruct := c.underlying(e).(*gotypes.Struct); !isStruct {
					c.union(n, c.expr(kv.Key))
				}
				c.union(n, c.expr(kv.Value))
				continue
			}
			c.union(n, c.expr(el))
		}
		return n
	case *ast.FuncLit:
		c.litDepth++
		sig, _ := c.info.TypeOf(e).(*gotypes.Signature)
		if sig != nil {
			for i := 0; i < sig.Params().Len(); i++ {
				if v := sig.Params().At(i); !c.a.list.immutable(v.Type()) {
					c.union(c.varNode(v), c.unknown)
				}
			}
		}
		c.stmt(e.Body)
		c.litDepth--
		n := c.fresh()
		c.nodes[n].closure = true
		return n
	case *ast.SelectorExpr:
		return c.selector(e)
	case *ast.IndexExpr:
		if c.isFuncInstance(e) {
			return c.staticFuncValue(e)
		}
		c.expr(e.Index)
		x := c.expr(e.X)
		switch u := c.underlyingOf(e.X).(type) {
		case *gotypes.Map, *gotypes.Slice, *gotypes.Pointer, *gotypes.Interface:
			// (an interface here is a type parameter's constraint: the
			// value may be a slice)
			c.load(x)
		case *gotypes.Array, *gotypes.Basic:
		case nil:
			c.unanalysed("index expression without a type")
		default:
			_ = u
			c.unanalysed("index expression")
		}
		return x
	case *ast.IndexListExpr:
		return c.staticFuncValue(e)
	case *ast.SliceExpr:
		// Slicing an array refers to its storage, even when the array
		// itself is an immutable value.
		x := c.expr1(e.X)
		for _, i := range []ast.Expr{e.Low, e.High, e.Max} {
			if i != nil {
				c.expr(i)
			}
		}
		if _, ok := c.underlyingOf(e.X).(*gotypes.Basic); ok {
			return -1
		}
		return x
	case *ast.StarExpr:
		x := c.expr(e.X)
		c.load(x)
		return x
	case *ast.UnaryExpr:
		switch e.Op {
		case token.AND:
			if cl, ok := unparen(e.X).(*ast.CompositeLit); ok {
				return c.expr1(cl)
			}
			return c.addr(e.X)
		case token.ARROW:
			c.expr(e.X)
			c.fail("receives from a channel")
			return c.unknown
		}
		c.expr(e.X)
		return -1
	case *ast.BinaryExpr:
		c.expr(e.X)
		c.expr(e.Y)
		return -1
	case *ast.TypeAssertExpr:
		return c.expr(e.X)
	case *ast.CallExpr:
		vals := c.call(e)
		if len(vals) == 0 {
			return -1
		}
		r := vals[0]
		for _, v := range vals[1:] {
			r = c.union(r, v)
		}
		return r
	case *ast.ArrayType, *ast.MapType, *ast.ChanType, *ast.FuncType, *ast.StructType, *ast.InterfaceType, *ast.Ellipsis:
		return -1
	case *ast.KeyValueExpr:
		c.unanalysed("key-value expression")
		return c.unknown
	}
	c.unanalysed("expression %T", e)
	return c.unknown
}

func (c *fctx) underlying(e ast.Expr) gotypes.Type { return c.underlyingOf(e) }

func (c *fctx) underlyingOf(e ast.Expr) gotypes.Type {
	t := c.info.TypeOf(e)
	if t == nil {
		return nil
	}
	return t.Underlying()
}

// addr is &x: the class of x's storage.
func (c *fctx) addr(x ast.Expr) int {
	switch x := unparen(x).(type) {
	case *ast.Ident:
		return c.ident(x)
	case *ast.SelectorExpr:
		sel := c.info.Selections[x]
		if sel == nil {
			return c.ident(x.Sel)
		}
		b := c.expr1(x.X)
		if sel.Indirect() {
			c.load(b)
		}
		return b
	case *ast.IndexExpr:
		b := c.expr1(x.X)
		c.expr(x.Index)
		return b
	case *ast.StarExpr:
		return c.expr1(x.X)
	}
	return c.expr1(x)
}

func qualified(v *gotypes.Var) string {
	if v.Pkg() == nil {
		return v.Name()
	}
	return v.Pkg().Path() + "." + v.Name()
}

func (c *fctx) ident(id *ast.Ident) int {
	if id.Name == "_" {
		return -1
	}
	switch obj := c.info.ObjectOf(id).(type) {
	case *gotypes.Var:
		if isPkgLevel(obj) {
			c.globalUse = append(c.globalUse, obj)
		}
		return c.varNode(obj)
	case *gotypes.Func:
		return c.staticFuncNode(obj)
	case *gotypes.Const, *gotypes.TypeName, *gotypes.Nil, *gotypes.PkgName, *gotypes.Builtin:
		return -1
	case nil:
		c.unanalysed("unresolved identifier %s", id.Name)
		return c.unknown
	}
	c.unanalysed("identifier %s", id.Name)
	return c.unknown
}

func (c *fctx) staticFuncNode(f *gotypes.Func) int {
	n := c.fresh()
	c.nodes[n].funcVal = f.Origin()
	return n
}

func (c *fctx) isFuncInstance(e ast.Expr) bool {
	var x ast.Expr
	switch e := e.(type) {
	case *ast.IndexExpr:
		x = e.X
	case *ast.IndexListExpr:
		x = e.X
	default:
		return false
	}
	return c.staticFunc(x) != nil
}

func (c *fctx) staticFuncValue(e ast.Expr) int {
	if f := c.staticFunc(e); f != nil {
		return c.staticFuncNode(f)
	}
	c.unanalysed("generic instantiation")
	return c.unknown
}

// staticFunc returns the function an expression statically denotes (a
// function name, a package-qualified name, a generic instantiation or a
// method expression T.M on a concrete type), or nil.
func (c *fctx) staticFunc(e ast.Expr) *gotypes.Func {
	switch e := unparen(e).(type) {
	case *ast.Ident:
		f, _ := c.info.ObjectOf(e).(*gotypes.Func)
		if f != nil {
			return f.Origin()
		}
	case *ast.SelectorExpr:
		if sel := c.info.Selections[e]; sel != nil {
			if sel.Kind() == gotypes.MethodExpr && !gotypes.IsInterface(sel.Recv()) {
				if f, ok := sel.Obj().(*gotypes.Func); ok && !isInterfaceMethod(f) {
					return f.Origin()
				}
			}
			return nil
		}
		f, _ := c.info.ObjectOf(e.Sel).(*gotypes.Func)
		if f != nil {
			return f.Origin()
		}
	case *ast.IndexExpr:
		return c.staticFunc(e.X)
	case *ast.IndexListExpr:
		return c.staticFunc(e.X)
	}
	return nil
}

func isInterfaceMethod(f *gotypes.Func) bool {
	sig := f.Type().(*gotypes.Signature)
	return sig.Recv() != nil && gotypes.IsInterface(sig.Recv().Type())
}

func (c *fctx) selector(e *ast.SelectorExpr) int {
	sel := c.info.Selections[e]
	if sel == nil {
		return c.ident(e.Sel) // package-qualified
	}
	switch sel.Kind() {
	case gotypes.FieldVal:
		x := c.expr1(e.X)
		if sel.Indirect() {
			c.load(x)
		}
		return x
	case gotypes.MethodVal:
		// A bound method value: calling it later is a call of an unknown
		// function value.
		x := c.expr1(e.X)
		n := c.fresh()
		c.nodes[n].opaque = true
		return c.union(n, x)
	case gotypes.MethodExpr:
		return c.staticFuncValue(e)
	}
	c.unanalysed("selector")
	return c.unknown
}

// ---------------------------------------------------------------------------
// Calls: call returns one class per result.

func (c *fctx) call(e *ast.CallExpr) []int {
	fun := unparen(e.Fun)
	// Conversions.
	if tv, ok := c.info.Types[fun]; ok && tv.IsType() {
		if len(e.Args) != 1 {
			c.unanalysed("conversion")
			return []int{c.unknown}
		}
		from := c.info.TypeOf(e.Args[0])
		if isUnsafePointer(tv.Type) || isUnsafePointer(from) {
			c.fail("uses unsafe.Pointer")
			if !c.sameMemory(tv.Type) || !c.sameMemory(from) {
				c.blind = true // an address became a number, or the reverse
			}
		}
		x := c.expr(e.Args[0])
		if _, toSlice := tv.Type.Underlying().(*gotypes.Slice); toSlice {
			if b, ok := from.Underlying().(*gotypes.Basic); ok && b.Info()&gotypes.IsString != 0 {
				return []int{c.fresh()} // []byte(s), []rune(s) copy
			}
		}
		return []int{x}
	}
	// Builtins, including package unsafe's.
	if b := c.builtin(fun); b != nil {
		return c.builtinCall(b, e)
	}
	// Static calls of functions and concrete methods.
	if sel, ok := fun.(*ast.SelectorExpr); ok {
		if s := c.info.Selections[sel]; s != nil && s.Kind() == gotypes.MethodVal {
			f := s.Obj().(*gotypes.Func)
			if gotypes.IsInterface(s.Recv()) || isInterfaceMethod(f) {
				if ms := c.concreteMethods(sel); ms != nil {
					return c.eachStatic(ms, c.expr(sel.X), true, e)
				}
				if ro := c.a.list.readOnlyParams(f); len(ro) > 0 {
					for i, a := range e.Args {
						if n := c.expr(a); !slices.Contains(ro, i) {
							c.union(n, c.unknown)
						}
					}
				} else {
					c.evalArgs(e)
				}
				c.expr(sel.X)
				c.fail("calls interface method %s (dynamic dispatch)", f.FullName())
				return c.unknownResults(e)
			}
			recv := c.expr1(sel.X)
			if s.Indirect() {
				c.load(recv)
			}
			return c.staticCall(f.Origin(), recv, true, e)
		}
	}
	if f := c.staticFunc(fun); f != nil {
		if isInterfaceMethod(f) {
			c.evalArgs(e)
			c.fail("calls interface method %s (dynamic dispatch)", f.FullName())
			return c.unknownResults(e)
		}
		return c.staticCall(f, -1, false, e)
	}
	// A function literal called directly.
	if lit, ok := fun.(*ast.FuncLit); ok {
		c.expr(lit)
		for _, a := range e.Args {
			c.union(c.expr(a), c.unknown)
		}
		return c.unknownResults(e)
	}
	// A function value.
	return c.callFuncValue(fun, e)
}

// sameMemory reports whether a conversion between unsafe.Pointer and t is
// followed: t is itself a pointer.
func (c *fctx) sameMemory(t gotypes.Type) bool { return isUnsafePointer(t) || isPointer(t) }

func isUnsafePointer(t gotypes.Type) bool {
	if t == nil {
		return false
	}
	b, ok := t.Underlying().(*gotypes.Basic)
	return ok && b.Kind() == gotypes.UnsafePointer
}

func (c *fctx) evalArgs(e *ast.CallExpr) {
	for _, a := range e.Args {
		c.union(c.expr(a), c.unknown)
	}
}

// unknownResults are the results of a call whose callee is not known.
func (c *fctx) unknownResults(e *ast.CallExpr) []int {
	t := c.info.TypeOf(e)
	n := 1
	if tup, ok := t.(*gotypes.Tuple); ok {
		n = tup.Len()
	}
	out := make([]int, n)
	for i := range out {
		out[i] = c.unknown
	}
	return out
}

// callFuncValue handles a call through a func-typed expression (e may be
// nil for range-over-func).
func (c *fctx) callFuncValue(fun ast.Expr, e *ast.CallExpr) []int {
	if id, ok := unparen(fun).(*ast.Ident); ok {
		if v, ok := c.info.ObjectOf(id).(*gotypes.Var); ok && !isPkgLevel(v) {
			if pos, ok := c.paramPos[v]; ok && c.litDepth == 0 {
				// Calls one of the function's own parameters: callers
				// decide what is passed.
				c.callsParam[pos] = true
			} else {
				if fs := c.staticFuncs(fun); fs != nil {
					return c.eachStatic(fs, -1, false, callOf(fun, e))
				}
				c.localCalls = append(c.localCalls, c.varNode(v))
			}
			if e != nil {
				for _, a := range e.Args {
					c.union(c.expr(a), c.unknown)
				}
				return c.unknownResults(e)
			}
			return nil
		}
	}
	if fs := c.staticFuncs(fun); fs != nil && e != nil {
		return c.eachStatic(fs, -1, false, e)
	}
	c.expr(fun)
	c.fail("calls a function value %s", exprString(fun))
	if e != nil {
		c.evalArgs(e)
		return c.unknownResults(e)
	}
	return nil
}

func (c *fctx) builtin(fun ast.Expr) *gotypes.Builtin {
	switch f := fun.(type) {
	case *ast.Ident:
		b, _ := c.info.ObjectOf(f).(*gotypes.Builtin)
		return b
	case *ast.SelectorExpr:
		if c.info.Selections[f] == nil {
			b, _ := c.info.ObjectOf(f.Sel).(*gotypes.Builtin)
			return b
		}
	}
	return nil
}

func (c *fctx) builtinCall(b *gotypes.Builtin, e *ast.CallExpr) []int {
	args := make([]int, len(e.Args))
	argsDone := false
	evalAll := func() {
		if argsDone {
			return
		}
		argsDone = true
		for i, a := range e.Args {
			if tv, ok := c.info.Types[a]; ok && tv.IsType() {
				args[i] = -1
				continue
			}
			args[i] = c.expr(a)
		}
	}
	switch b.Name() {
	case "len", "cap", "complex", "real", "imag", "min", "max", "Sizeof", "Alignof", "Offsetof":
		evalAll()
		return []int{-1}
	case "new":
		return []int{c.fresh()}
	case "make":
		evalAll()
		if _, ok := c.underlyingOf(e.Args[0]).(*gotypes.Chan); ok {
			c.fail("makes a channel")
		}
		return []int{c.fresh()}
	case "append":
		evalAll()
		s := args[0]
		if s < 0 {
			s = c.fresh()
		}
		c.write(s, "appends to "+exprString(e.Args[0]))
		for _, a := range args[1:] {
			c.union(s, a)
		}
		return []int{s}
	case "copy":
		evalAll()
		c.write(args[0], "copies into "+exprString(e.Args[0]))
		if len(args) > 1 {
			c.union(args[0], args[1])
		}
		return []int{-1}
	case "delete", "clear":
		evalAll()
		c.write(args[0], b.Name()+"s "+exprString(e.Args[0]))
		return []int{-1}
	case "panic":
		evalAll()
		c.union(args[0], c.unknown)
		return nil
	case "recover":
		c.fail("calls recover")
		return []int{c.unknown}
	case "print", "println":
		c.fail("prints to standard error")
		evalAll()
		return nil
	case "close":
		c.fail("closes a channel")
		evalAll()
		return nil
	}
	c.fail("uses %s", builtinName(b))
	evalAll()
	for _, a := range args {
		c.union(a, c.unknown)
	}
	return c.unknownResults(e)
}

func builtinName(b *gotypes.Builtin) string {
	if b.Pkg() != nil {
		return b.Pkg().Name() + "." + b.Name()
	}
	return b.Name()
}

// staticCall applies a callee summary.
func (c *fctx) staticCall(f *gotypes.Func, recv int, hasRecv bool, e *ast.CallExpr) []int {
	sig := f.Type().(*gotypes.Signature)
	s := c.a.summaryOf(f)

	// Argument classes by position.
	var args []int
	var argExprs []ast.Expr
	if sig.Recv() != nil {
		if !hasRecv {
			// method expression T.M(x, ...): the receiver is the first
			// argument
			if len(e.Args) == 0 {
				c.unanalysed("method expression call")
				return c.unknownResults(e)
			}
			args = append(args, c.expr(e.Args[0]))
			argExprs = append(argExprs, e.Args[0])
			e = &ast.CallExpr{Fun: e.Fun, Args: e.Args[1:], Ellipsis: e.Ellipsis}
		} else {
			args = append(args, recv)
			argExprs = append(argExprs, nil)
		}
	}
	np := sig.Params().Len()
	callsParam := map[int]bool{}
	for _, p := range s.callsParam {
		callsParam[p] = true
	}
	if sig.Recv() != nil && callsParam[0] {
		c.fail("calls %s, which calls its receiver, a function value", f.FullName())
	}
	// f(g()) passes g's results as the arguments.
	if len(e.Args) == 1 && np > 1 {
		if inner, ok := unparen(e.Args[0]).(*ast.CallExpr); ok {
			if _, tuple := c.info.TypeOf(inner).(*gotypes.Tuple); tuple {
				for pos := range callsParam {
					if pos >= len(args) {
						c.fail("passes function results to %s, which calls them", f.FullName())
					}
				}
				args = append(args, c.call(inner)...)
				for len(argExprs) < len(args) {
					argExprs = append(argExprs, e.Args[0])
				}
				np = 0 // arguments done
			}
		}
	}
	for i := 0; i < np; i++ {
		pos := len(args)
		if sig.Variadic() && i == np-1 && !e.Ellipsis.IsValid() {
			if callsParam[pos] {
				c.fail("passes functions to %s, which calls its variadic parameter", f.FullName())
			}
			// extra arguments go into a fresh slice
			n := c.fresh()
			for _, a := range e.Args[min(i, len(e.Args)):] {
				c.union(n, c.expr(a))
			}
			args = append(args, n)
			argExprs = append(argExprs, nil)
			continue
		}
		if i >= len(e.Args) {
			args = append(args, -1)
			argExprs = append(argExprs, nil)
			continue
		}
		a := e.Args[i]
		if callsParam[pos] {
			c.callbackArg(f, a)
			args = append(args, -1)
		} else if pos < len(s.writes) && s.writes[pos] {
			args = append(args, c.expr1(a)) // also of a type that facts call read-only
		} else {
			args = append(args, c.expr(a))
		}
		argExprs = append(argExprs, a)
	}
	if s.effect != "" {
		c.fail("calls %s: %s", f.FullName(), s.effect)
		// Nothing is known about what an effectful callee does with its
		// arguments or where its results come from.
		for pos, a := range args {
			if pos >= len(s.writes) || !s.untouched(pos) {
				c.union(a, c.unknown)
			}
		}
		out := make([]int, sig.Results().Len())
		for j := range out {
			out[j] = c.unknown
		}
		return out
	}
	for pos, w := range s.writes {
		if w && pos < len(args) {
			c.write(args[pos], "passes "+argDesc(argExprs[pos])+" to "+f.FullName()+", which writes it")
		}
	}
	nr := sig.Results().Len()
	results := make([]int, nr)
	for j := range results {
		results[j] = -1
		if !c.a.list.immutable(sig.Results().At(j).Type()) {
			results[j] = c.fresh()
		}
	}
	for _, g := range s.groups {
		cls := -1
		for _, pos := range g {
			switch {
			case pos < 0:
				cls = c.union(cls, c.unknown)
			case pos < len(args):
				cls = c.union(cls, args[pos])
			case pos-len(args) < nr:
				cls = c.union(cls, results[pos-len(args)])
			}
		}
	}
	return results
}

func argDesc(e ast.Expr) string {
	if e == nil {
		return "a value"
	}
	return exprString(e)
}

// callbackArg checks a function passed to a parameter the callee calls.
func (c *fctx) callbackArg(callee *gotypes.Func, a ast.Expr) {
	switch x := unparen(a).(type) {
	case *ast.FuncLit:
		c.expr(x) // the body is part of this function's analysis
		return
	case *ast.Ident:
		if v, ok := c.info.ObjectOf(x).(*gotypes.Var); ok && !isPkgLevel(v) && c.litDepth == 0 {
			if pos, ok := c.paramPos[v]; ok {
				c.callsParam[pos] = true
				return
			}
		}
	}
	if f := c.staticFunc(a); f != nil {
		s := c.a.summaryOf(f)
		switch {
		case s.effect != "":
			c.fail("passes %s to %s, which calls it: %s", f.FullName(), callee.FullName(), s.effect)
		case !c.a.list.immutableSignature(f) || len(s.callsParam) > 0:
			c.fail("passes %s, which takes or returns memory, to %s, which calls it", f.FullName(), callee.FullName())
		}
		return
	}
	c.expr(a)
	c.fail("passes a function value %s to %s, which calls it", exprString(a), callee.FullName())
}

// immutableSignature reports whether every parameter, result and the
// receiver of f are immutable values.
func (l *factList) immutableSignature(f *gotypes.Func) bool {
	sig := f.Type().(*gotypes.Signature)
	if sig.Recv() != nil && !l.immutable(sig.Recv().Type()) {
		return false
	}
	for _, t := range []*gotypes.Tuple{sig.Params(), sig.Results()} {
		for i := 0; i < t.Len(); i++ {
			if !l.immutable(t.At(i).Type()) {
				return false
			}
		}
	}
	return true
}

// summaryOf returns a callee's summary; functions never analysed (outside
// the loaded closure) are effectful.
func (a *analyzer) summaryOf(f *gotypes.Func) *summary {
	if s, ok := a.sums[f]; ok {
		return s
	}
	if a.list.function(f) != nil {
		return a.listedSummary(f)
	}
	if s := a.base.summary(f); s != nil {
		a.sums[f] = s
		return s
	}
	return a.declared(f, opaqueSummary("was not analysed", positions(f)))
}

func exprString(e ast.Expr) string {
	if e == nil {
		return "?"
	}
	var b strings.Builder
	writeExpr(&b, e)
	s := b.String()
	if len(s) > 40 {
		s = s[:37] + "..."
	}
	return s
}

func writeExpr(b *strings.Builder, e ast.Expr) {
	switch e := e.(type) {
	case *ast.Ident:
		b.WriteString(e.Name)
	case *ast.SelectorExpr:
		writeExpr(b, e.X)
		b.WriteString("." + e.Sel.Name)
	case *ast.StarExpr:
		b.WriteString("*")
		writeExpr(b, e.X)
	case *ast.ParenExpr:
		writeExpr(b, e.X)
	case *ast.IndexExpr:
		writeExpr(b, e.X)
		b.WriteString("[...]")
	case *ast.CallExpr:
		writeExpr(b, e.Fun)
		b.WriteString("(...)")
	case *ast.UnaryExpr:
		b.WriteString(e.Op.String())
		writeExpr(b, e.X)
	default:
		b.WriteString("expression")
	}
}

// ---------------------------------------------------------------------------
// Initializers

// initNode analyses a var declaration or init function: unions only.
func (c *fctx) initNode(n ast.Node) {
	switch n := n.(type) {
	case *ast.GenDecl:
		c.varSpecs(n)
	case *ast.FuncDecl:
		if n.Body != nil {
			c.stmt(n.Body)
		}
	}
}

// findOut marks the package variables as mutable whose first value is found out
// when the program starts: from the environment, the clock or a file. Nothing
// changes them after that, but they differ from run to run, so a function that
// reads one does not give the same result for the same arguments.
func (a *analyzer) findOut(p *packages.Package, n ast.Node) bool {
	changed := false
	mark := func(v *gotypes.Var) {
		if v != nil && isPkgLevel(v) && !a.list.readOnly(v) && !a.mutable[v] {
			a.mutable[v], a.foundOut[v] = true, true
			changed = true
		}
	}
	switch n := n.(type) {
	case *ast.GenDecl:
		for _, s := range n.Specs {
			s, ok := s.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, e := range s.Values {
				c := newFctx(a, p, nil, true)
				c.expr(e)
				if !c.effectful() {
					continue
				}
				for j, id := range s.Names {
					if len(s.Values) < len(s.Names) || i == j {
						v, _ := p.TypesInfo.Defs[id].(*gotypes.Var)
						mark(v)
					}
				}
			}
		}
	case *ast.FuncDecl:
		if n.Body == nil {
			break
		}
		c := newFctx(a, p, nil, true)
		c.stmt(n.Body)
		if !c.effectful() {
			break
		}
		for v := range c.direct {
			mark(v)
		}
		for i := range c.nodes {
			if nd := &c.nodes[i]; c.find(i) == i && nd.written {
				for _, v := range nd.globals {
					mark(v)
				}
			}
		}
	}
	return changed
}

// effectful reports whether an initializer does more than compute from its own
// package's constants and write its variables.
func (c *fctx) effectful() bool {
	return c.effect != "" || slices.ContainsFunc(c.globalUse, func(v *gotypes.Var) bool {
		mut, known := c.a.mutable[v]
		return (mut || !known) && !c.direct[v]
	})
}

// propagateInitMutability marks every package variable that shares a
// class with a mutable variable or unknown memory as mutable.
func (c *fctx) propagateInitMutability() bool {
	changed := false
	for i := range c.nodes {
		if c.find(i) != i {
			continue
		}
		nd := &c.nodes[i]
		mut := nd.unknown
		for _, g := range nd.globals {
			if m, known := c.a.mutable[g]; m || !known {
				mut = true
			}
		}
		if mut {
			for _, g := range nd.globals {
				if !c.a.list.readOnly(g) && !c.a.mutable[g] {
					c.a.mutable[g] = true
					changed = true
				}
			}
		}
	}
	return changed
}

// ---------------------------------------------------------------------------
// Finish: effects found at the end, and the summary projection.

func (c *fctx) finish() (*summary, []*gotypes.Var) {
	// mutated collects package variables this function writes, or lets
	// escape to its caller or to unknown code (where they could be
	// written). A variable listed as read-only is trusted not to be
	// written by others, so escaping alone does not make it mutable; a
	// write the analysis sees always does.
	var leaked []*gotypes.Var
	seen := map[*gotypes.Var]bool{}
	write := func(v *gotypes.Var) {
		if !seen[v] {
			seen[v] = true
			leaked = append(leaked, v)
		}
	}
	leak := func(v *gotypes.Var) {
		if !c.a.list.readOnly(v) {
			write(v)
		}
	}
	for v := range c.direct {
		write(v)
	}
	// Uses of mutable package variables, in source order.
	for _, v := range c.globalUse {
		if mut, known := c.a.mutable[v]; mut || !known {
			if c.a.foundOut[v] {
				c.fail("reads package variable %s, whose value is found out when the program starts", qualified(v))
			}
			c.fail("reads mutable package variable %s", qualified(v))
			break
		}
	}
	for _, n := range c.localCalls {
		nd := c.nodes[c.find(n)]
		if !nd.closure || nd.opaque || nd.funcVal != nil || nd.unknown || len(nd.params) > 0 || len(nd.globals) > 0 {
			c.fail("calls a function value")
		}
	}
	var groups [][]int
	writes, kept := make([]bool, c.nparams), make([]bool, c.nparams)
	for i := range writes {
		writes[i], kept[i] = c.blind, c.blind
	}
	for i := range c.nodes {
		if c.find(i) != i {
			continue
		}
		nd := &c.nodes[i]
		external := nd.unknown || len(nd.globals) > 0
		if external {
			for _, p := range nd.params {
				if p < c.nparams {
					kept[p] = true
				}
			}
		}
		if nd.written {
			switch {
			case nd.unknown:
				c.fail("%s, memory of unknown origin", firstSite(nd))
			case len(nd.globals) > 0:
				if site := firstSite(nd); strings.HasPrefix(site, "writes package variable") {
					c.fail("%s", site)
				} else {
					c.fail("%s, memory of package variable %s", site, qualified(nd.globals[0]))
				}
			}
			for _, p := range nd.params {
				if p < c.nparams {
					writes[p] = true
				}
			}
			for _, g := range nd.globals {
				write(g)
			}
		}
		if nd.loaded && nd.unknown {
			c.fail("reads memory of unknown origin")
		}
		if nd.closure && (external || len(nd.params) > 0) {
			c.fail("lets a function literal escape")
		}
		// A package variable reachable from a parameter, a result or
		// unknown memory can be changed by others.
		if len(nd.globals) > 0 && (nd.unknown || len(nd.params) > 0) {
			for _, g := range nd.globals {
				leak(g)
			}
		}
		if len(nd.params) > 1 || (len(nd.params) > 0 && external) {
			g := append([]int(nil), nd.params...)
			sort.Ints(g)
			if external {
				g = append([]int{-1}, g...)
			}
			groups = append(groups, g)
		}
	}
	sort.Slice(groups, func(i, j int) bool { return fmt.Sprint(groups[i]) < fmt.Sprint(groups[j]) })
	var calls []int
	for p := range c.callsParam {
		calls = append(calls, p)
	}
	sort.Ints(calls)
	sort.Slice(leaked, func(i, j int) bool { return qualified(leaked[i]) < qualified(leaked[j]) })
	return &summary{effect: shortenReason(c.effect), writes: writes, kept: kept, groups: groups, callsParam: calls}, leaked
}

func firstSite(nd *node) string {
	if len(nd.sites) == 0 {
		return "writes"
	}
	return nd.sites[0]
}

// shortenReason keeps the first two and the last hop of a long
// "calls A: calls B: ...: reason" chain.
func shortenReason(r string) string {
	parts := strings.Split(r, ": calls ")
	if len(parts) <= 4 {
		return r
	}
	return parts[0] + ": calls " + parts[1] + ": calls ...: calls " + parts[len(parts)-1]
}
