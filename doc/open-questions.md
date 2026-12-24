# Open questions for the owner

**CLOSED 2026-12-20: every entry was ruled on by the owner, as recommended in this file except where noted in the headings; the results are in SPEC.md. Still owed: the standard-library module APIs as signature files (entry 92).**

121 entries. Part A, blocks correct implementation now: 38 (22 state existing behaviour, 13 real choices, 3 defects).
Part B, needed by its stage: 83 (stage 2: 42, stage 3: 12, stage 4: 17, stage 5: 1, stage 6: 2, stage 7: 8, stage 8: 1).
Most consequential: 24 Which duplicate label an operation reaches; 37 Cyclic constants deadlock; 36 Abort escapes through a lambda;
25 Recursion depth and tail calls; 35 Typed representation is still a proposal; 77 Interpolation versus Show<String>;
100 Upper-case record labels in Go interop; 79 Derivation design; 104 Passing nil to Go; 110 Concurrency design.

Audited against SPEC.md as of 2026-12-20 02:39. Checker behaviour quoted as "tested" comes from running the parser and checker on small inputs.

---

# Part A: Blocks correct implementation now

## A1. States existing behaviour — APPROVED by the owner 2026-12-20, recorded in SPEC.md "Further rules"

### Syntax

**1. What may follow `|>` (states existing behaviour)**
Undefined: a lambda, a record field holding a function, a Go method value (SPEC §6:249).
Code: accepts `3 |> (x) -> x + 1` and `3 |> inc |> inc` (tested).
Recommendation: any expression of function type.

**2. Precedence of lambda, `abort`, `if` and `match` as operands (states existing behaviour)**
Unstated: does `(x) -> x |> f` put the pipe in the lambda; is `abort x + 1` `abort (x + 1)`; is `if c {a} else {b} + 1` legal.
Code: `abort` and lambda bodies take a whole expression (parser_expr.go:424, 462).
Recommendation: state the code's behaviour.

**3. `else if` chains (states existing behaviour)**
They exist in code (parser_expr.go:785); SPEC §6 only shows `if/else`.
Recommendation: add to the spec.

**4. Effect operations with their own type variables (states existing behaviour)**
`fail(e) -> a` and `assertEqual(a, a)` (Prelude.kelp:26, 39) work; the spec never says operations may be polymorphic.
Recommendation: state it.

**5. Class methods with their own requirements (states existing behaviour)**
The checker accepts `{ Show<a> } describe(...)` and `{ Fail<String> } check(...)` in a class (decls.go:326-336; tested).
The spec doesn't say whether methods may carry their own constraints or effects.
Recommendation: state both.

**6. Qualified operation arms (states existing behaviour)**
`Mod.op(x) -> e` is parsed (parser_expr.go:867) but not in the spec.
Recommendation: state it.

### Semantics

**7. Evaluation order (states existing behaviour)**
Order of arguments, operands, record fields, tuple/array elements, guards, interpolation pieces is unstated.
Code: left to right (decisions-emit.md:38, decisions.md:81, decisions-emit.md:19).
Recommendation: specify left to right.

**8. Constant initialization (states existing behaviour)**
Unstated: lazy or at startup; initializer crash; polymorphic constants (`Array<a> empty = []` accepted) once or per use.
Code: lazy on first use, behind a non-reentrant mutex (rt/value.go:53-75).
Recommendation: lazy; forbid cycles (entry 37).

**9. Integer corner cases (states existing behaviour)**
Undefined: `minInt / -1`, `minInt % -1`, negating `minInt`, sign of `%`.
Code: truncates toward zero and wraps (decisions-emit.md:53; rt/prelude.go:47-49).
Recommendation: specify Go's semantics.

**10. Runtime failure reporting (states existing behaviour)**
Message format, stderr, exit status 1, out-of-range `arrayGet` are only in decisions-emit.md:56-57.
The spec covers only nil checks and division.
Recommendation: one spec paragraph.

