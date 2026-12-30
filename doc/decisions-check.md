# Checker decisions

Choices made inside `internal/check`, `internal/types` (behaviour) and
`std/` that SPEC.md, `architecture.md` and `decisions.md` leave open. One
line each with the reason. Items under "Awaiting the owner" are choices the
checker had to make to work at all; they are not settled language rules
and are listed in the checker's report as open questions.

## For the emitter

What `internal/emit` and `rt` must follow after the move to the current
specification. `internal/emit` does not compile until it does.

### Types

- `types.Int` is Go's `int64` and `types.Int32` is `int32`; `types.Int64` is gone. `core.LitInt` is an `int64` literal and `core.LitInt32` an `int32` one. An integer literal at a type known only at run time is `Num.fromInt` applied to an `Int` literal.
- `types.Unit` keeps its Go name; its QName is now `Std.Prelude.()`, so identifiers derived from it change (`InstanceIdent` escapes the parentheses).
- `types.Never`, a type without values, is a new built-in type of the prelude and needs a Go type wherever a type is written.
- A declared type with named fields is a `types.DataInfo` with one constructor of the type's name, not an alias of a `*types.Record`. `CtorInfo.FieldNames` is nil or names every field; `CtorInfo.Externals` holds external names. `DataInfo.Opaque` changes nothing for layouts: the constructors are present.
- `*types.Record` is an anonymous record and always closed: `Tail`, `KFieldRow` and record-row type arguments are gone, and so is `types.Var.Implicit`.

### Core

- `Construct.Args` and `PCtor.Args` are in declaration order, one per field, with `PWild` for fields skipped by `...`. When the source names fields in another order, the `Construct` sits in a `Block` whose `Let`s keep the source's evaluation order.
- `Let.Rec` marks a bound lambda that calls itself; its variable is in scope in the lambda.
- A `Lambda` may do nothing but call another function with its own parameters: a function given where one with more requirements is expected. Both function types are exact, so no conversion of function values is left to the emitter, except that a `Global` or `Method` is still typed with its row opened.
- A `Match` may leave out variants that would need a value of `Never`: `Ok(value)` alone covers a `Result<Never, a>`, and a match on a `Never` has no arms at all. The pattern of a `Let` or a parameter may then be a `PCtor` of a type with several variants. No value reaches the missing case, but the generated Go must still compile without it: end the arms with `rt.Unreachable`, and do not rely on every tag having an arm.
- `Handle.Effects` may hold several handlers of one effect with different type arguments.
- The core of a module may mention names of a module it does not import, reached through `export import`: Go imports follow the QNames in core, not `Module.Imports`. Private types appear in `ForeignData` when an opaque type holds them.
- `Select` and `Update` also work on a type with one variant: `Data` is then its QName, and zero for an anonymous record. An `Update` never changes the type.

### Effects and natives

- `Fail` has the operation `raise` (was `fail`); `fail` is a prelude function. `State` has `get` (0), `update` (1) and `modify` (2), each atomic; `put` is gone. The indices are constants in `internal/types/builtin.go`.
- `%` is `Integral.mod`; `Num` has no `mod`, and has `abs` and `sign`, written in Kelp.
- The numeric natives are private, so their names begin with `_` and `types.NativeName` gives a double underscore: `N_Std_Prelude__intAdd`.
- `_int*` natives work on `int64` and `_int32*` (`_int32Eq`, `_int32Cmp`, ...) on `int32`; the `int64*` ones are gone. `_intCmp`, `_int32Cmp`, `_floatCmp` and `_stringCmp` return `Int`, now `int64`.
- New: `_int32FromInt(Int)`, which stops the program when the value does not fit in 32 bits (it replaces `intFromInt64`), and `_floatFromInt(Int)` (was `floatFromInt64`). Gone: `floatMod`.
- The natives of `Std.Go` keep their names; `Prelude.Int` in their signatures is `int64`, as `Int64` was.
- New: `unreachable(String)`, a native of type `a fn(String)`. It crashes with the message and the location of the call, which is `Call.Span`.
- `Async` is declared in the prelude without operations. `main` and tests may require it.
- A row holds `Go` and `Async` at most once. In core, rows are normalized; after substituting type arguments into a scheme (`types.Subst`), use `types.Zonk` before comparing or counting labels. Neither has evidence, so nothing else changes: `r` standing for a row with `Go` passes nothing for it.
- Row arguments are the smallest ones: `try <[], ...>` where the context's other effects used to be listed. A reference to a function without a row variable may still be typed with a larger row than it declares; a `Lambda` may be typed with a larger row than its body performs.

