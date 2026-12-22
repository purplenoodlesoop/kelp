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
- `Select` and `Update` also work on a type with one variant: `Data` is then its QName, and zero for an anonymous record. An `Update` never changes the type.

### Effects and natives

- `Fail` has the operation `raise` (was `fail`); `fail` is a prelude function. `State` has `get` (0), `update` (1) and `modify` (2), each atomic; `put` is gone. The indices are constants in `internal/types/builtin.go`.
- `%` is `Integral.mod`; `Num` has no `mod`, and has `abs` and `sign`, written in Kelp.
- The numeric natives are private, so their names begin with `_` and `types.NativeName` gives a double underscore: `N_Std_Prelude__intAdd`.
- `_int*` natives work on `int64` and `_int32*` (`_int32Eq`, `_int32Cmp`, ...) on `int32`; the `int64*` ones are gone. `_intCmp`, `_int32Cmp`, `_floatCmp` and `_stringCmp` return `Int`, now `int64`, as does `arrayLength`; `arrayGet` takes it.
- New: `_int32FromInt(Int)`, which stops the program when the value does not fit in 32 bits (it replaces `intFromInt64`), and `_floatFromInt(Int)` (was `floatFromInt64`). Gone: `floatMod`.
- The natives of `Std.Go` keep their names; `Prelude.Int` in their signatures is `int64`, as `Int64` was.
- `Async` is declared in the prelude without operations. `main` and tests may require it.

## Inference

- Every top-level function and constant states its type, so bodies are checked one at a time against their declared schemes (skolem variables); there is no top-level inference, dependency analysis or generalization.
- Inference is bidirectional where it is free: an expected type is pushed into blocks, `if`, `match` arms and lambdas, so a mismatch is reported on the smallest expression (the arm, not the match).
- Unification failures replace nothing silently: a failed expression gets `types.ErrorType`, which unifies with everything and absorbs every row label, and any diagnostic whose types mention it is suppressed.
- Metas that nothing constrains (an unused lambda parameter) are solved when core is built: `Unit` for types, the empty row for rows, so no meta reaches core or an interface (asserted by the tests).
- Integer literals elaborate to `Num.fromInt` on an `Int64` literal and become `core.Lit` once their type is a built-in number type; the range check (E0312) runs then.
- Ambiguous constraints default to `Int` when `Num` is among them and all are among `Num`, `Eq`, `Ord`, `Show`; otherwise E0305.
- An integer literal checked against a known type without a `Num` instance is reported as a type mismatch rather than as a missing instance.

## Effects

- A call includes the callee's row in the context's row (`types.Supply.SubRow`), it does not unify them: a function that does less may be called where more is allowed.
- Including a rigid row variable (an implicit `e` of a parameter) in a context row whose tail is still a meta is deferred to the end of the body (`SubRowDeferred`), so `(line) -> log(format(line))` works whatever the order of the two calls.
- The rows of a referenced function value are opened at instantiation (architecture.md); local variables are monomorphic and are not opened.
- A handling `match` adds the handled effects in front of the context row for its scrutinee; operation arms run in the context row. An operation's own type variables (the `a` of `fail(e) -> a`) are rigid in its arm, so only `abort` or a value of every type fits there.
- A lambda passed for a Go callback is checked with `{ Go }` as its row, so an effect performed inside it is reported where it is performed; a named function is accepted when its row is included in `{ Go }`.
- "Effect not handled" (E0400) carries the declaration's requirements as a related span and a fix that adds the effect to them.

## Classes

- Dictionaries for constraints are found first among the given dictionaries (requirements, instance context, superclasses of those), then by instance resolution on the head constructor.
- A class default method's Def takes the class dictionary first, then the method's own constraint dictionaries (architecture.md), so its scheme lists `Class<param>` first rather than in canonical order.
- Instance methods get the instance's context dictionaries as givens; a call of the class's own method at the instance type resolves to the instance's own dictionary, which the emitter ties.

## Names

- A local `match ... else name ->` and every lambda, arm and operation-arm pattern variable obey the rebinding rule (E0214).
- Unknown names get a "did you mean" note and a fix when a name in scope is within edit distance 1 (2 for names longer than 4).
- Selections `x.f` decide between a Go field or method and a record field by the type of `x`, deferred until it is known (see "Checker rules of milestone 2").

## Standard library

- `Std.Prelude` exports `arrayAppend`, `arrayMap`, `arrayFold` and `arrayFlatMap` (natives) and `getOr`, `arrayFilter` (Kelp), and declares `Eq` and `Show` for pairs, because the examples and tests need them.
- `Show<Array<a>>` joins elements with a fold over a (first, text) pair, so elements that show as the empty string are joined correctly.

## Core for the typed emitter (milestone 2, stage S1)

