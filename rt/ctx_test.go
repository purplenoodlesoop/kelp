package rt

import (
	"context"
	"slices"
	"strconv"
	"testing"
)

// H_Say is a handler as the emitter writes them.
type H_Say struct {
	O_say func(string) struct{}
	S     *Shared
}

func (h *H_Say) Rebind(a *H_Async) any {
	s, b, ok := Crossing(h, h.S, a)
	if !ok {
		return h
	}
	return &H_Say{O_say: func(p string) struct{} { s.Check("Say"); return b.O_say(p) }, S: s}
}

func root() *H_Async { return open(context.Background()).async }

func cancelledRoot() *H_Async {
	s := open(context.Background())
	s.cancel(errEnded)
	return s.async
}

// The innermost cancellation counts, whatever was passed on the way: in
// cleanup none that is over, and for a call from Go without a scope the one
// the handler has.
func TestTheInnermostCancellationCounts(t *testing.T) {
	over, on := cancelledRoot(), root()
	for name, c := range map[string]struct {
		crossings []*H_Async
		cancelled bool
	}{
		"nested":                {[]*H_Async{on, over}, true},
		"cleanup":               {[]*H_Async{over, on}, false},
		"given to Go":           {[]*H_Async{nil}, false},
		"given to Go cancelled": {[]*H_Async{over, nil}, true},
		"scope in a call":       {[]*H_Async{over, nil, on}, false},
	} {
		// Between the crossings there is another handler or nothing.
		for _, between := range []bool{false, true} {
			said := 0
			h := &H_Say{O_say: func(string) struct{} { said++; return struct{}{} }}
			h.S = new(Live).Shared(nil)
			ctx := Push(nil, "Say", "", h)
			for _, a := range c.crossings {
				ctx = ctx.Rebind(a)
				if between {
					ctx = Push(ctx, "Other", "", &H_Say{S: new(Live).Shared(nil)})
				}
			}
			x := catch(func() { Get[*H_Say](ctx, "Say", "").O_say("x") })
			if _, is := x.(*cancellation); is != c.cancelled || x != nil && !is || (said == 1) == c.cancelled {
				t.Errorf("%s, between %v: %v, said %d times", name, between, x, said)
			}
		}
	}
}

// A State becomes atomic when it is first reachable by another goroutine, not
// when that one looks it up, also where only an arm of a handler uses it.
func TestSharingIsAtOnce(t *testing.T) {
	Tasks = true
	defer func() { Tasks = false }()
	N_Std_Prelude_runState(nil, "Int", 0, func(c *Ctx) unit {
		state := Get[*H_State[int]](c, "Std.Prelude.State", "Int")
		hidden := &H_Say{O_say: func(string) struct{} { return struct{}{} }}
		hidden.S = new(Live).Shared(func(a *H_Async) any {
			Rebind(state, a)
			return hidden
		})
		ctx := Push(nil, "Say", "", hidden)
		if state.Share == nil {
			t.Error("shared before anything crossed")
		}
		ctx.Rebind(root())
		if state.Share != nil {
			t.Error("a State that an arm uses is not shared")
		}
		return unit{}
	})
}

// What a scope costs does not depend on the handlers around it, and a handler
// is made once for each scope that uses it.
func TestAScopeCostsTheSameUnderManyHandlers(t *testing.T) {
	a := root()
	cost := func(handlers int) float64 {
		var ctx *Ctx
		for i := range handlers {
			h := &H_Say{O_say: func(string) struct{} { return struct{}{} }}
			h.S = new(Live).Shared(func(*H_Async) any { return h })
			ctx = Push(ctx, "Say", strconv.Itoa(i), h)
		}
		ctx.Rebind(a)
		return testing.AllocsPerRun(100, func() { ctx.crossTo(a, a) })
	}
	if few, many := cost(1), cost(50); few != 1 || many != 1 {
		t.Errorf("%v allocations under one handler, %v under 50", few, many)
	}
	h := &H_Say{O_say: func(string) struct{} { return struct{}{} }}
	h.S = new(Live).Shared(nil)
	ctx := Push(nil, "Say", "", h).crossTo(a, a)
	first := Get[*H_Say](ctx, "Say", "")
	if first == h || first != Get[*H_Say](ctx, "Say", "") {
		t.Error("the copy is not remembered")
	}
}

// Many goroutines look handlers up past one crossing.
func TestLookupsAtOnce(t *testing.T) {
	withTasks(t, func(a *H_Async) {
		var ctx *Ctx
		names := []string{"a", "b", "c", "d"}
		for _, n := range names {
			h := &H_Say{O_say: func(p string) struct{} {
				if p != n {
					t.Errorf("the handler %s got %s", n, p)
				}
				return struct{}{}
			}}
			h.S = new(Live).Shared(nil)
			ctx = Push(ctx, "Say", n, h)
		}
		N_Std_Task_all(a, ctx, slices.Repeat(names, 200), 16, func(c *Ctx, n string) unit {
			Get[*H_Say](c, "Say", n).O_say(n)
			return unit{}
		})
	})
}

// A handler that is left out is the innermost of its key, on this side of a
// crossing or past it, and the others are found as before.
func TestWithout(t *testing.T) {
	Tasks = true
	defer func() { Tasks = false }()
	say := func(name string, said *string) *H_Say {
		h := &H_Say{O_say: func(string) struct{} { *said = name; return struct{}{} }}
		h.S = new(Live).Shared(nil)
		return h
	}
	var said string
	ask := func(c *Ctx, types string) string {
		said = ""
		Get[*H_Say](c, "Say", types).O_say("")
		return said
	}
	for _, crossed := range []bool{false, true} {
		cross := func(c *Ctx) *Ctx {
			if !crossed {
				return c
			}
			return c.Rebind(root())
		}
		c := cross(Push(nil, "Say", "", say("outer", &said)))
		c = cross(Push(c, "Say", "Int", say("Int", &said)))
		c = cross(Push(c, "Say", "", say("inner", &said)))
		c = cross(Push(c, "Say", "String", say("String", &said)))
		rest := Without(c, "Say", "")
		if got := ask(c, "") + ask(rest, "") + ask(rest, "Int") + ask(rest, "String"); got != "innerouterIntString" {
			t.Errorf("crossed %v: reached %s", crossed, got)
		}
		if Without(c, "Say", "Bool") != c || Without(nil, "Say", "") != nil {
			t.Errorf("crossed %v: a context without the handler changed", crossed)
		}
		if crossed && Without(c, "Say", "") != rest {
			t.Error("the rest is not remembered")
		}
	}
}