## Numbers, characters and interpolation

- `types.Numbers` describes the built-in number types. `Go.Int` and `Go.UInt` have no instances of their own: they are served by those of `Int` and `UInt64`, for every class of the prelude. A Go named number type is served by the instances of its underlying type, for `Eq`, `Ord`, `Num`, `Integral` and `Fractional` only, which is what "arithmetic, comparison and literals" says. `core.DictInst.As` then holds the type, and declaring such an instance by hand is E0208.
- `core.LitInt`, `LitInt32` and `LitFloat` are as before; `LitChar` holds the character and `LitNumber` is a literal of any other number type, `Lit.Number` saying which. An unsigned value is held as the bits of a `uint64`.
- A type under `Fractional` that nothing else decides is `Float`, whatever other classes it needs, and one under `Num` or `Integral` is `Int` in the same way.
- `Time.Duration(5)` is a `core.GoCall` whose object is the type (`GoObjType`) with a plan from the Kelp type of the underlying one. It is pure.
- An untyped numeric Go constant is elaborated as the literal it stands for, never as a read of the constant. An untyped rune constant is a `Char`.
- `"a ${e}"` is a call of the prelude's native `_joinStrings` on an array of the parts. A part whose type is `String` is the value itself, any other a call of `Show.show`; which of the two waits until the type is known. A part of a type variable goes through `Show`, also where the variable stands for `String`.

## Inference

- Every top-level function and constant states its type, so bodies are checked one at a time against their declared schemes (skolem variables); there is no top-level inference, dependency analysis or generalization.
- Inference is bidirectional where it is free: an expected type is pushed into blocks, `if`, `match` arms and lambdas, so a mismatch is reported on the smallest expression (the arm, not the match).
- Unification failures replace nothing silently: a failed expression gets `types.ErrorType`, which unifies with everything and absorbs every row label, and any diagnostic whose types mention it is suppressed.
- Metas that nothing constrains (an unused lambda parameter) are solved when core is built: `()` for types, the empty row for rows, so no meta reaches core or an interface (asserted by the tests).
- Number literals elaborate to `Num.fromInt` on an `Int` literal or `Fractional.fromFloat` on a `Float` literal, and become `core.Lit` once their type is a known number type; the range check (E0312) runs then. A float literal is rounded once, from its digits, to the width of its type (`internal/check/literals.go`).
- Constraints that meet an unknown type are looked at in rounds, since one hides the next, `Eq<Result<?e, ?n>>` first `?n` and then `?e`. Each unknown gets a default or an error, so none reaches the emitter (`solveWanted`). A type argument of an effect that nothing performs is `Never` (`neverPerformed`).
- An unknown type defaults to `Float` when `Fractional` is among its constraints, to `Int` when `Num` or `Integral` is, and is E0305 otherwise. The types that got one are kept (`checker.defaulted`), so that a missing instance can say where the `Int` comes from.
- A lambda bound to a name is checked with that name in scope at one unknown type; only then may a local function call itself.
- Exhaustiveness and irrefutability run at the end of a body, when every type is known.
- A number literal checked against a known type without a `Num` (or `Fractional`) instance is reported as a type mismatch rather than as a missing instance.

## Effects

- A call includes the callee's row in the context's row (`types.Supply.SubRow`), it does not unify them: a function that does less may be called where more is allowed. How rows are solved is in "Effect rows" below.
- Including a rigid row variable (the `r` of a parameter) in a context row whose tail is still a meta is deferred to the end of the body, so `(line) -> log(format(line))` works whatever the order of the two calls.
- The rows of a referenced function value are opened at instantiation (architecture.md); local variables are monomorphic and are not opened.
- A handling `match` adds the handled effects in front of the context row for its scrutinee; operation arms run in the context row. An operation's own type variables (the `a` of `a raise(e error)`) are rigid in its arm.
- "Must `abort`" is read strictly: the arm's body, or each branch of its `if` or `match`, is written as `abort`. A call that never returns, such as `fail`, does not count.
- A handler's unknown type arguments are held until they are decided: after the matched expression when it has a single effect of that name, otherwise after the arms (`fitHandler`). Until then, an effect that could reach the handler waits.
- What a function passed to Go performs is worked out from its body, so that only one that requires `Async` opens a scope. What it requires beyond `Go`, `Async` and the `Fail<Go.Error>` of a callback that returns an error is included in the row of the function that hands it over; an effect missing there is reported where it is performed.
- A call of a Go function that takes a context first requires `Async`.
- A function passed to Go may leave out a context that Go passes first, `(network, address) -> ...` for `func(ctx, network, address)`. The scope of the call is tied to it all the same, and a Go function read as a value has it left out already, so `Transport(DialContext = dialer.DialContext)` fits.
- A channel whose element type is not known yet may be passed to Go as either of its sides.
- "Effect not handled" (E0400) carries the declaration's requirements as a related span and a fix that adds the effect to them.