**11. Operation type variables in handlers (states existing behaviour)**
An operation's own type variables are rigid in its arm, so a `fail` arm must `abort` (decisions-check.md:24).
This language rule is not in the spec.
Recommendation: state it.

**12. Name lookup precedence (states existing behaviour)**
Code: local top-level, then listed imports (ambiguity E0206), then Prelude (scope.go:349-387); same last component E0202.
A local `map` silently hides Prelude's `map`; there is no qualified way back to the hidden Prelude name.
Recommendation: state this, and allow `Prelude.x`.

**13. Instances on aliases (states existing behaviour)**
`type UserId = String` then `instance Describe<UserId>` is accepted (tested).
Undefined whether it counts as `String`'s instance for coherence and orphan rules.
Recommendation: aliases are transparent in instance heads.

### Missing features

**14. Same variant name in two types (states existing behaviour)**
`type A { X }` and `type B { X }` in one module is E0202 (tested); there is no `A.X` qualification by type.
Recommendation: keep the error, but state it.

### Engineer decisions not in §14

**15. Newline-rule changes (states existing behaviour)**
decisions-syntax.md:10 a line ending in `>` keeps its newline; :11 lines starting `(`/`[`/`-` still continue after `=`.
lexer.go:133 a line ending in `(`, `[` or `{` continues. All differ from SPEC §2:56-60.
Recommendation: put the code's rules in SPEC §2.

**16. Smaller syntax restrictions (states existing behaviour)**
decisions-syntax.md:22 no trailing comma in any list; :25 parameter name on the type's line; :33 imports never wrap.
architecture.md:153 `else` must be on the line of the `}`.
Recommendation: state them in SPEC §2.

**17. Parser limits and fixed choices (states existing behaviour)**
decisions-syntax.md:31 nesting beyond 1000 levels is E0112; decisions.md:24 `{ x }` is a block, one-field record `{ x = x }`.
decisions.md:28 extra import form `import M as A (x, y)`; decisions.md:36 record patterns are open.
Recommendation: state them in the spec.

**18. Recursive record aliases forbidden (states existing behaviour)**
Checker: "the type T refers to itself; use a variant type" (tested).
Recommendation: state it.

**19. Defaulting rule (states existing behaviour)**
decisions-check.md:16: default to `Int` only when all constraints are among `Num`, `Eq`, `Ord`, `Show`; else E0305.
So `[] == []` is an error; SPEC §6 states a simpler rule.
Recommendation: put the code's rule in the spec.
Changed on 2026-12-24: an integer literal of unknown type is always `Int` (doc/spec-consolidation.md).

**20. Class constraints in function-type requirements (states existing behaviour)**
check/typeconv.go:228 rejects them, but SPEC §5:210 `Req ::= Name<Type, ...>` allows them.
Recommendation: narrow the grammar to effects and a row variable.

### Contradictions

**21. The `Go` row of the §7 effects table (states existing behaviour)**
§7:313 says `Go` is "allowed in `main` and in tests"; any function may require `Go` (examples/http `serve`, `say`).
Recommendation: fix the table wording.

**22. Generated directories (states existing behaviour)**
architecture.md:377-378 says `gen/main/`, `gen/test/`; decisions-driver.md:32 and the code use `_main`, `_test`.
Recommendation: update architecture.md.

## A2. Real choices — APPROVED as recommended 2026-12-20 (29: no warnings at all; unreachable arm is an error)

### Syntax

**23. Negative literals**
Spec patterns have no sign, but code parses `-1` as a pattern (parser_expr.go:938-944; Prelude.kelp:141).
In expressions `Int b = -(2147483648)` is accepted while `0 - 2147483648` is E0312.
Recommendation: define `-<literal>` as one literal in both places.

### Semantics

