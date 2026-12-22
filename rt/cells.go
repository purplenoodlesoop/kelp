package rt

import (
	"math/bits"
	"math/rand/v2"
	"reflect"
	"slices"
	"sync/atomic"
	"unsafe"
)

// Cells is the array under Map and Set: a fixed number of values, of which
// one can be replaced without copying the rest. The Kelp type is
// Std.Map._Cells<a>, whose Go form is *Cells[A]; nil has length 0.
//
// It has two forms. A flat one is a Go slice, made in one piece by the
// functions that build a whole array. A tree has leaves of leafSize values
// under branches of branchSize children; replacing a value copies one leaf
// and the branches above it and shares the rest. The first replacement in a
// long flat array gives it a tree whose leaves are parts of the slice, kept in
// root so that it is made once however many versions follow.
//
// A value of Cells never changes, except through SetOwned.
type Cells[A any] struct {
	flat []A // nil in a tree
	n    int
	root atomic.Pointer[branch]
	// memo is the result of _remember.
	memo atomic.Pointer[any]
	// debt counts what owned replacements in a tree have cost, see SetOwned.
	debt int
}

const (
	leafBits   = 4
	leafSize   = 1 << leafBits
	branchBits = 5
	branchSize = 1 << branchBits
	// A flat array up to this length is copied whole. Longer ones have a
	// length that is a multiple of leafSize.
	smallCells = 32
)

// branch holds *branch, or *[leafSize]A on the lowest level.
type branch [branchSize]unsafe.Pointer

func flatCells[A any](xs []A) *Cells[A] { return &Cells[A]{flat: xs, n: len(xs)} }

func (c *Cells[A]) len() int {
	if c == nil {
		return 0
	}
	return c.n
}

// topShift is the shift that selects a child of the root.
func topShift(n int) uint {
	levels := max(1, (bits.Len(uint((n-1)>>leafBits))+branchBits-1)/branchBits)
	return uint(leafBits + branchBits*(levels-1))
}

func (c *Cells[A]) get(i int) A {
	if c.flat != nil {
		return c.flat[i]
	}
	return c.leaf(i)[i&(leafSize-1)]
}

// leaf returns the leaf of a tree that holds i.
func (c *Cells[A]) leaf(i int) *[leafSize]A {
	b := c.root.Load()
	for s := topShift(c.n); s > leafBits; s -= branchBits {
		b = (*branch)(b[i>>s&(branchSize-1)])
	}
	return (*[leafSize]A)(b[i>>leafBits&(branchSize-1)])
}

// tree returns the root of c's tree, making it for a flat array.
func (c *Cells[A]) tree() *branch {
	if r := c.root.Load(); r != nil {
		return r
	}
	level := make([]unsafe.Pointer, 0, c.n>>leafBits)
	for i := 0; i < c.n; i += leafSize {
		level = append(level, unsafe.Pointer((*[leafSize]A)(c.flat[i:i+leafSize])))
	}
	for {
		var up []unsafe.Pointer
		for len(level) > 0 {
			b := new(branch)
			level = level[copy(b[:], level):]
			up = append(up, unsafe.Pointer(b))
		}
		if len(up) == 1 {
			// Another task may have been faster; its tree is as good.
			c.root.CompareAndSwap(nil, (*branch)(up[0]))
			return c.root.Load()
		}
		level = up
	}
}

// set returns c with one value replaced.
func (c *Cells[A]) set(i int, x A) *Cells[A] {
	if c.flat != nil && c.n <= smallCells {
		xs := slices.Clone(c.flat)
		xs[i] = x
		return flatCells(xs)
	}
	out := &Cells[A]{n: c.n}
	root := *c.tree()
	b := &root
	for s := topShift(c.n); s > leafBits; s -= branchBits {
		child := &b[i>>s&(branchSize-1)]
		next := *(*branch)(*child)
		*child = unsafe.Pointer(&next)
		b = &next
	}
	child := &b[i>>leafBits&(branchSize-1)]
	leaf := *(*[leafSize]A)(*child)
	leaf[i&(leafSize-1)] = x
	*child = unsafe.Pointer(&leaf)
	out.root.Store(&root)
	return out
}

