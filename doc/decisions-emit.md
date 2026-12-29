# Emitter and runtime decisions

Choices made in `internal/emit` and `rt/` that SPEC.md, `architecture.md`,
`typed-representation.md` and `decisions.md` leave open, with the reason. The
emitter engineer owns this file. It describes the code as it is written without the
optimizer; what that changes is in "The optimizer" and "The optimizer and other
goroutines".

## Representation

- Anonymous records and tuples are unnamed Go structs (`struct{ F_age int64; F_name string }`, `struct{ F0 A; F1 B }`), records with their fields sorted by name. The design has a shared package of generic record structs; unnamed structs are one type in every package without generating anything, and are as fast.
- A declared type is a Go type `A_<Name>` of its module: a small integer when no variant has fields, a struct by value up to 64 bytes, a pointer to a struct when it is larger or recursive. A type with one variant has fields `F_<name>`; one with several has `Tag` and `<Variant>_<name>`. An unnamed field has its position for a name.
- Whether a type is too large is decided for the types it holds first. A field of a type variable counts 16 bytes, so the layout is that of the declaration and every module computes the same one.
- In a pointer layout, a single variant without fields is `nil`; several are shared static values, or allocated when the type is generic, since Go has no generic variables.
- `()` is `struct{}` everywhere, also as a result: it costs nothing and generic code needs a value. The design drops it from results and parameters.
- `Char` is `rt.Char`, a defined type over `int32`, so that `rt.Show` and `rt.Equal` can tell a character from an `Int32`. A Go `[]rune`, `*rune` or map of runes is seen as one of `rt.Char` through `rt.Cast`, without copying; characters inside are not checked to be valid.
- A Go named number type uses the functions of its underlying type's instances with Go conversions around them, and a dictionary converted by `DC_<Class>`.
- `Never` is the empty struct type `rt.Never`; no code builds one.
- A function value takes a `*rt.Ctx` first only when its type has a row variable or an effect with a handler. A pure function, or one that needs only `Go`, is a plain Go function, so most callbacks cross to Go as they are.
- Such a context holds typed handlers and finds them by effect and by the text of the Kelp types the effect is for (`"Std.Prelude.Array(Std.Prelude.String)"`), never by Go type: `Array<String>` and `Go.Slice<String>` are one Go type and two effects. The text is a constant where the types are known. A generic function receives the text of a type variable as a hidden string, after its dictionaries, when the variable occurs in an effect label anywhere in its type, declared types and required classes included, or under a higher-kinded variable (`internal/emit/keys.go`). The design gives a function value one hidden parameter per effect instead; then its Go type would change with every instantiation of its row and need a wrapper at each. A handler is looked up at most once per call of the value.
- A dictionary is a pointer to a struct of typed fields: `S<i>` for superclasses, `M<i>` for methods. A method that needs no conversion is the instance's method function itself.
- A constant is computed on first use (`rt.Lazy`); a generic one on every use.

## Boxing

- What Go generics cannot express is boxed as `any` and converted where typed code meets it: applications of a higher-kinded variable, the own type variables of methods in dictionaries and of operations in handlers, and erased variables (next).
- Go rejects declarations whose instantiations grow without end, as in a function that calls itself at `(a, a)` or `type Nested<a> = Flat(a) | Deeper(Nested<(a, a)>)`. The type variables on such a cycle are erased: they have no Go type parameter. A function with erased variables is `E_<name>`, and the public `V_<name>` around it has the usual signature, so other modules need not know. For types the choice follows from the declaration.
- Conversions are generated code: `B_<Type>` converts a declared type's arguments, `DC_<Class>` the type a dictionary is for. Two pieces of code can box one value differently (a pair as two `any`s or two `int64`s); `rt.Unbox` accepts every form, with reflection only when the form differs. `rt.Equal` and `rt.Show` do not depend on the form.
- A lambda or a named function written where a boxed or context-taking form is expected is compiled in that form directly, without a wrapper.

## Effects

