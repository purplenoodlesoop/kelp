package rt

import (
	"runtime"
	"sync/atomic"
)

// H_State is the handler of Std.Prelude.State<s>.
type H_State[S any] struct {
	O_get    func() S
	O_update func(change func(S) S) struct{}
	O_modify func(change func(S) struct {
		F0 any
		F1 S
	}) any
	S *Shared
	// Share makes the operations atomic across goroutines. The goroutine that
	// made the handler calls it before any other can use it.
	Share func()
}

// N_Std_Prelude_runState is the native State<s> handler: it runs action with
// a cell and returns its result with the final value. state is the text of S
// (see Push).
//
// The cell is a plain variable until the handler first crosses to another
// goroutine (SPEC.md section 15, "State").
func N_Std_Prelude_runState[S, A any](ctx *Ctx, state string, initial S, action func(*Ctx) A) struct {
	F0 A
	F1 S
} {
	cell := initial
	h := &H_State[S]{
		O_get:    func() S { return cell },
		O_update: func(change func(S) S) struct{} { cell = change(cell); return struct{}{} },
		O_modify: func(change func(S) struct {
			F0 any
			F1 S
		}) any {
			r := change(cell)
			cell = r.F1
			return r.F0
		},
	}
	live := Enter()
	if live != nil {
		h.S = live.Shared(nil)
		h.Share = func() { h.atomic(cell) }
	}
	r := Within(live, func() A { return action(Push(ctx, "Std.Prelude.State", state, h)) })
	return struct {
		F0 A
		F1 S
	}{r, h.O_get()}
}

// atomic replaces the operations by ones on an atomic pointer to the value:
// a change is computed on the value read and stored if that is still the
// current one, and computed again otherwise.
func (h *H_State[S]) atomic(now S) {
	cell := new(atomic.Pointer[S])
	cell.Store(&now)
	h.Share = nil
	h.O_get = func() S { return *cell.Load() }
	h.O_update = func(change func(S) S) struct{} {
		for tries := 1; ; tries++ {
			old := cell.Load()
			next := change(*old)
			if cell.CompareAndSwap(old, &next) {
				return struct{}{}
			}
			collided(tries)
		}
	}
	h.O_modify = func(change func(S) struct {
		F0 any
		F1 S
	}) any {
		for tries := 1; ; tries++ {
			old := cell.Load()
			r := change(*old)
			if cell.CompareAndSwap(old, &r.F1) {
				return r.F0
			}
			collided(tries)
		}
	}
}

// collided lets other goroutines run when a cell stays contended.
func collided(tries int) {
	if tries%4 == 0 {
		runtime.Gosched()
	}
}

func (h *H_State[S]) share() {
	if h.Share != nil {
		h.Share()
	}
}

// Rebind guards the operations; asked to share, it makes the cell atomic.
func (h *H_State[S]) Rebind(a *H_Async) any {
	if a == sharing {
		h.share()
		return h
	}
	s, b, ok := Crossing(h, h.S, a)
	if !ok {
		return h
	}
	return &H_State[S]{
		O_get:    func() S { s.Check("State"); return b.O_get() },
		O_update: func(change func(S) S) struct{} { s.Check("State"); return b.O_update(change) },
		O_modify: func(change func(S) struct {
			F0 any
			F1 S
		}) any {
			s.Check("State")
			return b.O_modify(change)
		},
		S: s,
	}
}
