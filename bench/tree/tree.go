// Package tree benchmarks a persistent binary search tree: insert 100,000
// keys, then look up 100,000 keys. See dev/ for the Kelp program.
package tree

type node struct {
	left, right *node
	key         int32
}

// Insert is the idiomatic Go version of a persistent (path-copying) insert.
func Insert(t *node, k int32) *node {
	switch {
	case t == nil:
		return &node{key: k}
	case k < t.key:
		return &node{left: Insert(t.left, k), right: t.right, key: t.key}
	case k > t.key:
		return &node{left: t.left, right: Insert(t.right, k), key: t.key}
	}
	return t
}

func Member(t *node, k int32) bool {
	for t != nil {
		switch {
		case k < t.key:
			t = t.left
		case k > t.key:
			t = t.right
		default:
			return true
		}
	}
	return false
}

// Workload builds the tree and counts members.
func Workload(ins, look []int32) int32 {
	var t *node
	for _, k := range ins {
		t = Insert(t, k)
	}
	var n int32
	for _, k := range look {
		if Member(t, k) {
			n++
		}
	}
	return n
}

// Keys returns n pseudo-random keys.
func Keys(n int, seed uint32) []int32 {
	out := make([]int32, n)
	x := seed
	for i := range out {
		x = x*1664525 + 1013904223
		out[i] = int32(x >> 12)
	}
	return out
}
