package rt

import "strings"

// N_Std_Go_erasing runs the action in secret mode, where the build has it.
//
// A text leaves through a copy made outside, so that it is not erased and the
// collector does not track it. A Go value leaves as it is: its memory is what
// the caller wants erased once nothing uses it.
//
// What ends the action, a failure or a crash, is kept inside and raised again
// outside, because a panic that passes through secret.Do loses the place it
// came from.
func N_Std_Go_erasing[A any](ctx *Ctx, action func(*Ctx) A) (result A) {
	var failed any
	erase(func() {
		result, failed = attempt(func() A { return action(ctx) })
	})
	if failed != nil {
		panic(failed)
	}
	if s, ok := any(&result).(*string); ok {
		*s = strings.Clone(*s)
	}
	return result
}
