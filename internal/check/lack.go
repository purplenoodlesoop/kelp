package check

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/iface"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// lack is what is known about an effect that is missing in the requirements of a
// function, beside its message: Diagnostic.Detail of such an error. Way follows
// the effect with it through the functions that call this one.
type lack struct {
	module, fn string // the function, "" for a place that is none
	decl       diag.Span
	effect     string // as written in the module
	key        string // the same in every module
	callee     string // what is called where the effect arrives, "" for an operation
	// add is the edit that lists the effect, nil where it cannot be listed; end
	// says what is to be done there instead, and there what the place is.
	add        *diag.TextEdit
	end, there string
	// here is the other choice where the effect can be listed: to handle it. It is
	// "" at the operation itself, which would be there for nothing then.
	here string
	// instead is the way without Go, when it is a handler that needs it: to require what
	// the handler handles.
	instead string
	// isTest is set for the effect Test, which no program handles.
	isTest bool
	// probe lists the effect even where it cannot be listed, to see what follows.
	probe *diag.TextEdit
	// handler is the edit that runs the whole of main under the handler of a library.
	handler     *diag.TextEdit
	handlerCall string

	// What the call that asks for the effect gives, if a declared type, and
	// where it is; given are the parameters of the function.
	gives   string
	givesAt diag.Span
	given   []givenParam
	// more adds a parameter to the function, and pass gives one in the call.
	more, pass *diag.TextEdit
}

type givenParam struct {
	name, text string // the type as written
	key        string // the same in every module
	used       bool   // anywhere in the function
	passed     bool   // in the call where the effect arrives
}

// lackOf describes the effect lt that arrives at a call and is not allowed there.
func (c *checker) lackOf(x *ctx, o *ambOrigin, call *effectCall, lt types.Type) *lack {
	l := &lack{module: c.name, effect: c.show(lt)[0], key: (&types.Printer{}).Type(types.Zonk(lt))}
	if k := c.asker(x.b, call, lt); k != nil && k.fn != nil {
		l.callee = c.calleeText(k.fn)
	} else if call.fn != nil {
		l.callee = c.calleeText(call.fn)
	}
	td := x.b.owner
	if td == nil || td.fn == nil {
		l.there = "this method"
		if o.kind == originMethod {
			l.there = "the method " + o.name
		} else if td != nil {
			l.there = "the constant " + td.name
		}
		l.end = c.howToHandle(x, call, lt)
		return l
	}
	l.fn, l.decl = td.name, td.fn.Name.Span()
	q, _ := labelQName(lt)
	l.isTest = q == types.TestEffect
	handle := c.howToHandle(x, call, lt)
	switch {
	case o.kind != originSig:
		l.there = l.fn
		l.end = handle
		if runtimeEffect(lt) {
			l.end = "nothing but the program's start gives " + l.effect + ": do this outside, or let the type of this function name it"
		}
	case (isMain(td) || td.isTest || td.isBench) && !runtimeEffect(lt):
		l.end = handle
		l.probe = c.addEffectFix(td.fn, l.effect)
		if isMain(td) && q != types.FailEffect {
			l.handler, l.handlerCall = c.handlerAround(td.fn, lt)
		}
	default:
		l.add = c.addEffectFix(td.fn, l.effect)
		if !runtimeEffect(lt) && q != types.TestEffect && !c.isOperation(call) {
			l.here = handle
		}
		if q == types.GoEffect {
			l.instead = c.withoutHandler(call)
		}
	}
	c.lackGiven(l, td, x.b, call, lt)
	return l
}

func isMain(td *topDef) bool {
	return td.name == "main" && td.fn != nil && len(td.fn.Params) == 0 && td.fn.Result == nil
}

