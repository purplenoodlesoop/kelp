package syntax

import (
	"strings"
	"testing"
)

// TestHabitsReserveNothing: the words that other languages reserve are names
// like all others, in every place where Kelp has names.
func TestHabitsReserveNothing(t *testing.T) {
	words := "return throw raise await yield new not for foreach while loop until do unsafe try switch case when select " +
		"function func fun lambda def go async spawn defer with using let const var val final mut auto then elif where in and or " +
		"pub public private static extern inline override abstract protected void enum union struct record object interface trait " +
		"protocol impl newtype typedef alias module package namespace use require from open include forall default otherwise " +
		"throws raises deriving hiding handle data test assert null true self"
	for _, w := range strings.Fields(words) {
		for _, src := range []string{
			"Int W = 1\n",
			"Int W(Int x) {\n  x\n}\n",
			"W first(W a, Array<W> b) {\n  W c = a\n  c\n}\n",
			"W[Go](Int x) {\n  ()\n}\n",
			"type T<W>(W W, W other)\n",
			"Int f(Int W) {\n  a = W\n  b = W + 1\n  c = g(W, W)\n  d = (W) -> W\n  e = -W\n  W\n}\n",
			"Int f(Int x) {\n  W = x\n  W\n}\n",
			"Int f(Int x) {\n  if W(x) {\n    1\n  } else if x > 0 && W(x) {\n    2\n  } else {\n    W(x).W\n  }\n}\n",
			"Int f(Int x) {\n  match W(x) {\n    Some(W) if W -> W,\n    A(W = 1) as W -> 1,\n    else W -> W\n  }\n}\n",
			"Int f(Int W) {\n  match W {\n    1 -> W,\n    else -> 2\n  }\n}\n",
			"Int f(Int x) {\n  if W { W } else { W(1) }\n}\n",
			"instance C<Int> {\n  W(W) { W }\n}\n",
			"effect E {\n  Int W(Int),\n  W(Int)\n}\n",
			"Int x = M.W(M.W) |> M.W\n",
		} {
			src = strings.ReplaceAll(src, "W", w)
			if strings.Contains(src, "  let c = a") {
				continue // the one exception: a step never begins with "let name ="
			}
			if w == "with" {
				// The other one: a step that begins with "with name =" is no binding
				// with the type variable with.
				src = strings.ReplaceAll(src, "  with c = a", "  c = a")
			}
			if _, ds := Parse("w.kelp", []byte(src)); len(ds) > 0 {
				t.Errorf("%s:\n%s%s", w, src, formatDiags(ds))
			}
		}
	}
}
