# Proposals

Ideas that are sound and not on the plan. Each says what it would give, what it
would cost, and what to do without it.

## Opening a closed list of effects where it is used

**Decided later** (2026-12-23), by the coordinator: it adds something new to the
type system, with a promise in every module's interface, while there is a way to
write it.

`Array<Route<[Sites]>>` is refused where more effects than `Sites` are in scope,
although its functions would run there.

```
Array<Route<[Sites]>> routes() { ... }          // allows exactly Sites
Array<Route<[Sites, r]>> routes() { ... }       // fits anywhere Sites is there
```

**The rule.** When a named function or constant is used, a closed list of effects
in its type is opened if it stands where the value only produces something that
runs: `routes()` then has the type `Array<Route<[Sites, t]>>` for a fresh `t`,
which is empty when nothing asks for more.

- It is sound, because a function that needs only `Sites` never performs another
  effect, whatever else is there. Writing `() -> route.answer()` around each
  function is accepted today and does the same, so nothing at run time changes.
- It holds only where the effects belong to functions that are handed out. A type
  that takes in a function with them, `Int fn(Int fn[r]() f)`, must stay as it is.
  So the checker has to work out for every type parameter how it is used, and keep
  that in the interface of the module.
- `Chan`, `State` and Go's types stay as they are, since they are read and written.

**What it costs.** For an opaque type, how a parameter is used becomes part of what
the module promises, so a change of a private field could break a user. Rows are not
in Go's types, so generated code should not change; that is untested.

**Without it.** Leave the list open, `Route<[Sites, r]>`. The error says so. A
constant cannot have such a type; make it a function.

## From the HTTP service, 2026-12-23

- A `Bytes` is copied once on its way to a Go writer; a writer may not change what it gets, so the copy could go where the runtime can rely on that.
- A request that goes through an owner task allocates 2.8 times as often as in plain Go, in many small places; `Chan.select` through reflection is one of them.
- `Lib.Http` makes a map of the headers of every request, also when the route looks at none.

## From the review of all Kelp code, 2026-12-23

- E0200 for a module that is not imported offers the fix "write Time.fromUnix", which is what is written: the fix is the import line.
- A pattern as a parameter of a top-level function (E0119) makes other files report false errors about the number of arguments.
- E0134 for `((Int cents, Int count)) -> ...` could say to write `((Int, Int) pair) -> ...`.

## From the cut of Lib.Rpc, 2026-12-23

- `Lib.Rpc.Client` takes the check of a pinned certificate from `Lib.Internal.Trust`, as `Lib.Http` does, so that there is one copy.