// withoutHandler says how to do without the Go that a call of a handler needs, "" for any other call:
// the effects that it handles can be required instead, and handled further out.
func (c *checker) withoutHandler(call *effectCall) string {
	f, _ := c.declaredFunc(call.fn)
	if f == nil || len(f.Params) == 0 || f.Effects == nil {
		return ""
	}
	action, ok := types.Resolve(f.Params[len(f.Params)-1]).(*types.Func)
	if !ok || action.Effects == nil || len(action.Params) > 0 {
		return ""
	}
	var handled []string
	for _, l := range action.Effects.Labels {
		if named(f.Effects, l) == 0 && !runtimeEffect(l) && !isEffect(l, types.FailEffect) {
			handled = append(handled, c.show(l)[0])
		}
	}
	if len(handled) == 0 {
		return ""
	}
	return fmt.Sprintf("or require %s here instead, and call %s further out, where Go is allowed", andJoin(handled), c.calleeText(call.fn))
}

// asker is the innermost call inside of call that asks for lt.
func (c *checker) asker(b *body, call *effectCall, lt types.Type) *effectCall {
	var asks *effectCall
	for _, k := range b.calls {
		if k.row != nil && within(k.whole, call.whole) && containsType(types.ZonkRow(k.row).Labels, lt) && (asks == nil || size(k.whole) < size(asks.whole)) {
			asks = k
		}
	}
	return asks
}

// isOperation reports whether a call does nothing but perform an effect, itself or
// by a function like fail.
func (c *checker) isOperation(call *effectCall) bool {
	g, ok := bare(call.fn).(*core.Global)
	return call.fn == nil || ok && g.Name.Module == types.PreludeModule && slices.Contains([]string{"fail", "orFail", "orRaise"}, g.Name.Name)
}