// SetOwned is set for an array that nothing else can reach any more: it may
// change c and return it. The caller proves that no other reference to this
// *Cells is used afterwards; versions that share parts with it are no obstacle,
// because sharing is recorded in root. See doc/collections.md.
//
// A tree is changed by copying like in set until that has cost about as much
// as making it flat again, so neither one replacement in a large shared map
// nor a million are slow.
func (c *Cells[A]) SetOwned(i int, x A) *Cells[A] {
	if c.flat != nil && c.root.Load() == nil {
		c.flat[i] = x
		c.memo.Store(nil)
		return c
	}
	if c.debt += leafSize; c.debt < c.n {
		out := c.set(i, x)
		out.debt = c.debt
		return out
	}
	out := flatCells(c.copy(c.n, c.n))
	out.flat[i] = x
	return out
}

// copy returns the first count values in a new slice of length n.
func (c *Cells[A]) copy(count, n int) []A {
	xs := make([]A, n)
	at := 0
	c.parts(count, func(part []A) bool {
		at += copy(xs[at:], part)
		return true
	})
	return xs
}

// parts calls f with the first count values, a stretch at a time, until it
// returns false.
func (c *Cells[A]) parts(count int, f func([]A) bool) {
	if count == 0 {
		return
	}
	if c.flat != nil {
		f(c.flat[:count])
		return
	}
	for i := 0; i < count; i += leafSize {
		if !f(c.leaf(i)[:min(leafSize, count-i)]) {
			return
		}
	}
}

// MapCells converts every value; the emitter uses it at the boundary of
// higher-kinded code.
func MapCells[A, B any](c *Cells[A], f func(A) B) *Cells[B] {
	if c == nil {
		return nil
	}
	return flatCells(MapSlice(c.copy(c.n, c.n), f))
}

// cellsForm lets reshape and Show work on Cells of any type.
type cellsForm interface {
	at(i int) any
	size() int
	fill(from cellsForm)
}

var cellsType = reflect.TypeFor[cellsForm]()

func (c *Cells[A]) at(i int) any { return c.get(i) }
func (c *Cells[A]) size() int    { return c.len() }
func (c *Cells[A]) fill(from cellsForm) {
	c.n = from.size()
	c.flat = make([]A, c.n)
	for i := range c.flat {
		c.flat[i] = Unbox[A](from.at(i))
	}
}

// ---------------------------------------------------------------------------
// Natives of Std.Map: arrays of any value

func N_Std_Map__none[A any]() *Cells[A]            { return nil }
func N_Std_Map__capacity[A any](c *Cells[A]) int64 { return int64(c.len()) }
func N_Std_Map__get[A any](c *Cells[A], i int64) A { return c.get(int(i)) }
func N_Std_Map__item[A any](xs []A, i int64) A     { return xs[i] }

func N_Std_Map__set[A any](c *Cells[A], i int64, x A) *Cells[A] { return c.set(int(i), x) }

func N_Std_Map__cells[A any](xs []A, capacity int64) *Cells[A] {
	out := make([]A, capacity)
	copy(out, xs)
	return flatCells(out)
}

// N_Std_Map__remember computes something from c once. Two tasks may both
// compute it; they get the same result.
func N_Std_Map__remember[A, P any](c *Cells[A], compute func() P) P {
	if c == nil {
		return compute()
	}
	if m := c.memo.Load(); m != nil {
		return Unbox[P](*m)
	}
	var v any = compute()
	if !c.memo.CompareAndSwap(nil, &v) {
		v = *c.memo.Load()
	}
	return Unbox[P](v)
}

func N_Std_Map__fold[A, B any](ctx *Ctx, c *Cells[A], count int64, init B, step func(*Ctx, B, A) B) B {
	c.parts(int(count), func(part []A) bool {
		for _, x := range part {
			init = step(ctx, init, x)
		}
		return true
	})
	return init
}