**24. Which duplicate label an operation reaches**
`{ State<Int>, State<String> }`: `put("x")` is E0300; `{ Fail<String>, Fail<Int> }`: `fail(3)` gives "no instance Num<String>".
A call always reaches the first label of its name; also undefined how Go's `Fail<Go.Error>` mixes with a user `Fail<e>`.
Options: match labels by name plus type arguments, or add mask/lift. Recommendation: name plus type arguments.

**25. Recursion depth and tail calls**
Only self tail calls in top-level functions become loops (decisions-emit.md:42); other recursion grows the Go stack to a crash.
Inlining changes stack depth, breaking identical dev/release behaviour. Options: all tail calls; a stated limit; trampolines.
Recommendation: guarantee self and mutual tail calls.

**26. Float division by zero**
§6:274 "Division by zero with `/` or `%` stops the program": unclear for `Float` (Go gives ±Inf/NaN) and Float `%`.
Recommendation: integer types only; Float follows IEEE.

**27. NaN and -0.0**
`Ord<Float>.compare` returns `Equal` for NaN (rt/prelude.go:31-39); `Eq` gives NaN ≠ NaN; float patterns incl. `-0.0` accepted.
NaN as a `Map`/`Set` key under `Hash` is undefined.
Recommendation: decide total-order or IEEE behaviour, and whether float patterns are allowed.

**28. Literals at a generic type skip the range check**
A literal at a constrained type variable is `fromInt(Int64)`: `3000000000` at `Int` wraps; at a known type it is E0312.
Source: decisions-check.md:15.
Recommendation: document, or check at instantiation.

**29. Warnings**
E0453 "unreachable arm" is a warning (check/codes.go); the spec doesn't say warnings exist or how they behave.
Open: effect on exit codes, presence in `--json`, suppression.
Recommendation: warnings exist, never fail a build, appear in `--json`.

### Missing features

**30. Targeting an outer duplicate effect**
There is no mask or lift operation (see entry 24).
Recommendation: decide together with entry 24.

### Engineer decisions not in §14

**31. `Go.arrayToSlice` missing**
decisions.md:64: "`Std.Go.arrayToSlice` is not generic in v0", yet SPEC §9:392 lists it.
Recommendation: provide it generically in typed code, or drop it from the spec.

**32. Formatter width**
decisions-syntax.md:39 says 100 columns; architecture.md:546 says 80.
Recommendation: pick one and fix the other document.

### Contradictions

**33. Scope of "Nothing crashes"**
§12:691 "Nothing crashes" versus division by zero stopping the program (§6:274), `arrayGet`, nil checks, escaped aborts.
Recommendation: scope "Nothing crashes" to std lookups explicitly.

**34. `Option` layout**
SPEC §10 lists the nil-able-pointer `Option` under "Typed representation in both modes".
typed-representation.md:90 and D7 (line 178) restrict it to release builds. Recommendation: rule on D7.

### Promises with no design

**35. `doc/typed-representation.md` is still a proposal**
Its header says "Status: proposal", but stage 1 is being built from it (internal/emit/tysig.go and others).
Covers the 64-byte threshold, D7, abort by panic in dev builds, B1-B5. Recommendation: approve or reject it.

## A3. Defects to fix — APPROVED 2026-12-20

### Semantics

**36. Abort escapes through a lambda**
`abort` inside a lambda inside an operation arm type-checks (tested); called after the handler exits it is a runtime error.
Source: decisions-emit.md:56 ("escaped abort").
Recommendation: the checker rejects `abort` under a lambda.

**37. Cyclic constants deadlock**
`Int a = b` / `Int b = a` is accepted (tested); the runtime would deadlock on the non-reentrant mutex.
Recommendation: compile error.

### Contradictions

**38. Stale section reference**
decisions-check.md:64 cites "SPEC.md section 15", which does not exist.
Recommendation: change it to section 14.

---

# Part B: Needed by its stage