// lackGiven fills in what a value that is there already could replace.
func (c *checker) lackGiven(l *lack, td *topDef, b *body, call *effectCall, lt types.Type) {
	asks := c.asker(b, call, lt)
	plain := &types.Printer{}
	if asks != nil && asks.gives != nil && asks.whole == asks.span {
		if h, _ := types.Spine(types.Zonk(asks.gives)); h != nil {
			if con, ok := h.(*types.Con); ok && con.Name.Module != types.PreludeModule {
				l.gives, l.givesAt = plain.Type(types.Zonk(asks.gives)), asks.span
			}
		}
	}
	f, ok := td.scheme.Type.(*types.Func)
	if !ok || len(f.Params) != len(td.fn.Params) || td.fn.Body == nil {
		return
	}
	mentions := func(span diag.Span, name string) bool {
		return regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`).MatchString(c.mod.Text(span))
	}
	at := td.fn.Name.Span().End
	if td.fn.Reqs != nil {
		at = td.fn.Reqs.Span().End
	}
	open := after(at, 1) // behind the "("
	more := c.insert(open, "")
	for i, p := range td.fn.Params {
		if p.Name == nil || p.Name.Text == "_" {
			more = c.insert(p.Span().End, ", ")
			continue
		}
		l.given = append(l.given, givenParam{name: p.Name.Text, text: c.mod.Text(p.Type.Span()), key: plain.Type(f.Params[i]),
			used: mentions(td.fn.Body.Span(), p.Name.Text), passed: mentions(call.span, p.Name.Text)})
		more = c.insert(p.Span().End, ", ")
	}
	l.more = &more
	if strings.HasSuffix(c.mod.Text(call.span), ")") && call.fn != nil {
		end := call.span.End
		end.Offset--
		end.Col--
		sep := ", "
		if len(call.given) == 0 {
			sep = ""
		}
		pass := c.insert(end, sep)
		l.pass = &pass
	}
}

// howToHandle says what handles an effect at a call: the arms of a match, try, or
// the functions of a library that run an action with it.
func (c *checker) howToHandle(x *ctx, call *effectCall, lt types.Type) string {
	what := "match " + shortCall(c.mod.Text(call.span))
	q, _ := labelQName(lt)
	if q == types.FailEffect {
		for _, k := range x.b.around(call.span) {
			for _, he := range k.handles {
				if hq, _ := labelQName(he.label); hq == q && k.whole == call.whole {
					return "the match around it needs a second arm `Fail.raise(error) -> abort f(error)`, beside that of " + c.show(he.label)[0] +
						", where f is a function that takes a " + c.show(typeArgs(lt)...)[0] + "; by that the arms are told apart"
				}
			}
		}
		if x.b.owner != nil && x.b.owner.isTest {
			return "try(() -> " + shortCall(c.mod.Text(call.span)) + ") gives Ok(value) or Err(error)"
		}
		return "try(() -> " + shortCall(c.mod.Text(call.span)) + ") gives Ok(value) or Err(error); or " + what + " { Fail.raise(error) -> abort ..., else value -> ... }"
	}
	if runtimeEffect(lt) {
		return ""
	}
	if hs := c.handlersOf(lt); len(hs) > 0 {
		var words []string
		for _, h := range hs {
			words = append(words, "`with "+h.text+"`")
		}
		return strings.Join(words, " or ") + " handles it for the rest of a block"
	}
	h, _ := types.Spine(types.Resolve(lt))
	if con, ok := h.(*types.Con); ok {
		if e := c.effectOf(con.Name); e != nil && len(e.Ops) > 0 {
			var arms []string
			for _, op := range e.Ops {
				arms = append(arms, c.qualify(q)+"."+op.Name+"("+strings.TrimSuffix(strings.Repeat("_, ", len(op.Params)), ", ")+") -> ...")
			}
			return what + " with an arm for each operation: " + strings.Join(arms, ", ")
		}
	}
	return "a match with an arm for each of its operations"
}

// shortCall is a call in one line, its arguments left out when they are long.
func shortCall(text string) string {
	if len(text) <= 40 && !strings.Contains(text, "\n") {
		return text
	}
	if i := strings.IndexByte(text, '('); i > 0 && i <= 40 && !strings.ContainsAny(text[:i], " \n") {
		return text[:i] + "(...)"
	}
	return "..."
}

// handler is a function that runs an action with an effect, and does not need the
// effect itself.
type handler struct {
	text string // Time.runClock(), Log.run(LogLevel)
	bare bool   // it takes nothing but the action
	near bool   // its module is imported here
}

func (c *checker) handlersOf(lt types.Type) []handler {
	q, _ := labelQName(lt)
	var out []handler
	add := func(name string, sc *types.Scheme, near bool) {
		f, ok := sc.Type.(*types.Func)
		if !ok || len(f.Params) == 0 || named(f.Effects, lt) > 0 {
			return
		}
		action, ok := types.Resolve(f.Params[len(f.Params)-1]).(*types.Func)
		if !ok || len(action.Params) > 0 || named(action.Effects, lt) == 0 {
			return
		}
		out = append(out, handler{text: name + "(" + strings.Join(c.show(f.Params[:len(f.Params)-1]...), ", ") + ")", bare: len(f.Params) == 1, near: near})
	}
	if q.Module == c.name {
		for _, td := range c.defs {
			itself := c.body != nil && c.body.owner == td // it lacks the effect, and does not handle it
			if td.scheme != nil && td.fn != nil && !itself {
				add(td.name, td.scheme, true)
			}
		}
		return out
	}
	if q.Module == types.PreludeModule {
		return nil
	}
	if m := c.cfg.Deps.Module(q.Module); m != nil {
		qual, near := q.Module, false
		for _, info := range c.imports {
			if info.path == q.Module {
				qual, near = info.qual, true
			}
		}
		for _, v := range m.Values {
			if !iface.Hidden(v.Name) {
				add(qual+"."+v.Name, v.Scheme, near)
			}
		}
	}
	return out
}

// handlerAround is the edit that begins the body of main with the one handler of
// an effect that takes nothing but the action.
func (c *checker) handlerAround(fn *syntax.FuncDecl, lt types.Type) (*diag.TextEdit, string) {
	hs := slices.DeleteFunc(c.handlersOf(lt), func(h handler) bool { return !h.bare || !h.near })
	if len(hs) != 1 || fn.Body == nil {
		return nil, ""
	}
	at := c.insert(after(fn.Body.Span().Start, 1), "\n  with "+hs[0].text)
	return &at, hs[0].text
}

// after is the place n bytes behind p on its line.
func after(p diag.Pos, n int) diag.Pos {
	p.Offset += n
	p.Col += n
	return p
}
