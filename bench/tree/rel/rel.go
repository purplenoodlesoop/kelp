// Package rel is the release-build Go for the binary tree benchmark: the
// Ord<Int> methods are specialized and inlined down to Go comparisons
// (R1, R2, R5 on the Ordering match), arrayFold becomes a loop (R6).
// insert is not tail recursive and stays a recursive function.
package rel

type Tree struct {
	Node_0 *Tree
	Node_1 int64
	Node_2 *Tree
}

func V_insert(t *Tree, k int64) *Tree {
	if t == nil {
		return &Tree{Node_1: k}
	}
	l, x, r := t.Node_0, t.Node_1, t.Node_2
	if k < x {
		return &Tree{Node_0: V_insert(l, k), Node_1: x, Node_2: r}
	} else if k > x {
		return &Tree{Node_0: l, Node_1: x, Node_2: V_insert(r, k)}
	}
	return t
}

func V_member(t *Tree, k int64) bool {
	for t != nil {
		if k < t.Node_1 {
			t = t.Node_0
		} else if k > t.Node_1 {
			t = t.Node_2
		} else {
			return true
		}
	}
	return false
}

func V_build(keys []int64) *Tree {
	var t *Tree
	for _, k := range keys {
		t = V_insert(t, k)
	}
	return t
}

func V_count(t *Tree, keys []int64) int64 {
	var n int64
	for _, k := range keys {
		if V_member(t, k) {
			n = n + 1
		}
	}
	return n
}