## Effect rows

- A row is a multiset of labels, except that `Go` and `Async` occur in it at most once (`types.countsOnce`), and perhaps a tail. Every function that reads a row goes through `flattenEffects`, which drops the repeats, so `[Go, r]` with `[Go]` for `r` is `[Go]` wherever it came from.
- *Inclusion.* `sub` is included in `sup` when each label finds its own partner; `Go` and `Async` do not use their partner up. A label without a partner is added to an open tail of `sup`. An open tail of `sub` is left open and the inclusion is kept (`pendingRow`), to be tried again whenever something was solved.
- *Why the order does not matter.* While inclusions are solved a row only grows, each inclusion adds only labels that every solution must have, and an inclusion that has grown is tried again until nothing changes. The result is the least solution, which a set of inclusions has only one of. Tails still open at the end are closed with the empty row. Earlier the tail of `sub` was bound at once to all that the context allowed, so `f(quiet); pureOnly(quiet)` failed although each line was right.
- *Equality.* Rows that must be equal, as in the type arguments of `Array<fn[Go, r]()>`, are unified label by label. That is exact except when both sides list `Go` (or `Async`) and one is open: `[Go, ?a] = [Go, Log]` has the two solutions `[Log]` and `[Go, Log]`. Choosing one would make the result depend on what comes later, so the equation is kept as its two inclusions (`types.Supply.Bound`), which mean the same.
- *Why it is sound.* `Go` and `Async` have no handler, so no code distinguishes one occurrence from two: there is no evidence to pass and no frame to find. For any other effect the number of occurrences says how many handlers there are, and it is kept. A rigid `r` is never assumed to hold `Go`: `[Go, r]` is not included in `[r]`.
- `[Users, ?a]` in `?b` together with `?b` in `?a` has no finite solution. A row that would repeat one label more than 16 times is reported as a missing effect.
- Labels are placed first, then handlers with unknown types and ambiguous labels are decided, and rigid row variables come last, because a row has one tail and a variable closes it.
- *The end of a body* (`settle`). Rows and what waits for a type reveal each other: the failure that `mapError` hands to its function has the type a row gives it. So `settleKnown` alternates between them until neither gives more, and does so again after every single decision that has to be forced. Nothing takes "unknown" for an answer before the rows are done; `${}` asks last of all whether its part is a String, since asking for `Show` early prints the wrong text and no error.
- `internal/types/rows_test.go` solves random systems in random orders and compares the solutions.
- When a call needs an effect once more than the context allows, and the called function lists that effect beside the row variable of a parameter, the message says so and names the parameter's type with the effect in it.

## Classes

- Dictionaries for constraints are found first among the given dictionaries (requirements, instance context, superclasses of those), then by instance resolution on the head constructor.
- A class default method's Def takes the class dictionary first, then the method's own constraint dictionaries (architecture.md), so its scheme lists `Class<param>` first rather than in canonical order.
- Instance methods get the instance's context dictionaries as givens; a call of the class's own method at the instance type resolves to the instance's own dictionary, which the emitter ties.

## Names