## Stage 2 — entries 39 to 59 APPROVED as recommended 2026-12-20 (51: no escaping syntax, use `as`; 59: `Bits` functions)

### Syntax

**39. Char literal edge cases**
§2:43 says "the string escapes", which have no `\'`; also undefined: what a Char is, `'ab'`, `''`, char patterns.
Options: add `\'`, or allow `'''`.
Recommendation: add `\'`; a Char is one Unicode scalar value.

**40. Missing string escapes**
No `\r`, `\0` or `\$`, and no way to write a literal `${` (SPEC §2:42; lexer.go:315-336 rejects `\r`).
Recommendation: add `\r` and `\$`.

**41. Interpolation grammar**
Undefined: what may go in `${...}` (nested strings, braces, newlines), format specifiers, use in patterns or chars (§2:44).
Recommendation: any expression, no specifiers, not allowed in patterns.

**42. Multi-line strings**
For `"""..."""` (§2:45), undefined: indentation stripping, first/last newline, escapes and interpolation, embedding `"""`, CRLF.
Recommendation: Swift-style rules (indentation taken from the closing delimiter).

**43. Numeric literal details**
Undefined (§2:41): underscore placement; case of `0X`/`0B`/hex digits; octal; `1e9`, `E`, `1.5e-9`, `.5`, `5.`.
Also whether hex beyond the type's range (`Int x = 0xFFFFFFFF`) is an error or a bit pattern.
Recommendation: decide each explicitly.

**44. Literals for the new numeric types**
Undefined how to write a `Float32`, `UInt8` or `Char` literal at a fixed type (suffixes or annotation only).
§6:268 "a float literal is always `Float`" leaves no `Float32` literal.
Recommendation: drop the "always Float" rule; type float literals like integers.

**45. Doc comments**
For `///` (§2:46), undefined: fields, variants, operations, methods, instances; Markdown; blank lines; module docs; `////`.
Recommendation: every declaration and member, Markdown, no blank line allowed.

**46. `opaque` placement**
Undefined: without `export`; on structural record types (§4:173); on aliases as a newtype; order relative to `export`.
Recommendation: only `export opaque type` with a variant body.

**47. Requirement aliases**
For `type App = { Users, Go }` (§4:171), undefined: parameters, row variables, constraints, use in function types.
Also missing from the §5:200-210 grammar.
Recommendation: effects only, parameters allowed.

**48. Typed lambda parameters**
For `(Int x) -> ...` (§6:235), undefined: mixing typed and untyped, typed patterns, result or effect annotations.
Not implemented yet (the parser reads parameters as patterns).
Recommendation: all-or-none types, no result annotation.

**49. Guard syntax**
For `pattern if cond ->` (§6:271), undefined: guards on `else` arms, on operation arms, with or-patterns, newline rules.
Recommendation: allowed on pattern arms only.

**50. Or-patterns**
Undefined: `|` versus its use as the open-record tail, nested alternatives (`Some(1 | 2)`), use in bindings or lambdas.
Recommendation: allowed nested; arms only.

**51. Field names that are keywords**
A record field named `type`, `match`, `if`, `class` and so on can't be written (matters for JSON and Go names).
Options: escaping syntax, or renaming in derivation.
Recommendation: escaping syntax, e.g. a backtick form.

### Semantics

**52. Numeric conversions**
No way to convert `Int` to `Int64` or `Float` (E0300, tested); `Int64` to `Int` via `fromInt` wraps (rt/prelude.go:50).
Float to Int (truncate, round, NaN, out of range) is undefined.
Recommendation: a named explicit conversion family; Float→Int returns `Option` or truncates.

**53. Float formatting**
`show` produces `1e+21`, `NaN`, `+Inf` (rt/prelude.go:75-81); the first isn't writable as a literal, the others have none.
Interpolation uses this format.
Recommendation: specify the format; decide NaN/Inf literals.

