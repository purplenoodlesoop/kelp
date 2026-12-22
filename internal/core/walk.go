package core

// Walk calls fn on x and every expression nested in it, including
// function bodies and clauses.
func Walk(x Expr, fn func(Expr)) {
	if x == nil {
		return
	}
	fn(x)
	Children(x, func(c Expr) { Walk(c, fn) })
}

// Children calls fn on the direct subexpressions of x.
func Children(x Expr, fn func(Expr)) {
	switch x := x.(type) {
	case *DictApp:
		fn(x.Fn)
	case *Call:
		fn(x.Fn)
		for _, a := range x.Args {
			fn(a)
		}
	case *Perform:
		for _, a := range x.Args {
			fn(a)
		}
	case *GoCall:
		if x.Recv != nil {
			fn(x.Recv)
		}
		for _, a := range x.Args {
			fn(a)
		}
	case *GoRead:
		if x.Recv != nil {
			fn(x.Recv)
		}
	case *GoBuild:
		if x.Base != nil {
			fn(x.Base)
		}
		for _, fl := range x.Fields {
			fn(fl.Value)
		}
	case *Construct:
		for _, a := range x.Args {
			fn(a)
		}
	case *CaseView:
		fn(x.Fields)
	case *CaseSwitch:
		fn(x.View)
		for _, a := range x.Arms {
			fn(a.Body)
		}
	case *Lambda:
		fn(x.Body)
	case *Block:
		for _, s := range x.Stmts {
			switch s := s.(type) {
			case *Let:
				fn(s.Value)
			case *Do:
				fn(s.X)
			}
		}
		fn(x.Result)
	case *If:
		fn(x.Cond)
		fn(x.Then)
		fn(x.Else)
	case *Match:
		fn(x.Scrutinee)
		for _, a := range x.Arms {
			if a.Guard != nil {
				fn(a.Guard)
			}
			fn(a.Body)
		}
	case *BoolOp:
		fn(x.X)
		if x.Y != nil {
			fn(x.Y)
		}
	case *Tuple:
		for _, a := range x.Elems {
			fn(a)
		}
	case *Array:
		for _, a := range x.Elems {
			fn(a)
		}
	case *Record:
		for _, fl := range x.Fields {
			fn(fl.Value)
		}
	case *Select:
		fn(x.Record)
	case *Update:
		fn(x.Record)
		for _, fl := range x.Fields {
			fn(fl.Value)
		}
	case *Handle:
		fn(x.Body)
		for _, h := range x.Effects {
			for _, c := range h.Clauses {
				fn(c.Body)
			}
		}
		if x.Return != nil {
			fn(x.Return.Body)
		}
	case *Abort:
		fn(x.Value)
	case *Convert:
		fn(x.X)
	case *Prim:
		fn(x.X)
		fn(x.Y)
	case *Catch:
		fn(x.Body)
	case *Exit:
		fn(x.Value)
	}
}
