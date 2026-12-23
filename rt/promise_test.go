package rt

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestPromises(t *testing.T) {
	checkPromises = true
	defer func() { checkPromises = false }()
	words := map[string]bool{}
	for _, w := range strings.Fields("a b c d e f g h i j k l m n o p") {
		words[w] = true
	}
	calls := 0
	for name, c := range map[string]struct {
		run   func(*Ctx) string
		keeps bool
	}{
		"computes": {func(*Ctx) string { return "x" }, true},
		"crashes":  {func(*Ctx) string { panic("no") }, true},
		"map order": {func(*Ctx) string {
			s := ""
			for w := range words {
				s += w
			}
			return s
		}, false},
		"environment": {func(*Ctx) string { return os.Getenv("HOME") }, false},
		"time zone":   {func(*Ctx) string { return time.Unix(0, 0).String() }, false},
		"counts":      {func(*Ctx) string { calls++; return Show(calls) }, false},
		"crashes at last": {func(*Ctx) string {
			if calls++; calls%2 == 0 {
				panic("no")
			}
			return ""
		}, false},
	} {
		home := os.Getenv("HOME")
		x := catch(func() { N_Std_Go_pure(nil, "a reason", c.run) })
		e, _ := x.(*Error)
		if broken := e != nil && strings.Contains(e.Msg, "does not keep its promise"); broken == c.keeps {
			t.Errorf("%s: ended with %v", name, x)
		}
		if os.Getenv("HOME") != home {
			t.Errorf("%s: the environment was not put back", name)
		}
	}
	// A failure is one of both runs, or none.
	checkPromises = false
	f := &Frame[int]{}
	checkPromises = true
	if n, ok := Handle(f, func() int { return N_Std_Go_pure(nil, "fails", func(*Ctx) int { return Abort[int](f, 7) }) }); ok || f.Value != 7 {
		t.Errorf("a failure ended with %d, %v, %d", n, ok, f.Value)
	}
}