**54. Record field order in output**
Records are structural, so declaration order isn't part of the type; order in `assertEqual`/`Show`/derivation is undefined.
rt.Record sorts labels (decisions-emit.md:17).
Recommendation: sorted by label, stated.

**55. Kind defaulting**
Unconstrained kinds default to `Type` (decisions.md:42), so a phantom higher-kinded parameter can't be declared.
Recommendation: accept, or add kind annotations.

**56. Self-recursive locals**
For §6:269, undefined: what qualifies, mutual recursion between locals, rejection of recursive non-function values.
Not implemented (tested: "unknown value loop").
Recommendation: only lambda right-hand sides; no mutual recursion.

**57. Guards: effects and evaluation**
Undefined whether guards may perform effects, and evaluation order with or-patterns.
Or-pattern alternatives must bind names of equal types; not stated. Recommendation: pure guards only.

**58. `Lazy`**
Undefined: at-most-once across goroutines, a crash inside `force`, re-entrant `force` (would deadlock like constants).
Recommendation: thread-safe; re-entry is a runtime error.

### Missing features — entries 60 to 80 APPROVED as recommended 2026-12-20

**59. Bitwise operators and shifts**
No `a & b`, `x << 3`, xor or complement; the fixed operator set (§14) has none, though hex and UInt types are coming.
Recommendation: decide operators or named functions.

**60. Function composition, operator sections, partial application**
No `f >> g`, `(+ 1)` or `f(_, 1)`.
Recommendation: decide; probably none.

**61. As-patterns**
No way to bind a whole value while destructuring (`Some(x) as whole`), except at the top level with `else name`.
Recommendation: add.

**62. Array, list and string patterns**
No `[x, ...rest]`, `[]` or string-prefix patterns.
Recommendation: array patterns at least.

**63. Indexing, tuple fields, ranges**
No `xs[i]`, `pair.0` (parse error, tested) or `1..10`; typed-representation R7 already refers to integer ranges.
Recommendation: decide each.

**64. Named and default arguments, variadic Kelp functions**
None exist.
Recommendation: none.

**65. Re-exports**
A module can't re-export imported names to make a facade.
Recommendation: decide.

**66. Import everything or hide names**
No `import M (..)` or `hiding`; importing a type doesn't bring its variants (decisions.md:29).
Recommendation: allow `Type(..)`.

**67. Named variant fields**
No construction, matching or reading by name (`Circle(radius = 1.0)`, `shape.radius`); names are docs only (decisions.md:53).
Recommendation: decide.

**68. Record extension and restriction**
`{ ...r, b = 2 }` adding a field is rejected (decisions.md:54; tested).
Recommendation: decide.

**69. Patterns in top-level parameters**
Top-level functions can't destructure parameters, though lambdas can (decisions.md:30).
Recommendation: decide.

**70. Existential types / trait objects**
No heterogeneous list of `Show` values except via records of closures.
Recommendation: none; document the record-of-closures idiom.

**71. GADTs, type families, higher-rank types**
Absent; rank 1 is only stated in passing (§4).
Recommendation: list in §14 if intended.

**72. Empty type and never-returning functions**
`type Void {}` is an empty record, so there is no uninhabited type or `-> Never`.
Recommendation: decide.

