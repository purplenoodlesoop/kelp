// Package dev is the development-build Go for the binary tree benchmark.
//
//	type Tree { Leaf, Node(Tree, Int, Tree) }
//	insert(Tree t, Int k) -> Tree {
//	  match t {
//	    Leaf -> Node(Leaf, k, Leaf),
//	    Node(l, x, r) -> if k < x { Node(insert(l, k), x, r) }
//	                     else if k > x { Node(l, x, insert(r, k)) } else { t }
//	  }
//	}
//	member(Tree t, Int k) -> Bool {
//	  match t {
//	    Leaf -> False,
//	    Node(l, x, r) -> if k < x { member(l, k) } else if k > x { member(r, k) } else { True }
//	  }
//	}
//	build(Array<Int> keys) -> Tree { arrayFold(keys, Leaf, (t, k) -> insert(t, k)) }
//	count(Tree t, Array<Int> keys) -> Int { arrayFold(keys, 0, (n, k) -> if member(t, k) { n + 1 } else { n }) }
//
// Rules applied: Tree is recursive (L4): a pointer to a struct, Leaf is
// nil, Node needs no tag. < and > at Int are the Prelude's default Ord
// methods for the known instance Ord<Int>: direct calls of Ord_Int_lt and
// Ord_Int_gt (rule D2), which call the class default with the instance's
// dictionary and so go through Ord.compare and an Ordering (that is what
// the current Prelude source says). member's self tail calls are a loop.
package dev

import (
	"kelpbench/kelprt"
	"kelpbench/std"
)

type Tree struct {
	Node_0 *Tree
	Node_1 int64
	Node_2 *Tree
}

func V_insert(t *Tree, k int64) *Tree {
	if t == nil {
		return &Tree{Node_0: nil, Node_1: k, Node_2: nil}
	}
	l, x, r := t.Node_0, t.Node_1, t.Node_2
	if std.Ord_Int_lt(k, x) {
		return &Tree{Node_0: V_insert(l, k), Node_1: x, Node_2: r}
	} else if std.Ord_Int_gt(k, x) {
		return &Tree{Node_0: l, Node_1: x, Node_2: V_insert(r, k)}
	}
	return t
}

func V_member(t *Tree, k int64) bool {
	for {
		if t == nil {
			return false
		}
		l, x, r := t.Node_0, t.Node_1, t.Node_2
		if std.Ord_Int_lt(k, x) {
			t = l
			continue
		} else if std.Ord_Int_gt(k, x) {
			t = r
			continue
		}
		return true
	}
}

func V_build(keys []int64) *Tree {
	return kelprt.ArrayFold(nil, keys, (*Tree)(nil), func(_ *kelprt.Ctx, t *Tree, k int64) *Tree { return V_insert(t, k) })
}

func V_count(t *Tree, keys []int64) int64 {
	return kelprt.ArrayFold(nil, keys, int64(0), func(_ *kelprt.Ctx, n int64, k int64) int64 {
		if V_member(t, k) {
			return std.Num_Int_add(n, 1)
		}
		return n
	})
}
