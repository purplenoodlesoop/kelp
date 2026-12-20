# Checker decisions

Choices made inside `internal/check`, `internal/types` (behaviour) and
`std/` that SPEC.md, `architecture.md` and `decisions.md` leave open. One
line each with the reason. Items under "Awaiting the owner" are choices the
checker had to make to work at all; they are not settled language rules
and are listed in the checker's report as open questions.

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

## Awaiting the owner

- None at present. The items previously listed here were decided: three are now in SPEC.md section 15 as approved limitations (instance heads, local annotations, matches on numbers and strings) and three were changed by SPEC.md section 12 (deferred selections, exports of private types, the entry-only main check).