- A local `match ... else name ->` and every lambda, arm and operation-arm pattern variable obey the rebinding rule (E0214).
- Unknown names get a "did you mean" note and a fix when a name in scope is within edit distance 1 (2 for names longer than 4).
- A missing import is said before any guess. A type, class or effect written bare that an imported module has but the import does not list gets the import line with the name added, and a fix when one module has it. `Array.length` without `import Std.Array` gets that line and a fix that inserts it, unless `length` is a name written without a module (a function of this module or the prelude, a method or an operation), which keeps "write length".
- Selections `x.f` decide between a Go field or method and a field of a product by the type of `x`, deferred until it is known (see "Checker rules of milestone 2").
- A bare name that exists only behind a qualifier (`find`, `show`, `insert`) is reported with the full name as a fix.
- `x.f(y)` becomes the call `f(x, y)` before it is checked (`check/dot.go`): `Call.Dot` is the call as written, and `checker.ready` holds what is known of `x` already, so that nothing is checked twice and both forms give the same core. Of a derived instance only its head is looked at when a method after a dot is looked for; when more than one meaning is found, the whole instance is tried, since a type that holds a function has no JSON and no order.
- Two fields with the same external name, or an external name equal to the name of a field that states none, are E0311: a derived instance could not tell them apart.
- An instance for a Go type (also one of `Std.Go`) may be declared anywhere. Two of them are reported in every module that depends on both.
- An import that is not used (E0224, `unused.go`) is found by what the source writes after the imports, not by what was looked up: the qualifier before a dot, or a name of the list. Only when neither is there are the variants and methods that the list brings asked for. A module says it when it has no other error, since the name that is wrong may be what an import was for, and the modules that Nix reduces never say it: they lost the bodies that used it. Nothing is said of a Go package, which may be imported for what it does by that (`crypto/md5`), nor of a module that may be what brings an instance for a Go type.

- An effect that is not needed (E0411, `unneeded.go`) is worked out from what `effectsOf` recorded while the body was checked, once its rows are solved. A call of a function of the same module needs an effect only if that function does, and the least solution of this is taken, so rings need nothing. An effect that a call has from what it is given (its row variable) is traced to whatever in the body performs it or is a value with such a function; where only functions of a ring are seen, nothing tells for certain, and the module is checked once more without the effects, which decides. That is rare and costs time only when there is something to report. Missed is what a function performs in a lambda that it handles itself or gives to nobody but itself: the rule errs towards silence. `Async` is left alone because it changes what the program does, places to stop, and `Go` in a function that uses a Go package because purity is worked out for one platform and version: an error on one machine only would have no mending. `Way` drops the report while there is any other error: a function further down that lacks an effect may be about to give it to this one.

## Standard library

- `Show<Array<a>>` joins elements with a fold over a (first, text) pair, so elements that show as the empty string are joined correctly.

## Core for the typed emitter (milestone 2, stage S1)