- Type arguments are recorded at every instantiation site, in the order of the referenced declaration's variables: `Global.TypeArgs` (the scheme's `Vars`, including a hidden implicit row variable), `Construct.TypeArgs` and `PCtor.TypeArgs` (the data type's `Params`), `Perform.TypeArgs` (the effect's `Params`, then the operation's `Vars`), `Method.TypeArgs` (the method's own `Scheme.Vars`; the class parameter is fixed by the dictionary), `DictInst.TypeArgs` (the instance's `Vars`).
- `Handler.TypeArgs` (the handled effect's `Params`) is added too, although the proposal did not list it: a typed handler struct for `Fail<String>` needs `String`, and nothing else in core carries the instantiation of the label a handler removes.
- A type argument for a higher-kinded variable is a type of that arrow kind: a constructor (`Option`) or a partial application (`Result<String>`, an `App` whose kind is an arrow).
- A type argument for an effect-row variable is always an `*EffectRow`, and one for a record-row variable always a `*Record` holding exactly the fields the variable stands for (closed, or with a variable tail). A bare row `Var` is wrapped (`{ | e }` prints as `e`), so the emitter never has to ask a variable for its kind.
- Every type in core (`Info.Type`, `Var.Type`, `TypeArgs`, dictionary constraints) is zonked: no `*types.Meta` node remains, solved or not. Metas nothing constrains are defaulted (`Unit`, empty rows; integer literals were defaulted to `Int` during constraint solving). The checker's tests assert this, and the completeness of type arguments and foreign tables, over every testdata module, the standard library and all examples.
- Data descriptors of other modules come as one module table, `Module.ForeignData`, not as pointers on `Construct` and `PCtor`. The emitter needs layouts for every variant type that occurs in any Go type it writes (parameters, fields, type arguments, nested fields of other variants), not only where values are constructed or matched, and it needs nested descriptors to detect recursion and compute sizes. The table is closed under the field types of its descriptors, holds each descriptor once, and is sorted by QName. Layout stays a pure function of a descriptor and its type arguments, so every module computes the same one.
- `Module.ForeignEffects` and `Module.ForeignClasses` are built the same way, closed under operation types, superclasses and method types. A local type, effect or class is never in a foreign table.
- `Call.Unique`, `Update.InPlace`, `Def.Inline` and `Def.Total` exist and are never set by the checker.

## Checker rules of milestone 2

- A selection `x.f` whose receiver type is still unknown (a bare meta, or a Go type with metas inside) is deferred: it gets a fresh result type, its arguments (if called) are inferred without an expected type, and it is resolved after the body, repeatedly while resolving one selection reveals another's receiver. A receiver that stays unknown is read as a record; one known only as the type of integer literals is first defaulted to `Int`, so the error reads "the type Int has no field f".
- An exported function, constant, type, effect or class whose written types or requirements mention an unexported type, effect or class of the same module is E0218, on the mention, with a fix inserting `export`. Qualified names come from other modules' exports and are always fine; instances are not checked (they never make a type nameable).
- `check.Config.Entry` marks the entry module; only there is `main` checked (E0209). The driver sets it for the module given to build, run and emit, and gives the entry module its own cache key, since `Entry` can change its diagnostics.

## Audit rulings (SPEC.md section 6, "Further rules")

- Several labels of one effect: a label is matched to a partner of the same effect whose type arguments are compatible (unknown types match anything), in row order, innermost first. The first candidate is taken when it equals the label or is the only candidate. Otherwise the label is ambiguous: at a call it is deferred to the end of the body (like a deferred selection), retried while inference progresses, then integer-literal types are defaulted to Int and it is retried again. What is still ambiguous is resolved to the innermost candidate when the call's own label is fully known (the unknowns are on the handler's side, as in `match g() { fail(_) -> ... }`), and is E0409 when the call's type arguments are unknown. A label with no compatible partner is a missing effect (E0400), never a type mismatch. Row unification (equality of rows) uses the same matching and takes the first candidate when ambiguous.
- After checking, every Perform and Handler has zonked type arguments, so the label an operation reaches and the label a handler removes are both exact types. At run time an operation must reach the innermost frame whose effect and type arguments equal its own (see the checker's report to the emitter engineer).
- `-5` is one literal in expressions (`syntax.IntLit.Neg`, `FloatLit.Neg`) and in patterns (`LitPat.Neg`); the range check applies to the signed value, so the minimum of each type is writable. `-(5)` negates the literal 5, whose own range is checked.
- An integer literal at a type known only at run time is `Num.fromInt` applied to an Int64 literal; the instance's `fromInt` stops the program when the value does not fit (for Int, the native `intFromInt64`).
- There are no warnings: an unreachable arm is the error E0453. A match with an erroneous pattern skips the coverage analysis, so no follow-up error appears.
- `abort` inside a lambda, even one written in an operation arm, is E0402; an operation arm inside that lambda may abort its own match.
- A constant that depends on itself is E0219, naming the cycle. A constant depends on the top-level values its value refers to outside lambdas; a function on everything its body refers to (it may be called during the evaluation).
- Float literals, and integer literals at type Float, are not allowed in patterns (E0454). `Ord<Float>.compare` is a total order with NaN last (native `floatCmp`), while `lt`, `le`, `gt` and `ge` follow IEEE 754 and are false for NaN.
- `Prelude.name` reaches the prelude when no import uses the qualifier `Prelude`; types print as `Prelude.Name` where a local type hides the prelude one.

## Awaiting the owner

- None at present. The items previously listed here were decided: three are now in SPEC.md section 14 as approved limitations (instance heads, local annotations, matches on numbers and strings) and three were changed by the "Checker changes" item of SPEC.md section 12 (deferred selections, exports of private types, the entry-only main check).