func N_Std_Map__change[A, B any](ctx *Ctx, c *Cells[A], count int64, change func(*Ctx, A) B) *Cells[B] {
	if c == nil {
		return nil
	}
	out := make([]B, 0, c.n)
	c.parts(int(count), func(part []A) bool {
		for _, x := range part {
			out = append(out, change(ctx, x))
		}
		return true
	})
	return flatCells(out[:c.n])
}

func N_Std_Map__list[A, B any](c *Cells[A], count, kept int64, keep func(A) bool, value func(A) B) []B {
	out := make([]B, 0, kept)
	c.parts(int(count), func(part []A) bool {
		for _, x := range part {
			if keep(x) {
				out = append(out, value(x))
			}
		}
		return true
	})
	return out
}

func N_Std_Map__pack[A any](c *Cells[A], count, capacity int64, keep func(A) bool) *Cells[A] {
	out := make([]A, 0, capacity)
	c.parts(int(count), func(part []A) bool {
		for _, x := range part {
			if keep(x) {
				out = append(out, x)
			}
		}
		return true
	})
	return flatCells(out[:capacity])
}

// ---------------------------------------------------------------------------
// Natives of Std.Map: the slots of a hash table
//
// Slots are Cells of int64 whose number is a power of two, at most three
// quarters in use. An empty slot is 0. Another holds the position of an entry
// plus one in its low half and 32 bits of the entry's hash in its high half:
// enough to pass over most other entries without looking at their keys, and
// to find the entry's place in a larger table without its key. An entry is at
// the first free slot from the one its hash names.

const (
	minSlots = 8
	posMask  = 1<<32 - 1
)

// hashSeed makes the hashes of the collections differ between processes, so that
// nobody can prepare keys that collide. Programs cannot see it: iteration is
// in insertion order.
var hashSeed = rand.Int64()

func N_Std_Map__seed() int64 { return hashSeed }

func packSlot(hash int64, pos int) int64 { return int64(uint64(uint32(hash))<<32 | uint64(pos+1)) }

// room is the number of entries that slots of this number may hold.
func room(slots int) int { return slots / 4 * 3 }

// slotsFor is the number of slots with room for more than count entries.
func slotsFor(count int) int {
	n := minSlots
	for room(n) <= count {
		n *= 2
	}
	return n
}

func N_Std_Map__slotsFor(count int64) int64 { return int64(slotsFor(int(count))) }

// probe returns the first slot from i that is empty or whose hash matches.
func probe(c *Cells[int64], hash uint32, i int) int {
	if xs := c.flat; xs != nil {
		mask := len(xs) - 1
		for i &= mask; ; i = (i + 1) & mask {
			if s := xs[i]; s == 0 || uint32(uint64(s)>>32) == hash {
				return i
			}
		}
	}
	mask := c.n - 1
	i &= mask
	leaf, base := c.leaf(i), i&^(leafSize-1)
	for {
		if s := leaf[i-base]; s == 0 || uint32(uint64(s)>>32) == hash {
			return i
		}
		if i = (i + 1) & mask; i&^(leafSize-1) != base {
			leaf, base = c.leaf(i), i&^(leafSize-1)
		}
	}
}

func N_Std_Map__probe(slots *Cells[int64], hash int64) int64 {
	if slots == nil {
		return -1
	}
	// Mostly the first slot is the one; this much Go inlines.
	if i := int(uint32(hash)) & (slots.n - 1); slots.flat != nil {
		if s := slots.flat[i]; uint32(uint64(s)>>32) == uint32(hash) {
			return int64(i)
		}
	}
	return int64(probe(slots, uint32(hash), int(uint32(hash))))
}

func N_Std_Map__probeAfter(slots *Cells[int64], hash, slot int64) int64 {
	return int64(probe(slots, uint32(hash), int(slot)+1))
}

func N_Std_Map__position(slots *Cells[int64], slot int64) int64 {
	if slot < 0 {
		return -1
	}
	return slots.get(int(slot))&posMask - 1
}

func N_Std_Map__occupy(slots *Cells[int64], slot, hash, pos int64) *Cells[int64] {
	return slots.set(int(slot), packSlot(hash, int(pos)))
}

