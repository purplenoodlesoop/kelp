package emit

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"sync"

	"kelp"
)

// Many natives are one operator of Go: _intAdd returns a + b. A call of one is
// printed as that operator. Go would inline the call, but not in a closure that
// was copied when the function around it was inlined, and most arms of handlers
// are such copies. The runtime's own source says what a native is, so there is no
// second list of them.

// operator is the expression that a native returns. It uses each parameter
// once, in order.
type operator struct {
	params []string
	expr   ast.Expr
	// strict holds the parameters that divide, are an index or are converted: Go
	// refuses a constant there that is out of range.
	strict []string
	// stays is set when the expression can crash or reads memory that others
	// write, so that it gets a statement of its own.
	stays bool
}

var operators = sync.OnceValue(func() map[string]*operator {
	out := map[string]*operator{}
	files, err := fs.Glob(kelp.RuntimeFS, "rt/*.go")
	if err != nil {
		panic(err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := fs.ReadFile(kelp.RuntimeFS, name)
		if err != nil {
			panic(err)
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.SkipObjectResolution)
		if err != nil {
			panic(err)
		}
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Recv == nil && strings.HasPrefix(fd.Name.Name, "N_") {
				if op := operatorOf(fd); op != nil {
					out[fd.Name.Name] = op
				}
			}
		}
	}
	return out
})

// goBasics are the conversions and functions that an operator may have: they
// mean the same in every package.
var goBasics = []string{
	"int", "int8", "int16", "int32", "int64", "uint8", "uint16", "uint32", "uint64", "float32", "float64",
	"len", "min", "max",
}

// operatorOf returns nil for a native that is more than an operator.
func operatorOf(fd *ast.FuncDecl) *operator {
	if fd.Body == nil || len(fd.Body.List) != 1 {
		return nil
	}
	ret, ok := fd.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return nil
	}
	op := &operator{expr: ret.Results[0]}
	for _, p := range fd.Type.Params.List {
		for _, n := range p.Names {
			op.params = append(op.params, n.Name)
		}
	}
	var uses []string
	fine := true
	strict := func(x ast.Expr) {
		if id, ok := x.(*ast.Ident); ok {
			op.strict = append(op.strict, id.Name)
		}
	}
	var walk func(x ast.Expr)
	walk = func(x ast.Expr) {
		switch x := x.(type) {
		case *ast.Ident:
			uses = append(uses, x.Name)
		case *ast.BasicLit:
		case *ast.ParenExpr:
			walk(x.X)
		case *ast.UnaryExpr:
			fine = fine && x.Op != token.AND // the address of the native's own variable
			walk(x.X)
		case *ast.BinaryExpr:
			walk(x.X)
			walk(x.Y)
			if x.Op == token.QUO || x.Op == token.REM {
				op.stays = true
				strict(x.Y)
			}
		case *ast.IndexExpr:
			walk(x.X)
			walk(x.Index)
			op.stays = true
			strict(x.Index)
		case *ast.CallExpr:
			id, ok := x.Fun.(*ast.Ident)
			fine = fine && ok && slices.Contains(goBasics, id.Name)
			for _, a := range x.Args {
				walk(a)
				if len(x.Args) == 1 {
					strict(a)
				}
			}
		default:
			fine = false
		}
	}
	walk(op.expr)
	if _, same := op.expr.(*ast.Ident); same || !fine || len(uses) == 0 || !slices.Equal(uses, op.params) {
		return nil
	}
	return op
}

var (
	// aLocal finds a variable of the generated code. An expression with one is
	// certainly no constant to Go.
	aLocal = regexp.MustCompile(`(^|[^.\w])[A-Za-z]\w*_\d+\b`)
	// aPositive is a constant that Go takes as a divisor and as an index.
	aPositive = regexp.MustCompile(`^u?int\d*\([1-9]\d*\)$`)
)

// operator prints a call of a native as the operator that it is. ok is false for
// any other function, and where Go would compute with constants alone: it refuses
// a constant that does not fit, where Kelp wraps around or crashes.
func (f *tfn) operator(b *block, c *callee, args []gexpr) (x gexpr, ok bool) {
	op := operators()[c.native]
	if op == nil || len(args) != len(op.params) {
		return gexpr{}, false
	}
	varies := false
	with := map[string]string{}
	for i, a := range args {
		local := !strings.Contains(a.code, `"`) && aLocal.MatchString(a.code)
		varies = varies || local
		if slices.Contains(op.strict, op.params[i]) && !local && !aPositive.MatchString(a.code) {
			return gexpr{}, false
		}
		with[op.params[i]] = a.code
	}
	if !varies {
		return gexpr{}, false
	}
	x = gexpr{code: f.printed(op.expr, with), pure: allPure(args)}
	if op.stays {
		// Go says in which order calls run, but not when it divides or reads an
		// item between them.
		x = f.spill(b, x)
	}
	return x, true
}

func (f *tfn) printed(x ast.Expr, with map[string]string) string {
	switch x := x.(type) {
	case *ast.Ident:
		return paren(with[x.Name])
	case *ast.BasicLit:
		return x.Value
	case *ast.ParenExpr:
		return f.printed(x.X, with)
	case *ast.UnaryExpr:
		return "(" + x.Op.String() + f.printed(x.X, with) + ")"
	case *ast.BinaryExpr:
		op := x.Op.String()
		if x.Op == token.QUO || x.Op == token.REM {
			op = f.e.directive(f.span) + op // a crash reports this place
		}
		return "(" + f.printed(x.X, with) + " " + op + " " + f.printed(x.Y, with) + ")"
	case *ast.IndexExpr:
		return f.printed(x.X, with) + strings.TrimSuffix(f.e.directive(f.span), " ") + "[" + f.printed(x.Index, with) + "]"
	case *ast.CallExpr:
		args := make([]string, len(x.Args))
		for i, a := range x.Args {
			args[i] = f.printed(a, with)
		}
		return x.Fun.(*ast.Ident).Name + "(" + strings.Join(args, ", ") + ")"
	}
	panic("an operator holds an expression that operatorOf refuses")
}
