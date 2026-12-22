# Collections

How `Map`, `Set`, `SortedMap` and `SortedSet` work, and what the optimizer may
do with them (SPEC.md section 10, "Performance requirements", and section 16).

## The array under `Map`

`Std.Map` is Kelp code on one native type that only this module sees,
`_Cells<a>`: an array of fixed length in which one value can be replaced
without copying the rest. In Go it is `*rt.Cells[A]` (`rt/cells.go`), with nil
for length 0.

It is either **flat**, a Go slice, or a **tree** of leaves of 16 values under
branches of 32. Functions that make a whole array make it flat. Replacing a
value (`_set`) copies one leaf and the branches above it. A flat array of up
to 32 values is copied whole; a longer one first gets a tree whose leaves are
parts of the slice, without copying it. That tree is kept in the array, so it is
made once however many versions are derived.

## `Map`

```
opaque type Map<k, v>(Int length, Int used, _Cells<Int> slots, _Cells<_Entry<k, v>> entries)
```

- `entries` holds the pairs in the order of insertion. Removing one leaves
  `_Gone` in its place. `used` counts the places taken, `length` the entries.
- `slots` is a hash table with linear probing, at most three quarters full. A
  slot holds a position in `entries` and 32 bits of the hash, so that most
  other keys are passed over without being looked at, and a table grows
  without hashing any key again.
- Keys are compared and hashed in Kelp. Natives get no class dictionary; the
  ones that need to compare take a function.
- When no place is left, the map is rebuilt without its gaps and with room for
  at least half as many entries again. When three quarters of the places are
  gaps, a removal packs the map first.

A rebuild takes time in proportion to the map, which is constant on average for
one line of versions. For many versions made from *one* full map it would not
be: each would rebuild. `_remember` keeps the rebuilt map in the array it was
made from, so all of them share it.

Every process hashes with its own random seed. It cannot be observed: iteration
is in insertion order, and equality, `Hash` and `Show` do not depend on it.

`Set<a>` is a `Map<a, ()>`; the values take no space.

## `SortedMap`

A binary search tree balanced by size, written in Kelp: of two neighbouring
subtrees neither is more than three times as large as the other. `slice` and
`++` cut and join trees and share what they can. `fromArray` sorts and builds in
one pass. `SortedSet<a>` is a `SortedMap<a, ()>`.

## In place, for the optimizer

Development builds never change a value in place. A release build may where a
map is not shared. `insert`, `remove` and `update` need no second version for
this; they are compiled again with other natives, for a map that is *owned*:
the caller proves that no reference to it is used after the call.

| Native | For an owned array |
|---|---|
| `_set(cells, i, x)` | `cells.SetOwned(i, x)` |
| `_occupy(slots, slot, hash, position)` | `rt.N_Std_Map__occupyOwned(...)` |
| `_remember(cells, compute)` | `compute()`: the full map is given up, so nobody else will ask |

The rules:

1. **What is owned.** A map is owned if its `slots` and `entries` are: taking an
   owned `Map` apart gives owned fields, and building one from owned fields
   gives an owned map. The results of `_none`, `_cells`, `_grow`, `_reindex`,
   `_pack`, `_change` and the first part of `_distinct` are new and so owned,
   as is what `SetOwned` returns. What `_remember` returns is not.
2. **When ownership ends.** When the map is stored, captured by a function,
   returned to an unknown caller, or used twice. Reading (`_get`, `_probe`,
   `_position`, `_fold`, `_list`, `_capacity`) does not end it.
3. **`_set` on a shared array gives an owned one.** The result shares leaves
   with the old version, but `SetOwned` sees that by itself: an array that ever
   gave a tree to another version is not changed in place. So the analysis
   follows references to the array only, never parts of it.
4. **Order.** `SetOwned` changes its argument, so a read of the old array must
   not move behind it. In `_put`, `_keyAt(map, position, key)` is read before
   `_set` on the same `entries`.
5. **A fold.** `Foldable.fold(items, start, (map, item) -> Map.insert(map, ...))`
   keeps ownership from round to round when `start` is owned, the function uses
   `map` once and the fold is compiled as a loop.

`SetOwned` in a tree copies a path like `_set` until that has cost about as much
as the whole array, then makes it flat once and changes it in place from there
on. So one insertion into a map taken from a shared one stays cheap, and a
million become as fast as in a new map.

`BenchmarkMapBuild/*/owned` in `internal/emit/testdata/bench/harness.go.txt` is
the Go this should give, written by hand; `doc/measurements.md` has its times.
A `SortedMap` allocates one node per level for each change and has no form in
place.