**73. `todo`, `panic` or `unreachable` expression**
No way to mark "can't happen", which guards will need (guarded arms don't count towards exhaustiveness).
Recommendation: add `unreachable(message)` that stops the program.

**74. Numeric class hierarchy**
`Num` lumps `div`/`mod` for all types; no Integral/Fractional split, `abs`, `signum`, `Bounded`, `Enum`.
Recommendation: decide before stage 2's new types.

**75. Record instances can't be customized**
Records can't have written instances (§14), so derived `Show`/`Json` can't hide or rename a field (e.g. a password).
Recommendation: decide (wrap in a variant?).

**76. Type holes, partial signatures, inline ascription**
None exist.
Recommendation: none.

### Contradictions

**77. Interpolation versus `Show<String>`**
§2:44 says interpolation uses `Show`, but `Show<String>` quotes (Prelude.kelp:288-290), so `"hello ${name}"` gives `hello "Ann"`.
Recommendation: interpolate Strings as-is, or add a `Display`-like class.

**78. New syntax not in the code yet**
The lexer rejects `'` (lexer.go:496-497) and exponents, hex, underscores (decisions-syntax.md:16).
No `"""`, `///`, `opaque`, guards, or-patterns, typed lambdas. Recommendation: build in stage 2; withdraw decisions-syntax.md:16.

### Promises with no design

**79. Derivation design (§12:630-647)**
Undefined: how labels and `Known<label>` are written; field order; JSON encoding of positional variant fields; recursion.
Also: opaque types' internals visible to derivation outside their module; renaming and omitting fields.
Recommendation: design and present before stage 2.

**80. `Each<f, record>`**
Behaviour on open records, nested records and aliases is undefined.
Recommendation: design before stage 2.

## Stage 3 — entries 81 to 92 APPROVED as recommended 2026-12-20 (92: module APIs to be drafted as signature files and approved)

### Semantics

**81. String units and contents**
"Abstract Unicode string" (§1) versus Go strings with invalid UTF-8 (via `Go.bytesToString`).
Undefined: length/index units, ordering (bytewise, rt/prelude.go:84), normalization.
Recommendation: code points; invalid bytes replaced at the Go boundary.

**82. `Int.divide`**
Undefined: its result for `minInt / -1`, a remainder counterpart, versions for other numeric types.
Recommendation: `Some(wrapped)`; add `remainder`.

### Missing features

**83. Map and Set literals**
None exist.
Recommendation: std functions only (`Map.fromArray`).

**84. Debug tracing from pure code**
Nothing like `Debug.trace` or `dbg!`.
Recommendation: decide.

**85. Resource cleanup on abort**
No `finally`, bracket or defer; an `abort` or `Fail` skips cleanup of Go resources (files, transactions).
Recommendation: add a `finally`-style std handler or construct.

**86. Local mutable state**
No ST-style local mutation or mutable arrays outside `State` and `Atom`.
Recommendation: none (in-place update covers performance).

**87. `main` signature**
No program arguments, exit code or `Result` return; Go's `os` must be used.
Recommendation: keep, but state it.

### Engineer decisions not in §14

**88. Natives can't take dictionaries**
architecture.md:308-309 limits natives to built-in types; constrains native `Std.Map`/`Set`.
Recommendation: decide before stage 3.

### Contradictions

**89. `Int.divide` module**
§6:275 uses `Int.divide`, but `Int` is not among the approved std modules (§12:692).
Recommendation: add `Int` to the module list, or rename.

**90. Spec examples use old names**
§3:78 imports `Std.Option` (not an approved module); §4:142 uses `arrayLength`/`arrayGet`, renamed by §12.
Recommendation: update the examples.

**91. Missing instances**
§8 promises built-in instances "where they make sense"; Prelude lacks `Ord<Bool>`, `Ord<Unit>`, `Ord` for tuples, `Option`,
`Result`, `Array`, and has `Eq`/`Show` only for pairs (`(1,2,3) == (1,2,3)` fails, tested). Recommendation: list the intended set.

### Promises with no design

**92. Standard library APIs**
Only conventions are approved; per-module APIs, `JsonError`, `Hash` laws, `Empty`/`Foldable`/`Traversable` shapes are open.
Recommendation: present per-module API designs at stage 3.

## Stage 4

### Syntax

**93. Type-assertion arm grammar**
How `Type name` (§12:707, 722) differs from a variant pattern and qualified names (`Go.Ptr<...>`); interface/generic targets.
Recommendation: "a type followed by a lower-case name, with no parentheses".

### Semantics

**94. Go panics**
A panicking Go function (e.g. `regexp.MustCompile`) crashes the program and can't be caught (decisions-emit.md:30).
Options: crash; convert panics to `Fail`.
Recommendation: crash, but state it.

### Missing features

**95. Instances for Go types**
Orphan rules put Go named types in module `go:<path>`; users can never give `Show`/`Eq` instances to `Http.Request` etc.
Recommendation: decide an exception.

### Engineer decisions not in §14

**96. Go value mapping**
decisions.md:51 `any` results become `Go.Any`; :61 untyped constants take default type (`http.StatusOK` is `Int64`).
decisions.md:62 callbacks never turn `error` into `Fail`; with no nil, a `func(...) error` callback can't report success.
Recommendation: rule on each.

**97. Go importer restrictions**
decisions-goimport.md:14 `GOPROXY=off` (users must fetch modules first); :31 `unsafe` builtins unavailable (not in stage 4 list).
decisions-goimport.md:63 "There is no eviction in v0" for the import cache.
Recommendation: rule on each.

**98. Variadic Go values**
decisions-emit.md:46 a wrapped Go func value has only its fixed parameters.
check/goapi.go:120 "the variadic Go function %s must be called directly, not used as a value". Recommendation: rule on it.

**99. `kelp.pure` format chosen in code**
internal/goimport/purelist.go:28-40 defines it (`#` comments, required justifications, `var` entries).
The approved design only names the file. Recommendation: approve or change the format.

### Contradictions

**100. Upper-case record labels in Go interop**
`{ Addr = ":8080" }`, `{ Write = ... }`, `Go.update`, anonymous structs as records (§12:704-725) need upper-case labels.
§2:34 says fields are lower-case; the parser accepts only lower-case labels (parser_expr.go:578).
Recommendation: decide a mapping (`addr` ↔ `Addr`) or allow upper-case labels for Go records.

**101. The approved `Io.Writer` example doesn't type-check**
§12:705: `Write` returns `(int, error)` but the lambda returns a length; `Bytes.length` is `Int`, Go `int` is `Int64`.
Undefined how a Kelp interface method reports error or success.
Recommendation: design it and fix the example.

**102. "Go generic functions remain out of reach in v0"**
typed-representation.md:275 says so; the approved design has Go generics.
Recommendation: update typed-representation.md.

### Promises with no design

**103. Stage 4 coverage list (§9:400)**
Missing: channel interop (Kelp `Chan` ↔ Go `chan`, directions, `select`); full numeric mapping (`uint`, `uintptr`, `rune`, `byte`).
Also missing: unexported/internal type exposure; multi-arm type switches; goroutines; cgo detection and Nix inputs.
Recommendation: present each design before building it.

**104. Passing nil to Go**
No way to pass nil (`ListenAndServe(addr, nil)`, optional pointers) or receive a legitimately-nil result as `Option`.
"Trusting" crashes instead.
Recommendation: design before stage 4.

**105. Go named basic types**
No design for building or doing arithmetic on `time.Duration`-like types (`5 * time.Second`).
Recommendation: design before stage 4.

**106. Go containers**
No operations on `Go.Slice`, `Go.Map`, `Go.Array` beyond conversion: index, length, iterate, build.
Recommendation: design before stage 4.

**107. Go struct semantics**
Undecided: non-pointer structs and `Go.update` on a value; the effect of `Go.update`; method values (`db.Ping` uncalled).
Also: Go mutating a slice Kelp passed it; copying `sync.Mutex`-like structs.
Recommendation: design before stage 4.

**108. Error-constructor override file**
Its format and location (§9:370) are undefined.
Recommendation: design it, possibly sharing `kelp.pure`.

**109. Purity analysis rules**
internal/goimport/purity.go cites a decisions-goimport.md "Purity" section that doesn't exist.
The "read-only variable" rule (purelist.go:15-25) isn't in the approved design. Recommendation: write it up for approval.

### From the purity analysis (added 2026-12-20; the first two are APPROVED)

**P1. Error results (approved)**: an `error` that Kelp turns into `Fail` counts as an ordinary result, so `strconv.Atoi` is pure.

**P2. Slice parameters (approved)**: a slice parameter does not prevent purity when the call passes a Kelp array, since the conversion copies.

**P3. What a pure Go call lets the optimizer do**
A pure function can still panic or loop forever.
Recommendation: reorder and deduplicate pure calls; never drop an unused one or move one into code that would not have run it.

**P4. Exported package variables**
Treated as mutable unless listed (Unicode tables, sentinel errors).
Recommendation: a whole-program check proves them read-only without the list.

**P5. Function values**
Method values, func-typed fields and variables, and `sync.Once` initialization are not followed.
Recommendation: follow them with points-to analysis; treat `Once` like initialization.

**P6. Interface calls**
Not resolved even where the dynamic type is known; cgo functions are effectful unless listed.
Recommendation: resolve where the type is known.

**P7. Platform**
Verdicts come from the host's build-tagged files; the shipped list is validated only on the platform running the tests.
Recommendation: validate on every platform `nix flake check` covers.

## Stage 5

### Promises with no design

**110. Concurrency design**
Undefined: the `Async` effect (example uses it; text names `Task`/`scope`/`spawn`), cancellation, failure to `await`.
Also: `select` syntax, `Atom`/`Chan` APIs, type of `context()`; handlers across tasks (`runState`'s cell would race).
Recommendation: design before stage 5.

## Stage 6

### Promises with no design

**111. Pending benchmark recommendation**
typed-representation.md:452 ("I recommend rewriting the Kelp benchmark") and measurements.md:113.
Recommendation: rule on it.

**112. Development/release identity method**
"Shown to behave identically" relies on B5 differential testing, only in the unapproved typed-representation.md:366.
Recommendation: approve B5 or another method.

## Stage 7

### Semantics

**113. Test execution**
Order, parallelism and isolation of tests (especially `Go`-effect tests) are unspecified.
Recommendation: sequential, in source order.

### Missing features

**114. Test features**
No name filter, assert with message, `assertNotEqual`, expected failures, timeouts, setup, or `kelp bench`.
Recommendation: decide the set.

**115. Tooling**
No language server, REPL, doc generator (despite `///`), debugger guidance, coverage, or `kelp` command to edit `go.mod`.
Recommendation: decide which are needed for agents.

### Engineer decisions not in §14

**116. Driver restrictions**
decisions-driver.md:53 no GOOS/GOARCH (no cross-compilation), `GOWORK=off`, empty `GOFLAGS`; :13 no top-level `Rt`.
decisions-driver.md:17 output inside project; :43 local `replace` disables caching; :57 users keep a `tools.go`.
Recommendation: rule on each.

### Contradictions

**117. CLI listing incomplete**
§10's CLI block lacks `--release`, `--seed`, `-C`, `--timings`, `--no-cache`, `--out` (decisions-driver.md:10, 63).
§10:446 mentions `kelp compile-module`, which the block doesn't list. Recommendation: complete the listing.

### Promises with no design

**118. `lib/` mechanism**
Undefined: how a wrapper declares Go modules and versions; which command "adds what is missing"; versioning.
Also whether `Lib.*` is reserved like `Std.*` (architecture.md:371). Recommendation: design before stage 7.

**119. Property testing**
Undefined: iteration count, size control, generators for functions and Go types, configuration, pure-test cache interplay.
Recommendation: design before stage 7.

**120. Pure-test cache**
Location, invalidation (Go dependency or std changes) and a bypass flag are undefined.
Recommendation: design before stage 7.

## Stage 8

### Promises with no design

**121. Skills**
Format, location, scope, and how "describes the finished language" is verified are undefined.
Recommendation: design before stage 8.