- Type arguments are recorded at every instantiation site, in the order of the referenced declaration's variables: `Global.TypeArgs` (the scheme's `Vars`), `Construct.TypeArgs` and `PCtor.TypeArgs` (the data type's `Params`), `Perform.TypeArgs` (the effect's `Params`, then the operation's `Vars`), `Method.TypeArgs` (the method's own `Scheme.Vars`; the class parameter is fixed by the dictionary), `DictInst.TypeArgs` (the instance's `Vars`).
- `Handler.TypeArgs` (the handled effect's `Params`) is added too, although the proposal did not list it: a typed handler struct for `Fail<String>` needs `String`, and nothing else in core carries the instantiation of the label a handler removes.
- A type argument for a higher-kinded variable is a type of that arrow kind: a constructor (`Option`) or a partial application (`Result<String>`, an `App` whose kind is an arrow).
- A type argument for an effect-row variable is always an `*EffectRow`. A bare row `Var` is wrapped (it prints as `r`), so the emitter never has to ask a variable for its kind.
- Every type in core (`Info.Type`, `Var.Type`, `TypeArgs`, dictionary constraints) is zonked: no `*types.Meta` node remains, solved or not. Metas nothing constrains are defaulted (`()`, empty rows; integer literals were defaulted to `Int` during constraint solving). The checker's tests assert this, and the completeness of type arguments and foreign tables, over every testdata module, the standard library and all examples.
- Data descriptors of other modules come as one module table, `Module.ForeignData`, not as pointers on `Construct` and `PCtor`. The emitter needs layouts for every variant type that occurs in any Go type it writes (parameters, fields, type arguments, nested fields of other variants), not only where values are constructed or matched, and it needs nested descriptors to detect recursion and compute sizes. The table is closed under the field types of its descriptors, holds each descriptor once, and is sorted by QName. Layout stays a pure function of a descriptor and its type arguments, so every module computes the same one.
- `Module.ForeignEffects` and `Module.ForeignClasses` are built the same way, closed under operation types, superclasses and method types. A local type, effect or class is never in a foreign table.
- `Call.Unique`, `Update.InPlace`, `Def.Inline` and `Def.Total` exist and are never set by the checker.

## Checker rules of milestone 2

- A selection `x.f` whose receiver type is still unknown (a bare meta, or a Go type with metas inside) is deferred: it gets a fresh result type, its arguments (if called) are inferred without an expected type, and it is resolved after the body, repeatedly while resolving one selection reveals another's receiver. A receiver that stays unknown is E0305, since there are no open records; one known only as the type of integer literals is first defaulted to `Int`, so the error reads "the type Int has no field f".
- A visible function, constant, type, effect or class whose written types or requirements mention a private type, effect or class is E0218, on the mention. The fields of an opaque type are exempt. Qualified names come from other modules and are always fine; instances are not checked (they never make a type nameable).
- `check.Config.Entry` marks the entry module; only there is `main` checked (E0209). The driver sets it for the entry module of a program.

## Audit rulings (SPEC.md section 6)

- Several labels of one effect: a label is matched to a partner of the same effect whose type arguments are compatible (unknown types match anything), in row order, innermost first. The first candidate is taken when it equals the label or is the only candidate. Otherwise the label is ambiguous: at a call it is deferred to the end of the body (like a deferred selection), retried while inference progresses, then integer-literal types are defaulted to Int and it is retried again. What is still ambiguous is E0409. A label with unknown type arguments beside an open tail is a *place* (`places.go`): what arrives could be it or go on in the tail, so it waits too. A place is decided after the arguments of its call when one effect alone can reach it and nothing in them is still open, and otherwise at the end of the body, by its type if that became known, by the type class of a literal, or by the context, if only one choice lets the others go on (`allowed`). An effect that the function names itself beside the place, the `Fail<f>` of `mapError`, has its place there. An operation of unknown type, `State.get()`, waits as well when the body has another effect of its name that fits (`elsewhere`), and at the end takes the only one it can reach (`fitLabels`). A handler or place is decided early only when nothing further inside waits (`openInside`). `TestRandomEffectsOfOneName` generates right programs; a body that keeps an error type without a message is reported as a compiler bug. A label with no compatible partner is a missing effect (E0400), never a type mismatch. Equality of rows pairs equal labels first; where a choice remains, the equation is kept as its two inclusions. A label that is fully known matches only labels equal to it, also where they differ in nothing but the requirements of a function type.
- After checking, every Perform and Handler has zonked type arguments, so the label an operation reaches and the label a handler removes are both exact types. At run time an operation must reach the innermost frame whose effect and type arguments equal its own (see the checker's report to the emitter engineer).
- `-5` is one literal in expressions (`syntax.IntLit.Neg`, `FloatLit.Neg`) and in patterns (`LitPat.Neg`); the range check applies to the signed value, so the minimum of each type is writable. `-(5)` negates the literal 5, whose own range is checked.
- An integer literal at a type known only at run time is `Num.fromInt` applied to an `Int` literal; the instance's `fromInt` stops the program when the value does not fit (for `Int32`, the native `_int32FromInt`).
- There are no warnings: an unreachable arm is the error E0453. A match with an erroneous pattern skips the coverage analysis, so no follow-up error appears.
- `abort` inside a lambda, even one written in an operation arm, is E0402; an operation arm inside that lambda may abort its own match.
- A constant that depends on itself is E0219, naming the cycle. A constant depends on the top-level values its value refers to outside lambdas; a function on everything its body refers to (it may be called during the evaluation).
- An arm that only a value of `Never` could reach is an unreachable arm (E0453), as is an `else` after every possible case. An opaque type of another module and a type variable are never taken to be empty.
- Float literals, and integer literals at type Float, are not allowed in patterns (E0454). `Ord<Float>.compare` is a total order with NaN last (native `floatCmp`), while `lt`, `le`, `gt` and `ge` follow IEEE 754 and are false for NaN.
- `Prelude.name` reaches the prelude when no import uses the qualifier `Prelude`; types print as `Prelude.Name` where a local type hides the prelude one.

## Awaiting the owner

- None at present. The items previously listed here were decided: three are now in SPEC.md section 14 as approved limitations (instance heads, local annotations, matches on numbers and strings) and three were changed by the "Checker changes" item of SPEC.md section 12 (deferred selections, exports of private types, the entry-only main check).

## Patterns

- Arrays have one constructor per length up to the longest pattern, and one for all longer arrays, so `[]` with `[first, ...rest]` is complete and a missing length is named, `[_, _]`. "Longer" begins where the longest beginning and the longest end of any pattern no longer overlap, so in those arrays no element is of both.
- An arm with a guard is checked for being reachable but covers nothing. The body of a guard is checked in an empty row; `abort` is not allowed in it.
- Alternatives are checked one by one: each must bind the names of the first, and one that nothing can reach any more is E0453, like an arm. In core they share the variables of the first.
- The first alternative that matches decides what is bound. A false guard leaves the arm, even if a later alternative would match too with other values.
- A type test needs a value of a Go interface type (E0456 otherwise). A type that is not an interface must have the methods of the value's type, or it could never be there; Go rejects such a test too. An arm for a type that an interface tested before covers is unreachable.
- A type test for `Int` finds Go's `int64`, and `Go.Int` finds `int`, as inside slices and maps: the value is held as Go holds it.

## Go values

- A type expected of a call is handed to it before its arguments are checked (`hinted`), only where it is a Go type or holds a Go form. So `Go.ptr(5)` is a pointer to a Go `int` where a `*int` is wanted, and `Go.arrayToSlice([f])` a slice of Go functions.
- A Kelp function, record or `Go.Array` and the exact Go form of the same type convert into each other where a value of one meets the type of the other (`fits`). A value of a named func type can be called, and given where a Kelp function is expected.
- `Go.nil` is accepted as an argument of a Go call, as a field given to `P.T(...)` or `Go.update`, in the branches of an `if`, `match` or block written there, and as a result (or part of a tuple result) of a function handed to Go. Elsewhere it is E0512.
- `Go.optional` makes an Option of every result of the call that can be nil in Go, slices, maps and errors included. On a member that the facts call nullable it changes nothing.
- `Go.update`, `Go.nil` and `Go.optional` are compiled by the checker (`types.GoSpecials`), so they have no native and cannot be used as values.
- `Go.pure` is an ordinary native; the checker holds each call to its rules (`internal/check/gopure.go`, E0517). Requirements and result are checked when the body's types are known. A row variable is refused like `State`, since it can stand for it, and so is an effect of the program: only `Fail` passes. Private fields count when looking for a Go value in the result.
- The requirement of `Go` of `Go.fromBytes`, `Go.stringToBytes` and `Go.arrayToSlice` written as a slice argument waits until the call around it is found pure or not. The other way round, `Go.toBytes`, `Go.bytesToString`, `Go.sliceToArray` and the functions for a length or an item drop theirs for a call that makes its slice. A pure call that makes its slice counts among the makers. Both hold only for calls written one inside the other (or with `|>`), never through a name.
- A Go value where an interface it implements is expected becomes a `core.GoBuild` of kind `GoAssign`, made in `fits`, through which every value with an expected type passes. The conversion is written out because the Go type of a variable, and with it a type test, would be the pointer's otherwise. The expected type is passed into array and tuple literals that hold such an interface.
- A Go function used as a value is a lambda around the call, and the checker remembers which function it was made of (`goRefs`, `internal/check/gofuncs.go`). Where Go takes a function and could assign that one, the function itself is given, as a read of its exact Go type.
- `Go.erasing` is an ordinary native too, refused outside `Std` and `Lib` (E0517) wherever it is named.
- A call of a proved-pure Go function has no `Go` label. A function with slice or type parameters is pure for a call that gives it Kelp arrays and types of unchanging values.
- `pointer.Field.Method()` with a method declared on the pointer runs on the field itself, as in Go. On a struct held by value a method that may write to it is E0515: the write would be lost. The purity analysis, or a fact, says which methods only read.
- A field or variable whose struct type must not be copied reads as a pointer to it; `Go.ptr` and `Go.deref` at such a type are E0511.
- A Go map's keys are strings, numbers, booleans, Go values Go can compare, and tuples and records of those. A declared Kelp type is refused, because Go would compare a large one by address.
- A type argument that no use determines is E0305, as for Kelp's own. A call of a Go function or type may state them, `Reflect.TypeFor<Int>()`, all or the first ones, as in Go. `Name<...>(` after an upper-case name could mean nothing else, since comparisons do not chain. Kelp functions take none: a typed binding does it.
- Generated code copies a Go container where the form of its items is not known. Wherever a write to such a copy could happen the program is refused, E0516; `check/gocopies.go` lists the places, and the emitter refuses what is left.
- `Go.any(value)` makes a `Go.Any`, for slices and maps of them, and is the only way to: nothing becomes one by itself except as an argument or a field of type `any`.
- A type test gives the value exactly the type written, with one exception: `Int` also finds a Go `int` and `UInt64` a `uint`, since libraries put those into `any`, and Kelp makes no difference between them in parameters and results. In a match that has an arm for `Go.Int` or `Go.UInt`, that arm gets them.
- `Go.underlying` turns a value of a Go named type into the type it is made from. The checker compiles it.
- `Go.Interface<(...)>` writes an unnamed Go interface as a record of its methods, and a record of functions given where one is expected makes it.

## Derivation

- `internal/check/derive.go`. A derived instance is a `core.Instance` with `Derived` set and no methods. Each module has its own of those it uses, once per class and type constructor; they are in no interface, so a type's module does not decide what is derived for it.
- The requirements on the type's variables are found by solving the class for the view; every requirement that ends at a variable becomes one. Types that lead back to themselves are derived together: a use of an instance still being derived gets its arguments when the requirements of the whole group no longer grow. Nothing is reported while deriving; the error comes where the instance is used and names the first part that failed.
- Going along the fields or variants does not count towards the depth limit of 64, so a type can have more of them than that.
- A label is a `types.Con` in a module of its own (`types.LabelCon`), so labels are compared, sent through interfaces and printed as other types. `core.DictKnown` is the dictionary of `Known` for one.
- `core.CaseView` and `core.CaseSwitch` stand for the nested `OtherCase` of a variant. Written out they would grow with the square of the number of variants.
- Private classes that an instance requires are in the module's interface (`iface.Hidden`), because the requirement is solved where the instance is used.
- `types.Field.External` carries an external name through `Each`. It is not part of the record type's identity: records that differ in it only are the same type, and the instance follows from the type as it is written where the class is used.

## Messages for newcomers

- Unknown names are looked up in a table of what other languages call things (`habits.go`), then in the whole standard library, imported or not. The library's sources are read for that only when there is an error to explain.
- An unknown name gets "did you mean" only when it has more than two letters: every short name is close to every other.
- `int` or `string` in a type stays a type variable, as every lower-case name. Only when it leads to an error, the error says so, once for each name.
- When the operands of an operator do not fit, its result has the error type, and its class constraint is dropped. The same holds for a call with too few arguments and an `if` without `else` that has a value.
- An open row, `fn[?r](a)`, is shown as `fn(a)`: that a function may be used where more is needed is not news to the reader.
- An effect that is there twice is missing at the outermost call it reaches, `Task.scope(...)` around the call that made two of one. `second.go` looks inside for the call of a function that requires the effect beside a row variable that brings it too, through functions and records with a name, and counts what the calls and matches between the two handle. It reports that call, what performs the second effect, which handler serves the first, and the parameter that has to name it. "Not handled" stays the message when nothing handles even the first one. The search goes by what lies inside what. The call of a step `with` has the span of its own line, and the steps below it are inside the call all the same, so a call has two ranges here: `span` for messages and `whole` (`syntax.Whole`) for the search. A chain of `with` thereby gets the message of the nested calls that it stands for. A function that is given on and not called, `jobs.map(run)`, is named itself.
- What several functions or modules lack is found by trying (`way.go`): the text is changed in memory and checked again, instead of a second analysis of who calls whom, which would have to repeat what inference knows about handlers, rows and callbacks. It costs nothing when a check passes, and at most 400 checks of a module when one fails. A shop of 2,000 lines whose imports were broken on purpose gave 155 errors in 0.06 s before and gives 44 in 0.23 s.
- An error that is gone after the fix of another is not told. So a fix that hides more than its own mistake would hide errors; a new error in the same line keeps the old one.
- When a function on the way was given a value of the type that the effect is asked for and does not pass it on, the message offers that value: a day that is there is seldom meant to be asked for again.