// N_Owned_Map__occupy is _occupy as the optimizer calls it, see SetOwned.
func N_Owned_Map__occupy(slots *Cells[int64], slot, hash, pos int64) *Cells[int64] {
	return slots.SetOwned(int(slot), packSlot(hash, int(pos)))
}

// place puts a used slot into the first free one of its place.
func place(slots []int64, s int64) {
	mask := len(slots) - 1
	i := int(uint32(uint64(s)>>32)) & mask
	for slots[i] != 0 {
		i = (i + 1) & mask
	}
	slots[i] = s
}

// N_Std_Map__reindex makes a table of n slots for the entries that _pack
// keeps, at their new positions.
func N_Std_Map__reindex[A any](slots *Cells[int64], n int64, entries *Cells[A], count int64, keep func(A) bool) *Cells[int64] {
	out := make([]int64, n)
	if slots == nil {
		return flatCells(out)
	}
	moved := make([]uint32, count) // the new position plus one, 0 when dropped
	at, next := 0, uint32(0)
	entries.parts(int(count), func(part []A) bool {
		for _, x := range part {
			if keep(x) {
				next++
				moved[at] = next
			}
			at++
		}
		return true
	})
	slots.parts(slots.n, func(part []int64) bool {
		for _, s := range part {
			if s != 0 && moved[s&posMask-1] != 0 {
				place(out, s&^posMask|int64(moved[s&posMask-1]))
			}
		}
		return true
	})
	return flatCells(out)
}

// N_Std_Map__grow is _reindex when every entry stays where it is.
func N_Std_Map__grow(slots *Cells[int64], n int64) *Cells[int64] {
	out := make([]int64, n)
	if slots != nil {
		slots.parts(slots.n, func(part []int64) bool {
			for _, s := range part {
				if s != 0 {
					place(out, s)
				}
			}
			return true
		})
	}
	return flatCells(out)
}

// N_Std_Map__distinct makes a table of the different keys, numbered in the
// order they first occur. It returns the slots, the number of each key, and
// where each number occurs first and last.
func N_Std_Map__distinct[K any](keys []K, hash func(K) int64, same func(K, K) bool) struct {
	F0 *Cells[int64]
	F1 []int64
	F2 []struct {
		F0 int64
		F1 int64
	}
} {
	type ends = struct {
		F0 int64
		F1 int64
	}
	slots := make([]int64, minSlots)
	numbers := make([]int64, len(keys))
	found := make([]ends, 0, len(keys))
	for at, key := range keys {
		h := hash(key)
		mask := len(slots) - 1
		i, number := int(uint32(h))&mask, -1
		for ; slots[i] != 0; i = (i + 1) & mask {
			s := slots[i]
			if n := int(s&posMask) - 1; uint32(uint64(s)>>32) == uint32(h) && same(keys[found[n].F0], key) {
				number = n
				break
			}
		}
		if number < 0 {
			number = len(found)
			found = append(found, ends{int64(at), int64(at)})
			if len(found) > room(len(slots)) {
				larger := make([]int64, 2*len(slots))
				for _, s := range slots {
					if s != 0 {
						place(larger, s)
					}
				}
				slots = larger
				place(slots, packSlot(h, number))
			} else {
				slots[i] = packSlot(h, number)
			}
		}
		found[number].F1 = int64(at)
		numbers[at] = int64(number)
	}
	return struct {
		F0 *Cells[int64]
		F1 []int64
		F2 []struct {
			F0 int64
			F1 int64
		}
	}{flatCells(slots), numbers, found}
}

// N_Std_Map__gather splits the items into count groups by their numbers. The
// groups share one array.
func N_Std_Map__gather[A any](xs []A, numbers []int64, count int64) [][]A {
	ends := make([]int, count+1)
	for _, n := range numbers {
		ends[n+1]++
	}
	for i := range count {
		ends[i+1] += ends[i]
	}
	all, next := make([]A, len(xs)), slices.Clone(ends)
	for i, x := range xs {
		n := numbers[i]
		all[next[n]] = x
		next[n]++
	}
	out := make([][]A, count)
	for i := range out {
		out[i] = all[ends[i]:ends[i+1]:ends[i+1]]
	}
	return out
}
