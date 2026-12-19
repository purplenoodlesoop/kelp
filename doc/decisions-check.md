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
- Selections `x.f` decide between a Go field or method and a record field by the type of `x` known at that point.

## Standard library

- `Std.Prelude` exports `arrayAppend`, `arrayMap`, `arrayFold` and `arrayFlatMap` (natives) and `getOr`, `arrayFilter` (Kelp), and declares `Eq` and `Show` for pairs, because the examples and tests need them.
- `Show<Array<a>>` joins elements with a fold over a (first, text) pair, so elements that show as the empty string are joined correctly.

## Awaiting the owner

- Instance heads must be a type constructor applied to distinct type variables (`Show<Option<a>>`, not `Show<Option<Int>>`), E0211; this keeps instance resolution a lookup by head.
- A type annotation on a local binding may use the enclosing declaration's type variables but cannot introduce new ones (unknown variable, E0200).
- A selection on a value whose type is not yet known is taken as a record field access; a Go method on such a value needs its receiver's type known first (from a parameter type, a binding annotation or an earlier call).
- An exported function may mention a type its module does not export; importers can use such values but cannot name the type.
- Any non-standard module that declares `main` must declare it as `export { Go } main() -> Unit` (E0209), whether or not it is the entry module.
- Exhaustiveness treats `Int`, `Int64`, `Float` and `String` literals as an infinite domain, so a match on them needs `else`.