- A top-level function takes a typed handler per effect of its row, then a `*rt.Ctx` for its row variable, then its dictionaries. An operation is a call of the handler's field.
- The handler an operation reaches is chosen at compile time by effect and type arguments, innermost first; only function values look it up at run time.
- A row variable of the callee gets a context with the handlers of its own effects only: those that the row argument names, taken from the nearest in scope after the callee's named effects have theirs, on top of what this function's own row variable stands for (`ctxFor`). Handlers of the same function are simply not pushed. Those that came inside a context (the lambda of a `runState`, an operation's arm) are taken out with `rt.Without`, which rebuilds the links in front of them; a crossing remembers what is left, so that a lambda called for every item finds the handlers rebound before. The alternative, a link that says how many handlers to skip, grows with every task that starts its successor. Handlers whose types can have the same text at run time, `State<s>` and `State<Int>`, are handed over in the order of the row, and the second is looked up past the first.
- `Go` has no handler and appears in no Go type. The handler of `Async` is `*rt.H_Async`, passed like any other.
- A match whose arms never abort runs its computation in a function called by `rt.Within`, which costs nothing in a program without tasks. Otherwise `rt.Handle` runs it and recovers only when its own `rt.Frame` was aborted to, so every other panic keeps its stack; a panic it has to raise again keeps its location and stack as an `*rt.Crashed`.
- The result arms run after `rt.Handle` has returned, where the match is written.
- `State` is a plain variable until its handler crosses to another goroutine (below); then its operations are replaced by ones on an atomic pointer. The optimizer puts a `State` whose handler is known in a cell of its own, which nothing makes atomic. It does so only when the finished module uses the cell in no function value and no handler arm but in the function that made it and in those it is passed to; otherwise that one `State` stays the native one (`internal/opt/cells.go`). The rule looks at the result and not at what the optimizer means to do, so a way to reach a `State` that nobody thought of falls on the safe side.

## Concurrency

- `*rt.H_Async` holds two things: the scope that new tasks go to, and the cancellation of the code that has it. A task is a goroutine that belongs to a scope (`rt/scope.go`), and every scope is a Go context (`rt/life.go`), its own and not one of the package `context`: it is linked into the scope around it, so that opening one is a single allocation, it has a channel only once somebody waits for its end, and a check for cancellation reads one word. Go's own contexts work below and above it. `context.Cause` knows only those, so Go code that asks for the cause of a scope's end gets `context.Canceled`; the runtime asks `causeOf`, which finds the scope that a context of Go was made from. That matters where a scope follows such a context, as in `Task.withContext`: it may hear of the end from Go before it hears from the scope around it, and `Task.timeout` has to recognize its own time limit either way. Cancellation, an abort, a failed assertion and a crash are panics; a scope keeps the first one of its tasks, waits, and raises it again where the scope was opened.
- A handler that is used by another goroutine, or in another scope, is rebound first: a copy checks, before each operation, for the cancellation of its user and whether its match has finished, and its arms run over outer handlers that are rebound in turn. So a time limit reaches a Go call in the arm of a handler installed outside it, and a release performs its operations uncancelled, although neither the arm nor the operation says so. "Handlers that cross", below, says when that happens.
- The arms of a handler refer to outer handlers through parameters of a small function that makes the handler, which is how it can be made again.
- All of this is behind `rt.Tasks`, which is set when `main` or a test requires `Async` or a module passes Go a function that performs effects. In other programs a handler has one unused field.
- Checks are written where `Async` is in scope: at the start of a function or lambda that requires it and of every round of its loops, before an operation and a Go call, and where a Go call returned an error, which then ends the task instead of failing. A local function that is only called where it is written checks too, without requiring `Async` (`confined.go`). The optimizer puts the code of functions into others and leaves that as it was: a Go call, a local function and an arm of a function that does not require `Async` are marked (`Calm` in `internal/core`), and nothing ends there. Release builds did not do so until they went. A task cancelled between two Go calls of such a function then ended with what the first had opened, and nobody closed it.
- An abort carries its value in the panic when there are tasks, because several may abort to one match and all but the first are dropped.
- `using`, `runState` and the functions of `Std.Task` are natives. Those that build an `Option` or a `Result` take the constructors as arguments, since the runtime cannot name types declared in Kelp.
- The types of `Std.Task` and `Std.Chan` are declared by the compiler. `Chan<a>`, `Chan.Receive<a>` and `Chan.Send<a>` are Go's channel types, so they cross as they are, also inside a slice or a struct.
- A channel cannot be converted to another element type. Where code knows only part of the type (Boxing, above) it is carried under the wrong Go type, its real one is written down while the channel exists, and channel operations look it up (`rt/chan.go`).
- A send that meets a close returns `False` by recovering Go's panic. Go's race detector reports such a pair, so a build with it closes a channel only when the sends under way have left (`rt/chan_race.go`).
- `Task.timeout` does not put its deadline into the Go context: a Go function could then fail by itself just before the time is up, and the result would be a matter of chance.
- `Time.timeout` cannot know which clock is handled, and an operation of `Clock` for it would have to be written in every handler that a test has of its own (`rt/limit.go`). So it asks the clock when the time has gone by outside, which is once for the system's, and when `runClockFrom` moves its clock. That happens on the goroutine that moves it, before its sleep returns, so what a test sees does not depend on scheduling. When the system's clock is set meanwhile, the difference is taken off, and the limit is that of `Task.timeout`.
- A function passed to Go that performs effects is called through `rt.FromGo`. One that may fail has a single handler of `Fail<Go.Error>` for all its calls (`rt.CrossFailing`), and the error travels in the panic, so that a call allocates nothing. This is right because a function value takes its handlers from its caller: what a call runs raises to that call. A function that performs none crosses as it is.
- Standard input is read in the background. A reader that is cancelled leaves what arrives for the next one.
- A test that requires `Async` is cancelled when its time is up and has five seconds to clean up before it is abandoned.
- A package-level `init` sets `rt.Tasks`, so it is decided before `main` runs.

## The optimizer

- `internal/opt` goes from core to core, one module at a time (`module.go`): specialization, reduction (functions and handlers that are known are followed to their calls; small functions are inlined), fusion inside reduction, in-place update, and joined strings. `KELP_VERIFY=1` checks the types after every pass; the tests set it.
- **What the modules below publish** (`Publish`) is their code as it was checked, not as it was optimized: a handler is followed into it anew. These are the functions with type variables or constraints and those that take functions or handlers; those of up to 25 nodes; those of up to 200 that only look at values and work with numbers (`straight`), whose call counts where they run for every packet or character; those that can return what they are given in a changed form (`changing.go`); and private functions that one of these alone calls. Constants are worked out once, in their module.
- What a module follows into this code becomes copies of its own, `Std_Map_insert#1` for instance. Everything else is called in the other package, in the form that its scheme alone gives it (`border`), so nobody has to know how another module was optimized. All that a module exports keeps that form, and so do private functions that code elsewhere names.
- **In-place updates across modules.** Whether an argument may be changed is known at the call, and what a function does with it in the function, so a module copies the functions that can return a value they are given in a changed form, whatever their size. Without that every call of `LedgerBook.post` in the benchmark `Ledger` would copy a map.
- **A limit on the work for one module**, twice the nodes of its code and of what it takes (`moduleSteps`). The tests of a server hold the whole server under known handlers many times over; followed without a limit, 26,000 nodes became 1.67 million, and Go's compiler took 14 GB for one such module. A module that reaches the limit is made again with functions of up to 25 nodes followed, and those that change what they are given; the rest it calls.
- Fusion (`fusion.go`) remembers what `map`, `filter`, `filterMap`, `flatMap` and the library's own `_build` make as a source with stages, and writes the stages into the loop that uses the array. It needs pure functions and one use. Stages run item by item then, so at most one of them may crash or not end (`total.go`), and that one only right before a use that cannot do either. Everything else makes the array where it was written, in one loop for all stages.
- Totality is judged from the source: a function that calls itself does not count, nor does a division by a number that is not a literal.
- In-place update (`unique.go`) follows the storage of arrays through variables, fields, variants and calls. A function that is given arrays it may change has a second version for that, at most eight. For every step the pass knows what is used later. These sets are rows of bits over the numbered variables of the function, and one analysis serves every round, as the code changes only in the last. As maps, copied at each step, they took minutes in functions with thousands of arrays; `TestInPlaceLongFunction` holds the memory to a bound. `map` with items of one type writes into its own array when nobody else uses it.
- `a ++ b ++ c` is one operation of Go, which allocates once, and the digits of an `Int` in it are written on the stack (`strings.go`).
- A record that is large enough to be behind a pointer is followed like an array: an update changes it when nobody uses the old one afterwards, instead of allocating another.
- What a `State` in a cell holds is followed too, so `State.update((s) -> S(...s, map = Map.insert(s.map, k, v)))` allocates neither a map nor a record, also when the new part is worked out before the update.
- What the pass does not follow, and so copies as before: arrays inside arrays and maps, a `State` that several tasks share, and what is taken out of a function value. `getOr(Array.set(xs, i, x), xs)` copies too, because `xs` is named again after the change.
- Locations in the library (`$std`, `$lib`, `$pkg`) become that of the call in the program when the function is inlined, since a crash is reported at the innermost line of the program.
- A call of a native that is one operator of Go, such as `_intAdd` or `_byteAt`, is printed as that operator (`internal/emit/natives.go`). Go inlines such a call, but not in a closure that it copied when it inlined the function around it, and most arms of handlers are such copies. What a native is, is read from the runtime's own source, so no second list can differ from it. It stays a call where Go would compute with constants alone, which it refuses when they overflow. A division or an index gets a statement of its own, with the place it had as a call, since Go does not say when it runs those between the calls of an expression.

## The optimizer and other goroutines

The optimizer replaces some shared things by unsynchronised ones. Each of
these is safe only while no other goroutine can reach it, for this reason:

- **A `State` in a cell** (`runState` in `internal/opt/library.go`). The only mutable thing that code of the program can name, and so the only one that needs a check of its own: `internal/opt/cells.go`, for each `State` by itself. Nobody knows what the program around a module does, so a cell may be used only by the function that made it and by those it is passed to, never by a function value or an arm.
- **An operation replaced by the code of its arm.** It runs on the goroutine that performs, as the arm does otherwise. An arm holds nothing that changes but cells, which the check above sees, and outer handlers, which are either replaced in the same way or the ones at hand there (`atHand`), rebound where they cross.
- **An abort replaced by a jump or a returned value** stays inside one Go function and those it calls; from a function value or an arm kept as one it is not done (`exit`).
- **An array that a loop fills** (`_arraySet`, `_arrayAdd`, `_arrayAddAll`) is a parameter of the loop. The program's functions that the loop calls get items, never the array, so nobody can pass it on before the loop returns it.
- **Fusion** only moves pure code within one function, over arrays that do not change; no `State` is read in it.
- **An array, map or set changed in place** (`internal/opt/unique.go`) must be owned. To reach another goroutine a value has to be captured by a function or an arm, given to a native, to Go or to an operation, put into another array, or stored in a `State` that is shared, and each of these gives up ownership for good; what comes from another goroutine, out of a `Task`, a channel or a shared `State`, is never owned. So every change happens before the value is handed over, and Go's memory model orders the two. A version of a map that shares parts with an owned one is not touched either: `SetOwned` copies as soon as the array has ever given a part away.
- **What a `State` holds, changed in place.** A cell is a variable that several functions share, but only the one that made it and those it is handed to in a call, by the first point. So no task, callback or arm can look at a value while it changes. Between the change and the update that stores the result nothing may end the code, because the match that ends it would read the `State` as it was: a step that may abort counts as a use of all cells. A crash may lie in between, since whoever catches one ran the code in a function value and holds no cell of it. When one cell is passed as two parameters, the call is not followed.
- **`_remember` left out** for an owned map only.
- **Constants** keep `rt.Lazy`, which is synchronised.

`TestRandomConcurrency` compares optimized and plain code on random programs with tasks,
channels, callbacks from Go and handlers around them, under the race detector.
`TestRandomStates` does so for arrays, maps and records in States, with old
versions in use, aborts between a change and its update, and tasks that read them.

## Handlers that cross

Opening a scope used to rebind every handler in the context. A request of an HTTP server opens five scopes, and with ten handlers installed around the server that was half of all it allocated. Now a scope adds one link to the context, and a handler is rebound when it is looked up (`rt/ctx.go`, `rt/share.go`).

A **crossing** is a link of the context that holds no handler but the cancellation its user runs under: that of the scope, or none for a function given to Go without a scope. A lookup that comes past a crossing takes the handler further out as it was made and rebinds it once, to the cancellation of the innermost crossing it passed that has one. The crossing it met first remembers the copy, so a lambda called for every item of an array finds it. Several goroutines may do this at once: what is remembered is an immutable list behind an atomic pointer, and a copy that is lost is made again.

Two things happened together before and are now apart, because only one can wait:

- **Sharing is at once.** A `State` is a plain variable until another goroutine can reach it. The goroutine that owns it goes on using it after the crossing, so a lookup on the other side would be too late to make it atomic. A crossing therefore marks every handler reachable from it: those in the context and those that their arms use, which need not be in the context. A link and a handler that are marked are passed over next time, so each is visited once in its life, and nothing is copied for it. The mark is a plain field: whatever is not marked yet has never crossed, so only one goroutine knows it.
- **Rebinding waits for the lookup.** It reads only what never changes: the handler as it was made, and the crossing.

Why it is right:

- **Tasks.** A function value takes every handler from its context, so whatever a task uses is looked up past the crossing of its scope. A top-level function takes handlers as arguments, and its caller looked them up in the same way.
- **Functions given to Go.** They cross without a cancellation, which leaves a handler with the one it has and makes it check that its match still runs. When Go's call opens a scope, that crossing is the innermost and its cancellation counts.
- **Nested scopes.** Rebinding twice always gave what rebinding to the last cancellation gives, since a copy is made from the original. So the innermost crossing decides, and those between are skipped.
- **Cleanup.** A release runs in a scope whose cancellation nothing outside reaches. Its crossing is the innermost, so its operations are not cancelled, those of handlers bound to a cancelled scope further out included.
- **`Async`.** Its handler is not copied like the others. In a scope it is the scope's own, which the crossing holds. In the arm of an operation it keeps the scope of its match and takes the cancellation of its user.
- **Successors.** Neighbouring crossings become one, and handlers of `Async` that a scope hides are left out, so a task that starts its successor does not pass on more each time.

A handler that is looked up in many short scopes is still copied in each. A copy is made for the operations of one effect, so its cost depends on what the code uses and not on what is installed around it.

What a request of an HTTP service costs with this, against plain Go, is in `doc/measurements.md`, "A service over HTTP".

## Tail calls

- Functions that call each other in tail position form a group: top-level functions, class defaults and methods called at a known instance. A function that calls only itself at its own type variables is a loop; a group without Go type parameters is one Go function with a `switch` in a loop; a group with Go type parameters returns the next call to a loop outside (`rt.Next`), which allocates a closure per call.
- Tail position includes the right operand of `&&` and `||`, the result arms of a handling match, and the value of `abort`, which is evaluated after unwinding (`AbortLater`) unless nobody could notice the difference (`settled`).
- A local function that calls itself is a loop. One in a cycle with the function around it is compiled as a top-level function that takes what it captures as parameters, when every use of it is a call.
- A call through a function value or a dictionary reaches a function not known at compile time and is an ordinary Go call.
- Parameters of a loop are bound to new variables in every round, so closures made in different rounds keep their own.

## Code shape

- Expressions compile to statements plus a result expression. When a later argument needs statements, earlier ones with effects are bound to temporaries first. Reads of Go fields and variables are always bound first, because Go leaves their order against later calls open.
- A match is compiled to a decision tree (`match.go`): each test of the value or a part of it splits the arms into those that can still match and the others, so no path tests anything twice, and what the checker has proved needs no test. The column tested next is the first one the first remaining arm looks at, so nothing is looked at that the arms do not ask for.
- A guard is evaluated only at a place where its pattern has matched and every arm before it is ruled out; when it is false, the tree goes on with the arms after it, knowing all that was tested. The first alternative that matches binds the variables, and a false guard leaves the whole arm.
- Cases with equal continuations are one case (`case 1, 3, 5:`), lengths of arrays are tested as ranges, and three or more values of a tag, an integer or a string make a Go `switch`.
- An arm reached at several places has its body once, after the tree; the places set its variables and a selector. Literals and variables are repeated instead.
- A tree can be exponentially larger than the patterns. When it would have more than 64 nodes and 8 per pattern, the arms are tried one after another, each with a tree of its own. Tests compile the pattern corpus and the random matches in both ways.
- `[first, ...rest]` binds `rest` to a slice of the same array, without a copy. Nothing appends in place to an array that may be shared, so the two never affect each other; an in-place update must respect that. In `[...rest, last]` the slice of `rest` has no room after its end, where `last` stands. The tree looks at the last elements from the end of the array, and at those of an array of one known length by their place.
- A type test is a Go type assertion. A nil pointer found in it is reported like one that a Go function returned, when the arm uses the value.
- A match on a tuple written in place tests its elements without building the tuple.
- Where the arms do not cover a type, because the missing cases would need a value of `Never`, the code ends in `rt.Unreachable`; a binding to one variant of several checks the tag.
- Bindings of variables that are never used, handlers nothing performs and contexts nothing passes on are not written, since Go rejects unused variables.
- A package is imported exactly when the generated text names it, whatever the module imports.
- Position directives stand before top-level functions (`//line`), before every statement (`/*line f:l:c*/`, the form gofmt leaves alone inside bodies), after function literals inside an expression, and between a call's callee and the parenthesis of its arguments. Go gives a call the line of that parenthesis, and code before it may span lines (gofmt spreads the struct type of a tuple over several) or carry the positions of other calls. An operator is reported at the line its expression starts on, that of its left side. `tests/run_positions` and `tests/run_crash_positions` hold this.
- Files start with `// Code generated by kelp. DO NOT EDIT.` so that Go tools treat them as generated.
- A failure of the emitter, a panic included, is returned as an error naming the module.

## Derived instances

- `internal/derive` writes them out before emission, from core to core: it evaluates each method with the value taken apart into its fields and the view built from them. Calls of the class's instances for the view types are followed, and so are functions of the same module that get a view, and small ones that get a function or a value whose parts are known, such as a label; matches on known variants, labels, literals that are appended, and tests of labels are decided. What is left is an ordinary instance. The evaluator is general: nothing in it is about `Eq` or `Show`, except that it can add literals, append literals and compare two known variants.
- The alternative was code for four classes in the emitter. By estimate it would have been a third of the size, but it leaves the definition of `Eq` in two places and does nothing for JSON, database rows and random values.
- The value of a type with several variants is matched first, so the code is one `switch`. Two values of a type with up to four variants give a match inside a match, where the variants of the second that are treated alike share an arm. With more, the variants are compared before any field (`pairs.go`), so the code grows with the number of variants and not of pairs. Whether a method allows that is found by running it: code that goes through two views comes to the end of the shorter one first, so for each variant it is run against "some later one", whose rest is left open, on either side. When that always gives the same constant, `False` for `==`, `Less` and `Greater` for `compare`, the method is written as a comparison of the places of the variants, then a match on one variant with a match on the same variant inside. A method that looks further, or gives something else, has an arm for every pair, up to 10000 pairs and 200000 steps; beyond that it is not written out.
- The place of a variant is a match with a number in each arm, which the emitter turns into a read of the tag (`variantNumber`).
- A method stays as it was when a view, or a part of one, reaches code that is not followed: another module's function, an array of views, Go. `derived.go` then converts the dictionary of the view when the method is first called, since the view of a recursive type contains the dictionary being made. The view types' parameters for what is nested are erased there, or the Go types would repeat all parts at every level.
- A method that only hands its value to other methods of the instance, as `toJson` does to `write`, calls those instead of having their code again (`callSelf`). It is tried first, with the value not taken apart (`val.whole`); a method that needs the parts is then evaluated as above. For the JSON of the next points that is 60 KB of Go instead of 104.
- `instance Eq<Pin>` without a body is an instance like any other for other modules. A method of it that is not written out gets a function that goes through the dictionary (`MethodImpl.Viewed`).
- `DictInst.Info` has the requirements of an instance of another module, so that a dictionary for `Eq<f<Int>>` is given in the form the instance takes it.
- A dictionary that is made by a function and depends on nothing in scope is made once per module.
- Measured without the optimizer against instances written by hand: `==` on two Ints 2 ns and 2 ns, on 15 fields 16 and 11 ns, on a tree of 253 nodes 471 and 454 ns; `<` 5 and 5 ns; `Hash` 3 and 3 ns; `Show` of 15 fields 1.06 and 1.35 µs, because neighbouring literals are joined. Through views the first was 80 ns.
- 20 types of 15 fields with `Eq`, `Ord`, `Hash` and `Show`: 325 KB of Go instead of 421, 0.54 MB of program instead of 1.44, and a rebuild after an edit in 416 ms instead of 908.
- `Std.Json` on a record of eight fields with a record, a variant and an array inside: encoding 5.5 to 2.9 µs, decoding 7.6 to 5.8 µs, where building maps was most of what remained; since then derived instances read and write the text without `Json` values (`rt/json.go`), at about the speed of Go's `encoding/json`. Its generated Go is 60 KB, where it was 29 through the view and 43 with a tree, since every field has its code; for `Eq`, `Ord`, `Hash` and `Show` it shrinks.
- For class authors, `KELP_DERIVE_TRACE=1` prints the methods that go through the view, with the reason.
- The optimizer has nothing left to do for derivation but to specialize generic instances, as for written ones. Until 2026-12-23 the driver gave the optimizer the instances not written out, unlike the tests here, and the optimizer followed the views for every pair of variants: `==` of a type with 29 variants was 26,576 lines of Go and 111 MB of stack maps, allocated 37 times and took 0.9 µs. It is now 4 ns. eved's program went from 178 MB to 46.
- What is not written out goes through the optimizer's own conversion (`internal/opt/derive.go`), which takes the values apart only when there are at most 150 combinations.

## Go calls

- When Go returns an error, the call raises it in the `Fail` handler, which never returns. Results are then checked for nil and converted.
- A rune that Go returns, or passes to a Kelp function, and that is no character (-1, a surrogate) is a crash naming the function, like a nil.
- Parameters that Go passes to a Kelp function are checked for nil like results.
- A Kelp function that may fail, given where Go expects an error, runs under `rt.Handle`; a failure returns the zero values and the error.
- `Go.Array<a>` is a slice, `rt.Fixed[A]`, that nobody writes to: it knows its size at run time and needs no reflection. It is checked where it becomes a Go array.
- `Go.Map<k, v>` whose key type mentions a type variable is an `any` in Go, since Go would need to know that the parameter is comparable. The functions on maps use reflection there, with short cuts for `String` and `Int` keys.
- A Go interface made in Kelp is a pointer to a struct of one function per method, whose type is declared once per place that makes one.
- An array goes to a pure Go function without a copy.
- Every Go package a module imports is imported by its Go code, with `_` when nothing names it: some do their work by being imported, as database drivers do.
- A string from Go goes through `rt.Text`, which replaces invalid bytes by U+FFFD and copies nothing when there are none: results, callback parameters, fields, variables, and strings taken out of a slice, map, array, channel or pointer by the functions of `Std.Go` and `Std.Chan`. Only constants are known to be valid. A string inside a Go container stays as Go wrote it until it is taken out.
- The results of a few functions of `strings` and `strconv` are not checked, in either build: they cut valid text between characters, join it, or write ASCII (`validTexts` in `gocall.go`).

## Runtime behaviour

- Integer arithmetic wraps; `/` and `%` truncate toward zero. A Float product is converted explicitly, so that Go never fuses it with an addition and every build rounds alike.
- A literal at a type known only at run time is checked against its range there, and a failure reports the literal's position. Where Go's type parameter is one of the common number types the check is a comparison, otherwise it recovers the instance's failure (`rt.Literal`).
- Floats show in the shortest form that reads back, with `.0` when that would look like an integer. `rt.Show` prints values as Kelp source: `User(name = "Ann", age = 3)`, `(age = 3, name = "Ann")`, `[Some(1), None]`.
- A crash prints `error: <file>:<line>: <message>` on standard error and exits with status 1. The location is the innermost line of the program on the stack, relative to the project; `unreachable` and literals out of range know their exact position and print the column too. A panic raised by Go code prints `panic: ` before its message, and its Go stack. A program that a signal ended prints nothing and dies by that signal, sent to itself with its default action restored; process 1, to which the kernel does not deliver it, exits with 128 plus its number.
- A crash inside a test fails the test with the same text, and the test's own span.
- `rt.Equal` compares opaque Go values with `==` when their type is comparable and with `reflect.DeepEqual` otherwise; functions are never equal.
- Floats show exponents as Kelp writes them, `1e21` and `1.5e-7`. The literal `-0.0` is `rt.NegativeZero()`, since the Go constant `-0.0` is 0.
- `Std.Go.sliceToArray` and `arrayToSlice` keep elements as they are: a Go `int` stays `Go.Int`.
- `rt.Equal` and `rt.Show` see the entries of a `Map`, `Set`, `SortedMap` or `SortedSet`, not its structure: `Map.fromArray([(1, "a")])`. The order of a hashed one does not count for `Equal`.
- `rt.Show` prints a `Secret` as `***`, so a failed assertion does not reveal it.
- `Array.slice` shares the storage of its array, with the capacity cut to its length. `Array.filter` and `filterMap` allocate once, and copy the result when it fills less than half.
- An array that a fold or a loop appends to grows in place in every build (`grow.go`): the value of a round goes to the next round only, so what comes in is cut to its length (`rt.Clip`) and the appends use Go's `append` (`rt.Grow`). What else holds an older array keeps its length and sees no change. `TestRandomGrowth` compares such programs with ones that copy.
- `require` and `orEnd` with functions written in place are the `if` and `match` they stand for (`early.go`), so what follows stays in tail position. A module cannot see the insides of other functions that take functions, and a call through those uses the stack.
- `Hash.hash` depends on the value and the seed only. A value of several parts hashes one part with the hash of the one before as the seed.
- `using` runs its release in a scope of its own that nothing cancels (`rt/using.go`). When both the use and the release fail, the first failure goes on, unless it was only a cancellation.

## Libraries

- The checker writes the start function of a library in core (`internal/check/library.go`): a call of `library` with a `serve` that hands each operation to the runtime with `Publish`, as a Kelp function passed to Go, and then waits. So the boundary, the handlers that cross, and the release optimizer are those of any function passed to Go, and nothing else knows of libraries.
- Each function of the package loads one atomic pointer to the struct of the operations and calls through it (`rt.Library.Get`). `library` runs on a goroutine of its own, so the first caller is not tied to it.
- The package has its own copy of the runtime, as every program has. Two libraries in one process share nothing.
- The header is written by the compiler, because `go build -buildmode=c-archive` puts only the functions of package main in its own. cgo compiles the exported functions against it, so the two cannot differ. Parameters of text are `const char *`, for which cgo needs a typedef.
