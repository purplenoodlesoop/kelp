# SPEC.md consolidation

Done 2026-12-20. Old line numbers refer to `SPEC.md` at commit `8333845`
(1,158 lines). No decision was changed.

## What was done

- Every ruling from the appended parts ("Further rules" in section 6, the
  "Approved designs" and the "Requirements of stages 1 to 7" designs in
  section 12, the extra bullets in section 9) was moved into the section on
  its subject, merged with the older text there, and the older text was
  reworded wherever a later ruling superseded it. Which ruling is later was
  read from `git log -p --follow SPEC.md`.
- Both subsections are gone. Section 9 is one account of Go import. The plan
  in section 12 keeps the stage table and, for each requirement, names the
  section that specifies it.
- Stage numbers were taken out of the language sections and appear only in
  the plan: `(stage 2)` and `(stage 5)` in the section 1 table, `(after v0)`
  for per-module Nix, `(stage 7)` on `kelp compile-module`, and "stage 4 must"
  in the coverage list. Built-today markers that were already there stay
  ("Until coverage is complete", the stage 0 emitter, the test-cache note),
  reworded without a stage number where they had one.
- "Milestone 1" and "v0", where they meant the vertical slice, became
  "stage 0". The title keeps "(v0)".

## Section numbering

Sections 1 to 14 keep their numbers and subjects. Three are renamed: 6
"Expressions and patterns" (was "Expressions"), 8 "Type classes and
derivation" (was "Type classes"), 11 "Stage 0 acceptance: the vertical slice"
(was "Milestone 1: acceptance"). Three sections are new and come after
section 14, so that existing references stay true: 15 Concurrency, 16
Standard library, 17 Tooling.

These references in other documents point at subsections that no longer
exist and should be updated (not edited here):

- `doc/decisions-check.md:62` "SPEC.md section 6, 'Further rules'": the rules
  are now in sections 2 to 7.
- `doc/decisions-check.md:76` "the 'Checker changes' item of SPEC.md section
  12": now in the plan's requirements list, with the rules in sections 3 and 9.
- `doc/decisions-goimport.md:94` "SPEC.md section 12, 'Purity of Go
  functions'": now section 9, "Purity".
- `doc/status.md:106-108` describes the unconsolidated state.

## Statements checked

531 normative statements (including table rows and the load-bearing lines of
code samples) were extracted from the old file and each was found in the new
text by a whitespace-insensitive search. Two are present twice on purpose,
as they were before: "Local bindings are not generalized" (sections 6 and 14)
and "Instances cannot be declared for inline record types" (sections 8 and
14). Section 14 lists every limitation by its own rule, so a limitation that
is also a language rule appears in both places.

## Examples corrected

1. Section 8, `Each`: old line 817, ``Each<Column, User>` is `{ Column<String>
   id, Column<Int> age }``, became `{ Column<String> id, Column<String> name
   }`. The `User` of section 4 has fields `id` and `name`, and old line 393
   adds `age` to it by an update, so it has no `age`.
2. Section 10, property test: old line 1057, `reverse(reverse(items))`,
   became `Array.reverse(Array.reverse(items))`. The standard-library
   convention (old line 851) qualifies functions by module and renames the
   prelude's unqualified names.

No example still used a 32-bit `Int`, a trailing-comma error or an old module
name; those had been fixed before.

## Passages removed or rewritten as superseded

1. Old 4-6: "This document is the contract for the first milestone, a
   vertical slice: parse, type-check, emit Go, import a real Go package, run a
   small HTTP service." Superseded by the plan, old 758-768 (stages 0 to 8,
   stage 0 "Done", stage 2 done when "Every construct in this document has
   conformance tests").
2. Old 18: "row-polymorphic records". Superseded by old 173-176: "A record
   declaration makes a distinct type ... A record type written inline ... is
   structural, and row polymorphism works over inline record types."
3. Old 34-35: "Lower-case identifiers ... name values, fields, ...". Kept, and
   completed by old 916-917: "Record labels may start with a letter of either
   case ...".
4. Old 43: "strings (`"..."` with `\n \t \" \\ \u{...}` escapes". Superseded
   by old 352-353: "Escapes in strings and characters: `\n \t \r \0 \" \' \\
   \$ \u{...}`."
5. Old 44: "interpolation `"hello ${name}"`, which uses `Show`". Kept,
   narrowed by old 354-355: "inserts a `String` as it is, without quotes".
6. Old 58: "the line ends with a binary operator". Kept, narrowed by old
   324-325: "a line ending in `>` does not".
7. Old 276: "`+ - * / %` and unary `-` from `Num`". Superseded by old
   397-398: "`Num` has `+ - * /` ...; `Integral` adds `%`".
8. Old 279-280: "An integer literal whose type is otherwise unconstrained
   defaults to `Int`; a float literal is always `Float`." Superseded by old
   310-311 ("An unconstrained number defaults to `Int` only when its
   constraints are all among `Num`, `Eq`, `Ord` and `Show`; otherwise a type
   must be stated") and old 358-359 ("a literal takes the type expected of
   it, so `Float32 x = 1.5`"). "Always `Float`" now reads "a float literal
   whose type is otherwise unconstrained is `Float`". See "For the owner" 2.
9. Old 286-287 (division by zero), 342-343 (literal out of range at run
   time), 377-378 (forcing a lazy value from inside itself), 395-396
   (`unreachable`), 511-513 (failed nil check): each said it "stops the
   program". Superseded by old 316-319: "Crashes fail the task, not the
   process. Wherever this document says a failure stops the program (...), it
   fails the current task". Each now says it crashes and points to section
   15. The bridging sentence "Wherever this document says ..." was dropped,
   since no passage says that any more.
10. Old 853-855: "A program stops only on integer division by zero, a failed
    nil check at the Go boundary, a literal out of range at run time, or a
    compiler bug." Superseded by old 316-319 (which also names `unreachable`
    and forcing a lazy value from inside itself), old 344 (explicit
    `fromInt`), old 1006-1007 ("A `retry()` in a transaction that has read
    nothing is a crash"), old 1009 (Go panics fail the task) and old
    1142-1144 (two crashes cannot be contained). Section 15 "Crashes" gives
    the union as the one list. This is a judgement call: the old sentence
    claimed to be exhaustive and the later rulings added cases to it.
11. Old 481: "| other numeric types, channels, generics | not yet importable;
    required by stage 4, see 'Complete coverage' |". Superseded by old
    939-944 (numbers by width, `Chan<a>`, `Go.Any`, untyped constants,
    `unsafe.Pointer`), old 911-912 (generics) and old 957-959 (arrays,
    anonymous structs, complex numbers). The built-today status survives in
    old 516-519, "Until coverage is complete, ...", which is kept.
12. Old 491-493: "The full rule is under 'Purity of Go functions' in section
    12. Until stage 4 every call has the effect." The pointer went, since the
    rule is now in section 9; the second sentence reads "Until the purity
    analysis is built, every call has the effect", with stage 4 named in the
    plan.
13. Old 633-634: "Source roots are the project directory ... and the embedded
    standard library." Completed by old 831-833: wrappers "ship with the
    compiler as a source root next to the standard library". Moved to
    section 3.
14. Old 649: "(after milestone 1)" on the Kelp package manifest. Superseded
    by section 13, which lists the manifest under "Later".
15. Old 664-665: a pure test's result "may be cached by the hash of its module
    and transitive imports". Superseded by old 1071-1073: the cache "is keyed
    on the test's module, its imports, the standard library and the Go
    dependencies".
16. Old 693-694: "The uniform boxed representation of the first milestone is a
    stepping stone and must not survive it. The second milestone replaces it,
    and is measured." Superseded by the plan, old 760-761 (stage 0 done; stage
    1 deletes the boxed emitter). Section 10 points to the plan, and the plan
    says stage 1 replaces it and is measured.
17. Old 703: "`Option` of a pointer-like type: a nil-able pointer", listed with
    the representation used in both modes. Narrowed by old 689-691: "the
    nil-able pointer layout of `Option` applies to release builds only". The
    bullet now says so.
18. Old 728, heading "Milestone 1: acceptance", and old 588-590, "Emitted Go
    (v0 representation)" / "v0 favours". Renamed to stage 0 after the plan's
    row 0, "Vertical slice (section 11)".
19. Duplicates merged into one statement: field order (old 370-371 and
    798-800); purity (old 485-493, 823-826, 961-970); wrappers (old 831-837
    and 1080-1083); `main` (old 444 and 881); documentation comments (old
    46-47 and 363-365); `opaque` and requirement aliases (old 169-172 and
    366-367); local recursion (old 281-282 and 375-376); `select` (old 985
    and the stray fragment at old 1050-1051); error-value facts (old 497-501
    and 945-946); reading struct fields (old 504-507 and 926-927); cgo (old
    838-841 and 955-956).

## For the owner

1. **Newline rules conflict for `x =` followed by a line starting with `(`.**
   Old 57-59: "A newline ends a step unless ... the line ends with a binary
   operator, `,`, `=` or `->` ...". Old 59-60: "A line that begins with `(`,
   `[` or `-` always starts a new step." For `x =\n (a, b)` the two disagree.
   `doc/decisions-syntax.md` says the previous-line rule wins, and
   `doc/open-questions.md` entry 15 (approved) asked for the code's rules in
   section 2, but only part of them was recorded. Both sentences are kept as
   they were. Recommendation: state that the rules about the end of the
   previous line take precedence over "always starts a new step".
2. **An unconstrained float literal has no stated type.** Old 279-280: "a
   float literal is always `Float`." Old 358-359: "a literal takes the type
   expected of it, so `Float32 x = 1.5`" (entry 44: "type float literals like
   integers"). Old 310-311 lets an unconstrained number default only to
   `Int`. The later rule clearly wins where a type is expected; for the
   unconstrained case nothing later says anything, so the new text keeps the
   old answer: "A float literal whose type is otherwise unconstrained is
   `Float`." Recommendation: confirm that, and say whether the defaulting rule
   applies to float literals at all.
3. **Do written instances on declared records take precedence over derived
   ones?** Old 791-793: "When no instance is written for a type, instance
   resolution uses the instance for its view ...; a written instance for a
   variant type takes precedence." It dates from when records could not have
   instances; old 173-175 now says "a declared record may have its own
   instances". Kept as written. Recommendation: "a written instance takes
   precedence".
4. **"No cgo" under the compiler.** Old 551-552: "Go module `kelp`, Go 1.23 or
   newer, standard library plus `golang.org/x/tools`. No cgo." Old 838-841:
   "Go packages that use cgo are supported." It most likely means that the
   compiler itself uses no cgo, but it does not say so. Kept as written.
   Recommendation: "The compiler itself uses no cgo."
5. **Settled-design row "Foreign data".** Old 25: "Go values stay opaque;
   conversion is explicit." Against it: old 957-958, "anonymous Go structs are
   ordinary Kelp records"; old 920-922, Go named numeric types have
   arithmetic and literals; old 490-492 and 967-968, "when the call passes a
   Kelp array", which reads as an implicit conversion at a call. Kept as
   written. Recommendation: "Go named types are opaque; conversions between
   Kelp and Go collections copy", and say whether a Kelp array may be passed
   directly to a slice parameter.
6. **The `Go.update` example may not type-check.** Old 895, as a step on its
   own: `Go.update(server, { Addr = ":9090" })`. Old 926-927: "A struct held
   by value is an immutable snapshot: ... `Go.update` returns a new value";
   old 267-269: a non-final step that is not `Unit` is the error "result
   discarded". If `server` is held by value the line is an error; if
   `Http.Server` must be held by pointer (old 929), it is unclear what
   `Http.Server({ ... })` returns. Kept as written. Recommendation: bind the
   result (`updated = Go.update(server, ...)`) or show how a pointer is made.
7. **Section 14 says no stage is built.** Old 1110-1111: "the stages of
   section 12 and the items of section 13 are not built yet." Old 760: stage 0
   is "Done". Kept as written. Recommendation: "stages 1 to 8 and the items of
   section 13".
8. **Designed features with no stage named in the spec.** The plan names a
   stage for laziness, derivation, numeric types, the checker rules, the
   standard library, Go coverage, purity, cgo, structured concurrency,
   channels, goroutines, release builds, the test cache, property testing,
   `lib/`, per-module Nix and skills. It names none for: 64-bit `Int` with
   `Int32`; distinct declared records and their conversions; accepted
   trailing commas; crashes failing the task and `Task.attempt`; `finally`
   and `using`; `Atom`, transactions, `retry()` and failing transactions;
   cancellation; the `State` lock and its elision; `abort` from inside a
   task; record-update typing; recursive declared records; decoder depth
   limits; `Debug.log`; `kelp doc`, `kelp deps`, `kelp bench`. `doc/status.md`
   orders the first three before the typed emitter is finished and puts
   several concurrency items in stage 5, but the spec does not. Nothing was
   assigned. Recommendation: name a stage for each in the plan.
9. **The coverage list still asks for designs.** Old 547: "The design of each
   is proposed to the owner before it is built." Old 890-959 holds approved
   designs for most items on that list. It is unclear whether this applies
   only to items with no approved design. Kept as written. Recommendation:
   "Items whose design is not in this section are proposed to the owner
   before they are built."
10. **The spec and the audit record disagree in four places.**
    `doc/open-questions.md` says every entry was ruled on as recommended
    unless its heading says otherwise. The spec differs from these
    recommendations: entry 113 recommended running tests "sequential, in
    source order", while old 1067 says "pure ones in parallel, ones with the
    `Go` effect one at a time"; entry 66 recommended "allow `Type(..)`",
    while old 401 says "Importing a type brings its variants"; entry 17's
    `import M as A (x, y)` and entry 15's "previous-line rules still apply"
    were approved but are not in the spec. The spec text is kept.
    Recommendation: confirm that the spec is right in each case, and add the
    two missing rules if they were meant to be included.

## Rulings

The owner ruled on all ten points on 2026-12-20, each as recommended above;
the results are in `SPEC.md`. Point 8 (features with no stage in the plan)
was settled the same day: each now has a stage in the plan table of section
12.

## Syntax revision, 2026-12-21

Five surface-syntax decisions by the owner, written into `SPEC.md`. Decided,
not implemented: the compiler, `std/`, `examples/`, `tests/`,
`doc/example.kelp` and the README image keep the previous syntax.

1. Result type first: `[Result] [{ requirements }] name(parameters) { body }`;
   no result type when nothing is returned; no trailing `-> Type`.
2. `()` is the unit value and type; the name `Unit` is gone.
3. Named fields in parentheses: `type User(String id, String name)`, built as
   `User(id = "1", name = "Ann")`; braces of `type` list only variants.
4. A top-level name beginning with `_` is private; `export` survives only in
   `export import M (names)`.
5. The sample effect is `UsersRepository`.

### Rules rephrased where the meaning could have shifted

Line numbers are those of `SPEC.md` just before this revision.

1. Identifiers (old 44-46). Before: "Lower-case identifiers
   (`[a-z_][A-Za-z0-9_]*`) ... Upper-case identifiers (`[A-Z][A-Za-z0-9_]*`)".
   After: `_*[a-z][A-Za-z0-9_]*` and `_*[A-Z][A-Za-z0-9_]*`, "the first letter
   after the underscores decides ...; `_` on its own is not a name". Shift:
   `_Row` was a lower-case name and is now a type name; `_1` was a name and no
   longer is.
2. Keywords (old 49-50). Added: "`export` appears only in the re-export form
   `export import M (names)`." The count stays 12.
3. Visibility (old 135-138). Before: "Only declarations marked `export` are
   visible to other modules. Exporting a type exports its variants, except for
   an opaque type (section 4). Instances are always exported. An exported
   function that mentions an unexported type is an error." After: "A
   top-level name that begins with `_` is private to its module; every other
   top-level name is visible ... A visible type makes its variants visible,
   except for an opaque type ... Instances are always visible. A visible
   function that mentions a private type is an error." The rule keeps the
   word "function", as before, although `doc/decisions-check.md` applies it to
   constants, types, effects and classes too.
4. Entry point (old 143-145). Before: "`export { Go, Async } main() -> Unit`.
   It is `() -> Unit`". After: "`{ Go, Async } main()`. It takes no
   parameters, returns nothing (its type is `() -> ()`)".
5. Stated types (old 233-234). Before: "Every top-level function states its
   parameter and result types; they are not inferred." After: "... states its
   parameter types and its result type, which is not written when the
   function returns nothing; they are not inferred."
6. Type bodies (old 224-226). Before: "A `type` body is a record when its
   members are `Type name` and a variant list when its members are
   capitalized names." After: a declared record lists its named fields in
   parentheses and has no braces; the braces of `type` list only variants.
7. Named variant fields (old 380-382). Before: "A variant's named fields may
   be used by name when constructing and matching, `Circle(radius = 1.0)`."
   After: "fields declared with a name are given by name ... unnamed ones stay
   positional", and in patterns "`Circle(radius)` binds the field `radius`
   ...". Shift: naming went from allowed to required when constructing.
8. Go values (old 710-712). Before: "A Go type name applied to a record
   creates a value of that type: for a struct the record gives fields (the
   rest are zero), for an interface it gives one function per method."
   After: "A Go struct or interface is created the way a declared record is,
   by naming its fields after the type's name: `Http.Server(Addr = ":8080",
   Handler = mux)` ...". Also old 707 `Type({ ... })` became
   `Type(Field = value, ...)`.
9. Go named numbers (old 650-651). Before: "`Time.Duration(5)` converts, in
   the same form that creates a struct." After: "`Time.Duration(5)`
   converts." The dropped clause compared it with the `Type({ ... })` form,
   which no longer exists.
10. Opaque (old 279-281). Before: "`export opaque type Email { Email(String) }`
    exports the type without its variants ... `opaque` is written only as
    `export opaque type` on a variant type." After: "`opaque type Email {
    Email(String) }` makes the type visible without its variants ... written
    only as `opaque type` on a variant type."
11. Conversion (old 261-262). Added after "`User(rename(user))`, when the
    fields match exactly": "this cannot be confused with construction, which
    always names its fields."
12. Interfaces and `kelp doc` (old 850, 865, 917, 1291). "exports", "exported
    types", "exported API", "exported signatures" became "makes visible",
    "visible types", "visible API", "signatures ... of a module's visible
    names".
13. Built-in effects table (old 493-495). Signatures in the new order:
    `Result<e, a> { r } try(...)`, `s get()`, `put(s)`,
    `(a, s) { r } runState(...)`, `assert(Bool)`, `assertEqual(a, a)`.
14. New layout rule in section 2: a top-level line that is not an import or
    a keyword declaration begins with a type, requirement braces or a name;
    requirement braces hold bare names, an inline record type holds
    `Type name` members.

Mechanical changes not listed above: `Unit` became `()` (grammar comment,
built-in types, "result discarded", `if` comment, Go results, `Go.update` on
a pointer, the stage 0 representation); `Users` became `UsersRepository` in
every sample and in the "functions passed to Go" rule; all samples use the new
order. Section 11 still says "the `Users` effect example", because it
describes `examples/users` as built in stage 0.

### For the owner

1. **Mixed named and unnamed fields.** Decision 3 says named fields go by name
   and unnamed ones by position, but not whether one variant (or record) may
   have both. Recommendation: forbid mixing; a variant is all named or all
   positional.
2. **Brace patterns on declared records.** Section 6 keeps `{ id, name } =
   user` and "record `{ field, other = p }`". Whether a declared record matches
   only as `User(id, name)` is open. Recommendation: allow both, the brace form
   as the row-polymorphic view.
3. **Positional patterns on named fields.** The sample `Circle(_) | Rect(_, _)
   -> e` (section 6) is kept, but `Circle(radius)` now binds by name, so `_` in
   a named slot is unexplained. Recommendation: `_` may stand for any field
   positionally; other names bind by name.
4. **Shorthand when constructing.** `User(id, name)` meaning `id = id` would
   collide with the conversion `User(plain)`, while `Circle(radius)` is a
   shorthand in patterns. Nothing was added. Recommendation: no shorthand in
   construction.
5. **Brace literals of declared records.** "A record literal takes the
   declared type expected of it" still stands (`User admin = { id = "1", name =
   "Ann" }`), so there are two ways to build a `User`. Recommendation: keep it,
   or say construction is the only way.
6. **Braces at the start of a declaration.** Not settled: `{}` (no
   requirements or the empty record type?), a function-type result that starts
   with requirement braces (`{ Go } (Int) -> Int f()`), and writing `()`
   explicitly as a result. Recommendation: `{}` is never a result type there;
   parenthesize function-type results; `()` as a result is an error.
7. **Typed lambda parameters and typed bindings.** `(Int x) -> x + 1` and
   `User admin = ...` keep type-first order; decision 1 covers declarations
   only. Recommendation: confirm they are unchanged.
8. **`value.field` on declared records.** Section 6 says it "reads a named
   field only on a type with a single variant", yet `user.name` on a declared
   record is the field-access sample. Recommendation: say field access works
   on declared and inline records and on single-variant types.
9. **Derivation views.** `Record<fields>`, `Field`, `Variants` and `Case`
   describe types, not declaration syntax, so the parentheses should change
   nothing. Recommendation: confirm, including that named variant fields
   appear with their labels.
10. **Private names elsewhere.** Open: `opaque type _Email` (private and
    opaque); instances for a private type (instances are "always visible");
    leading `_` on fields, variants, operations and methods; whether the
    visible-mentions-private rule covers more than functions. Recommendation:
    privacy applies to top-level names only; instances of private types are
    usable only where the type is.
11. **Names without a letter.** Under "the first letter after the underscores
    decides", `_1` or `__` are no longer names, though the old lexical rule
    allowed them. Recommendation: confirm that a name needs a letter.

### Rulings, 2026-12-21

The owner ruled on all eleven points. Ten were ruled as recommended; point 5
was ruled differently. Line numbers are those of `SPEC.md` just before the
rulings were written in.

1. A variant is all named or all positional; mixing is an error. A declared
   record's fields are all named.
2. A declared record can be destructured both ways, `User(id, name) = user`
   and `{ id, name } = user`.
3. In a pattern for named fields, `_` stands for a field by position; any
   other name binds the field of that name; `field = pattern` renames or
   matches further.
4. No shorthand when constructing; `User(plain)` is always the conversion.
5. **Ruled differently from the recommendation.** A declared record is built
   only with its constructor; a brace literal always makes an inline record.
   Before (old 410-411): "A record literal takes the declared type expected
   of it; it is the only expression that converts to a declared record type
   on its own (section 4)." After: "A brace literal always makes an inline
   record; it never takes a declared record type expected of it. A declared
   record is built only with its constructor, `User(id = "1", name = "Ann")`
   (section 4)." Before (old 292-295): "... which always names its fields.
   Only a literal converts on its own (section 6, 'Records and variants'). A
   type error caused by a missing conversion offers it as a fix." After: "...
   which always names its fields. A type error caused by a missing conversion
   offers it as a fix. A brace literal where a declared record is expected is
   that same error; when the literal writes its fields out, the fix offers
   the constructor form, `User(id = "1", name = "Ann")`." Before (old
   305-306): "a record literal takes its external names from the type expected
   of it". After: "... from the inline record type expected of it". Sample
   fixed: old 370, `User admin = { id = "1", name = "Ann" }`, became
   `User admin = User(id = "1", name = "Ann")`. Record update on a declared
   record still keeps the declared type.
6. At the start of a declaration `{}` is never a result type, a function-type
   result is written in parentheses, and `()` as a result type is an error.
7. Typed lambda parameters and typed bindings keep type-first order.
8. `value.field` works on declared records, inline records and single-variant
   types with named fields. Before (old 421-422): "`value.field` reads a named
   field only on a type with a single variant." After: "`value.field` reads a
   field of a declared record, of an inline record, or of a type with a single
   variant whose fields are named."
9. Derivation's views describe types, not syntax: a declared record is
   `Record<fields>`, and a variant's named fields appear with their labels.
10. The underscore applies to top-level names only; an instance for a private
    type is usable only where the type is; `opaque` with `_` is allowed and
    redundant. Before (old 154-155): "A visible function that mentions a
    private type is an error." After: "A visible declaration (function,
    constant, type, effect or class) that mentions a private type is an
    error." The plan's checker-rule line was changed the same way.
11. A name needs a letter: `_1` and `__` are not names; `_` alone is the
    wildcard.

#### For the owner

1. **No parenthesized type in the grammar.** Ruling 6 writes a function-type
   result in parentheses (`((Int) -> Int) adder(Int n)`), but the grammar of
   section 5 has only tuples of two or more and `()`. Recommendation: add
   `( Type )` as grouping to the grammar.
2. **How `Case` represents positional fields.** The spec gives `Case<label,
   fields, rest>` and fields built from `Field<label, t, rest>`, which needs a
   label; it never says what a positional field's label is. Recommendation:
   positional fields are labelled by position, `"0"`, `"1"`, and so on.
3. **`_` mixed with names in one pattern.** For `Rect(height, _)` the name
   binds `height` and `_` stands for the second field by position, which is
   `height` again. Recommendation: `_` counts positions only among the `_`s
   written before any name, or mixing them is an error.
4. **Private effects and classes in visible declarations.** Ruling 10 forbids
   mentioning a private type; `doc/decisions-check.md` also rejects a private
   effect or class. Recommendation: the rule covers private types, effects
   and classes.

The four further points raised while writing those rulings down were ruled
on the same day, each as recommended: `(Type)` is grouping in the type
grammar; positional fields are labelled by position in derivation; a pattern
for named fields is either positional or by name, and mixing `_` with names
is an error; a visible declaration may not mention a private type, effect or
class.

## One form for products, 2026-12-22

The owner found products, sums, newtypes and records confusing and full of
special cases. The cause was three ways to write a product (declared records,
inline brace records, tuples), each with its own rules. They are now one:
a list of fields in parentheses, with or without a type name in front.

Superseded:

| Before | After |
|---|---|
| Inline records in braces, `{ id = "1" }`, type `{ String id }` | Anonymous records in parentheses, `(id = "1")`, type `(String id)` |
| Open record type `{ String name \| r }` | `(String name \| r)` |
| `{ ...user, name }`, which kept the declared type when the fields stayed the same | `User(...user, name)`; a product has the type it is written with |
| `User(plain)` converts an inline record | `User(...plain)` |
| No shorthand when constructing (point 4 of 2026-12-21) | A bare `name` means `name = name` when building and when matching |
| Patterns over named fields either positional or by name (point 3 of 2026-12-21) | By name only; `Rect(_, _)` becomes `Rect(...)` |
| Fields a pattern does not mention are ignored | Skipped only with `...`; otherwise an error |
| `{ id, name } = user` on a declared record (point 2 of 2026-12-21) | `User(id, name) = user` only |
| `opaque type Email { Email(String) }`, on variant types only | `opaque type Email(String)`, on either form |
| A declared record's fields are all named | `type Email(String)` is allowed; records and newtypes are one-variant types |
| Rules telling a brace record from a block and from requirement braces | Gone; braces never hold data |
| `Go.update(server, { Addr = ":9090" })` | `Go.update(server, (Addr = ":9090"))` |

Consequences written in because the rules require them:

- In an anonymous product `(id, name)` is a tuple, so the shorthand applies
  only after a type name.
- `...value` takes fields by name, and a declared type keeps its own external
  names.
- In derivation a one-variant type named after itself is viewed as
  `Record<fields>`, as declared records were, and tuples are viewed the same
  way.

### For the owner

1. **JSON of a newtype.** Unnamed fields encode as an array, so
   `Email("a@b.c")` would encode as `["a@b.c"]`. Recommendation: a type whose
   one variant has a single unnamed field encodes as that field alone.
2. **Updating a Go struct held by value.** `Go.update(value, (Field = x))`
   works, but `P.T(...value, Field = x)` would match every other update.
   Recommendation: allow the second for values and keep `Go.update` for
   pointers only.
3. **A constructor with named fields as a function.** `Array.map(items, Some)`
   works; whether `User` alone is a function is not said. Recommendation: it
   is not, because its fields go by name; write `(id, name) -> User(id, name)`.

The owner ruled on all three the same day, each as recommended; none is open.

## Requirements in brackets, 2026-12-22

The owner moved requirements from braces before the name to brackets right
before the parameters, everywhere, so that the result type and the name stand
together and braces hold only code and members.

| Before | After |
|---|---|
| `String { Show<a> } describe(a value)` | `String describe[Show<a>](a value)` |
| `{ Go, Async } main()` | `main[Go, Async]()` |
| `{ Eq<a> } class Ord<a>` | `class Ord<a>[Eq<a>]` |
| `{ Show<a> } instance Show<Option<a>>` | `instance Show<Option<a>>[Show<a>]` |
| `{ Go, r } (a) -> b`, `{} (a) -> b` | `[Go, r] (a) -> b`, `[] (a) -> b` |
| `type App = { UsersRepository, Go }` | `type App = [UsersRepository, Go]` |

What requirements mean did not change. Nothing is open.

## Variants separated by `|`, 2026-12-22

The owner objected that type declarations mixed `{` and `(`. Braces are gone
from them: fields are always in parentheses and alternatives are separated by
`|`, as in patterns.

| Before | After |
|---|---|
| `type Plan { Free, Paid(Int seats) }` | `type Plan = Free \| Paid(Int seats)` |
| `type User(...)` is short for `type User { User(...) }` | `type User(...)` is the only form for one variant |
| `type Token { Raw(String) }`, a single variant with another name | Removed; write `type Token(String)` |

Consequences written in: a type with one variant and no fields is `type Stop`;
every one-variant type is viewed as `Record<fields>` in derivation.

## One unnamed field at most, 2026-12-22

| Before | After |
|---|---|
| A variant could have several unnamed fields, `Rect(Float, Float)` | Several fields are always named; a single one may be unnamed; tuples are unchanged |
| `Some(1)` encodes as `{"Some": [1]}` | `{"Some": 1}`; only tuples encode as arrays |

Reason: unnamed fields exist for wrappers and tuples; several of them in a
declared type let values be swapped by position. Nothing is open.

## One way of doing things, 2026-12-22

The owner asked that everything be written in one way, and that concurrency
be light.

| Before | After |
|---|---|
| `find(id)`; operations in scope unqualified | `UsersRepository.find(id)`, also in handler arms |
| `Fail`'s operation is `fail` | `Fail.raise`; `fail(x)` is a prelude function |
| `insert` through an import list, or `Map.insert` | `Map.insert` only |
| `Array.map`, or `map` from `Functor` | `Functor.map` only |
| `(a) -> b`, `[r] (a) -> b`, `[] (a) -> b` | `b fn(a)`, `b fn[r](a)`, `b fn(a)` |
| A parameter's function type without brackets performs any effect | It is pure; a row variable says otherwise |
| `(String name \| r)`, and a declared type converting to an anonymous one by itself | Neither; `(...user)` converts |
| External names in anonymous record types | Only in declared types |
| `State` with `get` and `put`, one lock per `runState`, taken by arms | Atomic `get`, `update`, `modify`; no locks |
| `Atom`, `Transaction`, `atomically`, `retry()` | Removed |
| `finally` and `using` | `using` |

Written in because the rules require it: `State.modify`, which returns a value
with the change, since `update` alone cannot take a number or an item out; a
module and an effect may share a name; `Each` carries external names over.

Class and effect stay separate: a class's operations are chosen by the type,
once for the program, and are pure; an effect's are chosen by the caller.

### For the owner

1. **Partial application**, `add(_, 1)`, beside the lambda `(x) -> add(x, 1)`.
   Ruled on the same day: removed. Nothing is open.

## Gaps found while building the checker, 2026-12-22

Ruled on by the owner, each as recommended:

1. `Integral` is among the constraints that let an integer literal default to
   `Int`, so `5 % 2` needs no type.
2. A function is accepted where one with more requirements is expected, not
   only a pure one, also nested in parameters and results.
3. An opaque type's fields may mention a private type.
4. Go's `int` behind a pointer is `Go.Int`, as in slices and maps.
5. `unreachable(message)` is built in stage 1.

## Gaps found while building the parser, 2026-12-22

Ruled on by the owner, each as recommended.

Changed from what the parser did first: `[first, ...]` is allowed; a type test
may use `_`, `Os.PathError _ -> e`; a decimal number has no leading zero; two
effects of one name in a handler are told apart by types, and an ambiguous arm
is an error.

Confirmed and written in: a `///` that documents nothing is an error; a bare
name takes no guard; `...` works in tuple patterns; `(A | B) as x` needs its
parentheses; effect operations have no requirements; an empty import list is an
error, and a re-export may list functions but not rename the module; the full
layout rule of multi-line strings; variants that fit on one line are joined,
so the `Shape` sample in section 4 has a third variant.

## Six more gaps from the parser and the checker, 2026-12-22

Ruled on by the owner, each as recommended: `[...]` alone is an error; an
exponent has no leading zero; every way through an arm that must `abort` is
written as `abort`; a constructor with named fields cannot follow `|>`; a case
that needs a value of `Never` needs no arm; external names may not collide.

## Standard library API, 2026-12-22

The owner approved the draft in `doc/std-api/` with all 21 recommendations;
its README lists them. What it changed in `SPEC.md`:

| Before | After |
|---|---|
| `Some(1)` encodes as `{"Some": 1}` | `Option` encodes as its value or `null`; other variants are unchanged |
| `Json.encode` fails with `Fail<JsonError>` | Pure; NaN and the infinities are `null` |
| A module `Lazy` | None; `lazy` and `force` are in the prelude |
| No home for time, files, randomness, logging | `Time`, `File`, `Random`, `Log` |
| Sending on a closed channel unspecified | `Chan.send` returns `False` |
| Signals unspecified | The first SIGINT or SIGTERM cancels `main`'s scope |
| What a benchmark is unspecified | A function that requires `Bench` |

Making fixed-size Go arrays is decided with stage 4.

## Duplicates of `Go` and `Async`, and dates, 2026-12-22

Ruled on by the owner, each as recommended:

1. A row counts `Go` and `Async` once however often they occur, since nothing
   handles them. Before, `a f[Go, r](a fn[r]() action)` rejected an action that
   used `Go`. Every other effect keeps scoped duplicates.
2. `Time` starts without calendar dates and time zones; they are added when the
   first rewrite needs them.

## Two points from code generation, 2026-12-22

Ruled on by the owner, each as recommended: `Fail<Array<String>>` and
`Fail<Go.Slice<String>>` must never reach each other's handler although both
types are `[]string` in Go, to be fixed before stage 4; and a tail call through
a function value or a class constraint may use the stack, listed as a
limitation.

## Three points on patterns, 2026-12-22

Settled with the recommended reading while building: the first matching
alternative decides the names a guard sees; an unreachable alternative is an
error; on a `Go.Any`, `Int` matches `int64` and `Go.Int` matches `int`.

## Points from the number types, 2026-12-22

Settled with the recommended reading while building: Go's named number types
have no `Show`; a `rune` that is not a character crashes at the boundary;
interpolating a type variable goes through `Show`. Left for stage 4: a function
in `Std.Go` that turns a Go named number into an `Int`, and `uintptr`, decided
together with `unsafe.Pointer`.

## Points from building the prelude, 2026-12-22

Settled while building: `Hash` joins the constraints that let an integer
literal default to `Int`, so `Set.fromArray([1, 2])` compiles; `Hash.hash`
takes a seed, which keeps it pure and lets collections protect themselves
against crafted keys; a Go map whose keys Go cannot compare is a compile error.
Library modules may call pure Go functions from small natives until the checker
uses the purity results.

## Points from the tooling, 2026-12-22

Settled while building and recorded in `doc/decisions-driver.md`. Two are
limits, now in `SPEC.md`: a pure test that times out runs on until the run ends,
and tests that reach Go code through a local `replace` are not cached.

## Points from Go interop and concurrency, 2026-12-22

Settled while building; the details are in `doc/decisions-goimport.md`,
`doc/decisions-check.md` and `doc/decisions-emit.md`.

Go interop: `Go.arrayToFixed(items)` makes a fixed-size array and takes the size
from where it is used; `Go.Array<Byte, 32>` states a size where a container
needs one; a member with the nullable fact gives an `Option`; declared Kelp
types cannot be keys of Go maps. Calling a pointer method on a struct held by
value, which would change a copy and lose the change, is to be a compile error,
as is writing through a generic function to a copy of a slice.

Concurrency: a handler's arm runs under the cancellation of the task that
performs the operation; a call from Go is not tied to the scope that passed the
function, so requests in flight finish after a SIGINT; a program ended by a
signal exits with 128 plus its number; when both the use and the release of
`using` fail, the first failure wins, except over a cancellation.

## Derivation, 2026-12-22

Section 8 now shows the parts as they are declared in the prelude, with `Eq`,
`Show` and a JSON encoder as examples. Three gaps were closed as recommended;
the rest was settled while building.

1. **What an instance builds and matches.** `Record`, `Field`, `NoFields`,
   `Variants`, `Case` and `NoCases` are ordinary types of the prelude. A
   label's text comes from the class `Known`, whose method needs no value:
   `Label<label> label = Known.label()`.
2. **How fields are written.** `Label.form` is `Bare`, `Single`, `Unnamed` or
   `Named`, so an encoder tells `Email("a@b.c")`, a tuple and an object apart.
3. **The type's name.** `Record` and `Variants` have a label of their own, the
   name of the type. It is empty for a tuple and an anonymous record.
4. `Label.external` is the external name as written, apart from `name`, so that
   a naming policy leaves it alone.
5. The view has one more label than the old text said, `Record<label, fields>`,
   and `Known` gives a `Label`, not a string.
6. An opaque type is not derived in its own module either.
7. A class with an instance for only one of `Record` and `Variants` is derived for
   that kind of type only.
8. A type parameter of a higher kind: the instance is derived for the
   constructor it is used with, `Wrap<Option>`, since a requirement like
   `Show<f<Int>>` cannot be stated.
9. The prelude's written instances for `()`, `Option`, `Result`, `Array` and pairs
   stay: they mean the same as derived ones and are faster.
10. `Each` of an opaque type is an error outside the type's module, since it would
    show its fields. `Each<f, T>` cannot be used in the declaration of `T` itself.
11. An instance without a body, `instance Eq<Pin>`, takes the derived instance
    for an opaque type, in the type's module only. Otherwise the module writes
    `eq`, `compare` or `hash` by hand, lines that say nothing.
12. Derived instances are written out in development builds as well, from the
    bodies of the class's instances for the view types. This is the one place
    where a module's code depends on another module's bodies.

In section 14: a class whose method has an effect of the class parameter is not
derived.

## Declared purity, 2026-12-22

Section 9 ("Purity", "Facts") has `Go.pure(reason, action)`, with which modules of
`Std` and `Lib` declare Go code pure that the analysis cannot prove. `kelp doc`
marks what rests on it and `kelp doc --trusted` lists every use (section 10).

## Effects as a type argument, 2026-12-22

A type parameter could stand for effects, but no such type could be written
out. A list of requirements is now a type argument, `Route<[Store, Go]>`, as is
an alias of one, `Route<App>`; `Route<[]>` says none, the one place where an
empty list is allowed (sections 2 and 5).

## Relying on Nix, 2026-12-22

The owner: deep Nix integration means using Nix for what it already does, not
building a second mechanism. The planned manifest for third-party Kelp packages
is gone, because a package is a flake input; and `kelp.lib.project` makes a
whole project from one call (section 17, "Projects").

## A point from the island rewrite, 2026-12-22

`Option` is declared `None | Some(a)`, so that `None` sorts before every
`Some`, as people expect. Declaring it so was preferred to a written `Ord`
that contradicts the declaration: "an earlier variant is less" has no
exception. To sort missing values last, sort by `(x == None, x)`, as the todo
example does.

## Erasing secrets, 2026-12-22

Section 9 has "Secrets": `Go.erasing` for wrappers, over Go's `runtime/secret`.
`Go.bytesGet` and `Go.bytesLength` read a Go buffer in place. "Purity" covers Go
slices that only one call sees and Go variables that nothing changes, and a fact
can call a struct type read-only. "Tooling" says that `GOOS`, `GOARCH` and
`CGO_ENABLED` choose the platform, for `kelp check` as well.

## Patterns as lambda parameters, 2026-12-22

A lambda's parameter may be an irrefutable pattern, the rule of bindings:
`((name, count)) -> ...`, `(User(id, ...)) -> ...`. The compiler always read
them; the specification did not say so. The grammar is unambiguous: a type in
a parameter is followed by a name and a pattern is not, and types take their
arguments in `<>`, so `User(` begins a pattern. Typed parameters stay names.

## Network libraries, 2026-12-22

`Lib.WireGuard`, `Lib.Network`, `Lib.Firewall` and `Lib.PacketRules` replace their
drafts. What differs from the drafts:

1. The rules of a packet filter are `Lib.PacketRules`, apart from `Lib.Firewall`,
   because `google/nftables` compiles only on Linux and apps on other systems
   evaluate the same rules.
2. A rule can only drop. A test of a number that the packet does not have holds,
   so leaving something out never gets a packet through. The library asks the
   kernel for the fragment offset before a transport header, because Linux 6.18
   takes the body of a later fragment for one and 7.3 does not.
3. Rules for incoming packets run at priority -450, before the kernel puts
   fragments together, so that the kernel is asked about the packets that
   `PacketRules.drops` is asked about. Rules for outgoing packets run at 0, after
   the host's address translation, which could otherwise lead a packet past them.
   A host that tracks connections has by then put together the fragments that a
   program sends itself, so there the kernel decides on the whole packet.
4. `PacketRules.drops` reads the packet through a function, since a wrapper shows
   no `Go.Bytes` and copying each packet is too slow.
5. `Network.run` requires `Async`, because resolving a name waits. Link-local IPv6
   addresses are added by `setAddresses` but never removed: the kernel makes some.
6. A WireGuard peer has its counters, `received` and `sent`.

Their tests run on the kernel of a virtual machine, `nix/netlibs-vm-test.nix`.

## Protocol Buffers, 2026-12-22

Section 17 ("Wrapper libraries") has `protoc-gen-kelp`. Settled while building
`Lib.Protobuf`:

1. **Names.** A method is a constant with the service's name, `islandInvite`; a
   variant of an enum has the enum's, `ColorRed`, since a module has one name for
   one thing. A message or enum inside another keeps its short name where that is
   free and gets the outer one's in front where it is not.
2. **Enums** have one more variant for numbers that the `.proto` does not name,
   `UnknownColor(Int32)`, so that nothing is lost when a newer program sent it.
3. **Unknown fields** are skipped and not kept: a program that passes messages on
   passes on the bytes.
4. **Nesting** ends at 100 levels, as `Json` has a limit; Go's own is 10,000.
5. **proto3 only.** A file in proto2 or with editions is refused by the generator.
6. **Two files of one name** in different packages are imported under their
   whole names, `import Other.Shared as OtherShared`.

## JSON without a tree, 2026-12-22

`ToJson` and `FromJson` have a second method each, `write` and `read`, over a
`JsonWriter` and a `JsonReader`. Both have a default that goes through `toJson`
and `fromJson`, so an instance written by hand still has one way to say its
form, in `Json` values, and can be a part of a derived one and the other way
round. The methods are visible because a class has no private ones. When two
keys of one object get the same name (from a written `JsonKey`, or a tag that
is also a field), the text now has both; reading takes the last, as before.

## Remote calls, 2026-12-22

`Lib.Rpc` is over `connectrpc.com/connect`. Settled while building it:

1. A client speaks gRPC over HTTP/2. A server answers gRPC, gRPC-Web and Connect
   on one port.
2. A server answers a call with JSON in JSON, by the mapping of Protocol Buffers.
   The mapping is Go's own `protojson`, so the module that `protoc-gen-kelp`
   writes also holds the compiled `.proto`, as `protoFile`, and an instance of
   `Described` for each message. `Protobuf.toJson` and `fromJson` give the same
   form outside of calls. A message type written by hand has no JSON form and
   cannot be served.
3. `connect` does not dial by itself. The first call does, and fails with
   `Unavailable`, as does a call whose connection breaks.
4. A client follows no redirect, since the target says whom to trust, and takes no
   proxy from the environment.
5. A Unix socket is made where nobody else can reach it and moved to its path
   once it has its mode.
6. A crash while answering is `Internal` for the caller, without its message, which
   goes to the log.
7. **Streams of the caller.** A handler gets them as `Incoming`, on which
   `Rpc.forEach` runs an action, as `Rpc.receive` does for a client. A client
   gives a function that sends, to `upload` for one answer and to `exchange` for a
   stream of them. The end of that function ends the stream, and its failure
   cancels the call, so that a server never takes half a stream for a whole one.
8. The one message of a call must arrive within `Limits.arrival`, 30 s. Without it,
   slow callers could hold every connection. A stream of the caller has no such
   limit, since it may be silent for long.

## Databases, 2026-12-22

`Lib.Sqlite` is over `modernc.org/sqlite`, SQLite translated to Go, so programs
need no C. Settled while building it:

1. `open` and `inMemory` require `Async`, so that a cancelled task stops waiting
   for the database and a long statement is interrupted (section 15).
2. One connection for each open database: statements of several tasks run one
   after another.
3. **Nested transactions.** One inside another is part of it. When the inner one
   fails, the outer one cannot commit, also when the failure was caught, since
   part of the inner one's work would stay otherwise.
4. **Migrations** are functions, each run once, in order and as one change, and
   counted in `user_version`. A file whose program did not count begins at 0, so
   its first steps are written with `IF NOT EXISTS`. A file that has had more
   steps than the program knows is refused.
5. Foreign keys are enforced and deleted content is overwritten.
6. A text that is a time, in a column declared `DATE`, `DATETIME` or `TIMESTAMP`,
   is read as RFC 3339: the driver gives no other form.

## Errors as a teacher, 2026-12-22

People and agents who have never seen Kelp learn it from its errors.

1. **One mistake, one error.** What follows from a mistake is not reported.
2. **Habits are answered.** Constructs and names of Haskell, Go, Rust, TypeScript
   and Python get an error that says how Kelp does it. The words stay ordinary
   names, with two exceptions: a step does not begin with `let name =`, and a
   function's result is not a type variable called `void`, `async`, `func`,
   `function`, `fun` or `def` that no parameter mentions.
3. **A fix gives a program that checks**, as far as the mistake goes; otherwise
   the error has notes only.
4. The catalogue in `internal/check/testdata/catalogue` holds a program for every
   code and habit, so that a message changes on purpose only.

## Skills, 2026-12-22

Section 17, "Skills": the tests ask that the general skill names every module of
`Std` and the wrapper skill every module of `Lib`, since a library that nobody finds
is written again. A sample may be a piece of a library file, word for word, for what
only `Std` and `Lib` may write.

## Nix is the only way, 2026-12-22

The owner: Kelp implements nothing that Nix already does. Settled with it:

- A project is a flake, and Nix is the only supported way to get and to use Kelp
  (section 17, README).
- `kelp deps` is gone. `nix run .#deps` is `go mod tidy`, told by Nix what Kelp
  code imports. A project no longer holds `kelp_deps.go`.
- `kelp test` keeps no results; section 10 had a pure-test cache. Each pure test
  is a check of the project's flake, which Nix keeps.
- The import cache is in the project's output directory, without a size cap.
- `kelp.lib.project` is the one Nix function. `kelp.lib.buildProgram`, which made
  one program, did the same with other arguments.

doc/decisions-driver.md, "What stays beside Nix", says what `kelp` still does
itself and why.

## Three gaps in the library, 2026-12-22

1. `Time.year`, `Time.month` and `Time.day` give the parts of a `Date`.
2. `Array.Descending` is a key that sorts from the largest to the smallest. It is
   a type and not a second function for sorting, so that it works for a part of a
   tuple, for `minimum` and `maximum` and for the keys of a `SortedMap`.
3. `Time.formatIn(instant, zone)` writes an instant as RFC 3339 with the zone's
   distance from UTC, named as `dateIn` is. `Time.parse` reads the same instant
   back; a distance with seconds, as before standard time, is cut to minutes.

## Points from the HTTP service, 2026-12-22

Section 15 ("Channels") has `Chan.onTimeout`, a case of `Chan.select`. A task
that owns some state waits for a message or until a moment, and `Task.timeout`
around `Chan.receive` can drop a message that arrives as the time runs out.

## Serving HTTP, 2026-12-23

`Lib.Http` and `Lib.Rpc` stand on one server, `Lib.Internal.Server`. Section 17
("Wrapper libraries") has the rule for it: only wrappers import from
`Lib.Internal`, whose modules may show Go types. Settled for `Lib.Http`:

1. A server listens without TLS, with it (1.3 only), or on a Unix socket, over
   HTTP/1.1 and HTTP/2. `Listen` is one type for both libraries.
2. The limit on open connections comes from `golang.org/x/net`, so a project that
   uses `Lib.Http` requires that module.
3. Bodies in parts are routes and requests of their own, `Http.streaming`,
   `Http.download` and `Http.exchange`, without a limit on size or time. A
   failure in the middle breaks the answer off.
4. A client follows as many redirects as its options say; with 0 the redirect is
   the answer. One from https to http is an error, and to another host go only
   headers that say what is sent and accepted.
5. A client believes certificates that the system trusts, or one that it is given
   (`Pinned`), and can send every request to a Unix socket.
6. Section 9: a function given to Go ends with the context that an argument of the
   call has, such as a request.

## Stopping in good order, 2026-12-23

Section 15 ("Cleanup") has `finally(cleanup, action)`, `Task.uncancelled(action)`
and `Task.forever()`. All three were written as `using` or `Chan.select` with
empty arguments in the first real service.

## Errors in layers, 2026-12-22

Ruled by the coordinator after `examples/todo` and `examples/uptime`: errors pass
through layers unwrapped. A function names the errors of
the layers below it in its brackets, the caller that can act on one has an arm
for it, and `mapError` goes around one call and never around another `mapError`.
`mapError` takes its action last, as every function that runs one; the old order
is an error with a fix.

## Points from running services, 2026-12-22

- Section 15 ("Stopping a program"): after its cleanup a program dies by the
  signal that stopped it. It used to exit with 128 plus the number, which
  systemd takes for a failure.
- Section 16: `File.writePrivate` and `File.createPrivateFolder`. A file or folder
  that was there with wider permissions is closed to others, and of the folders
  above, those that are missing are made private too.

## JSON of addresses and keys, 2026-12-22

`Lib.Ip.Ip`, `Lib.Ip.Prefix` and `Lib.X25519.PublicKey` are their usual text in
JSON, so that a configuration's type holds them directly and a mistake is reported
with its place, `hub.address: expected an IP address`. Private and shared keys have
no JSON.

## Kelp called from Go, 2026-12-22

The owner lifted the limitation that hand-written Go cannot call Kelp, and chose the
form of a library (section 9, "Kelp called from Go").

- **Before.** Planned was an entry function that returns a record of functions,
  `Edge library[Go, Async]() { Edge(guard = ..., setEdge = ...) }`.
- **After.** The library is the handler of an effect: `a library[Go, Async, r](a
  fn[Edge, Go, Async, r]() serve)`. Go calls the operations of `Edge`. The record
  form does not exist.
- **Why.** The functions of a returned record could not share a `State`: a field of
  type `fn[Go]` may not perform it, and the handler would have ended before Go
  calls. As a handler, a library needs no rule of its own for either, and a test
  can run it.

Settled while building it:

1. `Result<Go.Error, a>` as the result of an operation is Go's `(a, error)`, since an
   operation has no requirements of its own in which to say `Fail`.
2. What a call gets while the library starts, after it has ended, and when an
   operation crashes or aborts, and what a second call of `serve` does. A library that
   calls itself before `serve` is told so. An operation without a result returns
   silently when the library ends under it, as every function given to Go does.
3. A call opens no scope, so that a call on a packet allocates nothing.
4. The package holds all its generated code and may be written into another Go
   module than the project's.
5. An operation that C cannot call is left out of the C functions, and the header
   says so and why.

## Certificates, 2026-12-22

`Lib.Certificate` makes and reads certificates that sign themselves, over Go's
`crypto/x509`. One it makes has a name, a time and an ECDSA key on P-256, and no
extensions, not even the host's name, since it is for clients that pin its bytes.
A certificate for browsers comes from an authority and is a file for `Rpc.Tls`.

## Three points from the island rewrite, 2026-12-22

1. **`_` is a parameter** wherever one may stand, any number of times: in a
   function, an operation, a method and an instance, as in a lambda before. It
   is no name of a field.
2. **Which failure `try` takes** when there are two was the first of the row,
   which the program does not show. A type that is stated or expected decides,
   or the context when it lets only one of the two go on, the rule that a
   handler's arm has; otherwise it is an error (section 7). It holds for every
   function and value that takes one effect out of a function's. Of what an
   action given to `mapError` fails with, the type that `mapError` fails with
   itself passes through.
3. **`${}` waits for the type** of its part to the end of the definition. It
   chose `Show` for a String whose type came from a failure, and printed quotes.
## Points from hunting bugs, 2026-12-22

1. Section 7: an arm must `abort` when the operation's result is a type that no
   parameter mentions. `a pick(a left, a right)` gives its arm values to return.
2. Section 7, "Several effects of one name": the type of a number literal is known
   to be a number, so it never reaches `State<String>` or `Fail<String>`.
## Three points about Go values, 2026-12-22

Settled with the recommended reading (section 9).

1. **Interfaces.** Before, a pointer was accepted for an interface it implements only
   in a call of Go, so `Lib.Firewall` filled its slices with `slices.Insert`. Now it is
   wherever a Go interface is expected. A value is converted where its type is known;
   containers are not, and `Go.Any` keeps its one way, `Go.any`.
2. **Errors of callbacks.** Before, the `error` parameter of a function that Go calls was
   a `Go.Error` that could be nil. Now it is an `Option<Go.Error>`, for callbacks,
   methods of interfaces made in Kelp, and operations of a library. An `error` in
   a field of a Go struct stays a `Go.Error`; `nullable` in `kelp.facts` or `Go.optional` makes
   it an `Option`.
3. **Go functions given back to Go.** Before, one was wrapped as a Kelp function and
   again as a Go one, and its results were checked for nil on the way, so a nil
   that means something between two Go functions was a crash. Now it is handed on
   as it is. A generic Go function, and a method or field kept under a local name
   first, are still wrapped.
## Other programs, 2026-12-22

`Lib.Command` runs programs over Go's `os/exec`, never through a shell, as the
effect `Commands` with one operation. Settled while building it:

1. A program that ends by itself is an `Output` whatever its status. `outputOf`
   makes another status than 0 a failure with the last five lines of its errors.
2. More standard output than the limit, 1 MiB unless the command says otherwise,
   ends the program and is an error: half an answer would read as a whole one. Of
   standard error the last 64 KiB are kept.
3. A command shows without its input, which may be a secret.
4. A cancelled program gets SIGTERM, and is killed after 5 seconds.
5. One that ended well and left another running with its output open has ended well.

## Handlers and row variables, 2026-12-23

Ruled by the owner's coordinator after a test program showed the opposite: the
types decide which handler an effect reaches (sections 5 and 7, "Handlers and row
variables").

- **Before.** An operation reached the innermost running handler of its effect. A
  function that used `State<Int>` inside changed what a callback with a
  `State<Int>` of its own did, and `try` inside a helper caught the callback's
  failures.
- **After.** A handler takes the effects named in the type of what it runs. Those of
  a row variable go to the caller's handlers.
- **Settled with it.** With the effect named and in the variable too, the named one
  has the nearer handler, as the requirements of such a call always said. A
  `Fail<Go.Error>` of a row variable in a function given to Go is a crash, where it
  became the error returned to Go.
## Types that are a text, 2026-12-22

Section 8 has `Textual` and `AsText`. Before, JSON, a column, an option and a field
of a message each wanted an instance of their own class for an address, and a
program cannot write one for a type and a class that are both a library's.

1. The class's instance for `AsText` comes after a written instance and before the
   one for the structure.
2. `AsText` carries the type's name, so that a message can say `"x" is not a valid Ip`.
3. The class `JsonKey` is gone: it was the same thing. A map's keys in JSON are types with
   an instance of `Textual`; `Bool` and `Char` are therefore keys too.
4. An endpoint, `192.0.2.1:51820`, is now a text in JSON and no longer an object.
5. The owner: the functions of a type, `Ip.parse`, stay beside the class and are what
   ordinary code writes. Each is made of the instance, or the other way round.
6. A column of `Instant` in `Lib.Sqlite` stays seconds since 1970, by its written instance.

### The interface made anew, 2026-12-23

Issue #20. `Lib.Http` has the messages and the client, `Lib.Http.Server` the
routes, `Lib.Url` addresses and `Lib.Query` a type as a query or a form.

1. A path is a tree of routes, and a part of it that varies is the parameter of a
   function, `Server.part((Int id) -> [...])`. The first route that fits answers.
2. Whether a request may be sent again shows in the failure: `NotReached` says that
   nothing left, `BrokenOff` that something did. No message holds the address.
3. How long to wait is said at every call, `Within(duration)` or `AsLongAsItTakes`.
4. Headers of a program's own are the fields of a type, so their names are always
   names; one after `as` that cannot be a header crashes where the record is made.
5. Bodies in parts are read from a channel, so what reads or sends them needs no
   `Go`. An upload says when it has ended, and one that does not is cut off.
6. The help and the usual values of options stand in `FromFlag` of their type, and a
   command can say more, `Flags.commandWith`. Both take `Each<Detail, o>` of the very
   type of the options (issue #21), so a detail of another type does not compile.

## Command lines and QR codes, 2026-12-22

`Lib.Flags` reads command lines over `github.com/spf13/pflag`, `Lib.Qr` draws QR
codes over `rsc.io/qr`. Settled while building them:

1. The fields of a type are the options of a command: `UInt16 listenPort` is
   `--listen-port`, and `Option`, `Array`, `Bool` and `Argument` say how often it may
   come. So there is no option that the program forgets to read. Help texts and
   usual values are given by field with `Each`.
2. The last of two equal options counts, as usual, except for an `Array`.
3. The options that a group of commands shares come before the command.
4. A misused command line ends with status 1, help with 0.
5. What cannot be read is repeated in the message, except in a `Secret`.
6. A field may have a type with options of its own, for what several commands share. An
   `Option` of such a type is a group: all that it needs is given, or nothing.
7. A type with the class `Textual` is a value of an option, and its name in capitals is
   what help calls the value. Texts and numbers are `TEXT` and `NUMBER`.

`Lib.Unix` adds what `Std.File` leaves out, modes and owners of files, with the same
`FileError`, and finds users by name. `Lib.Terminal` says whether there is a
terminal and reads a line that it does not show. It turns the echo off itself, with
`github.com/pkg/term/termios`, since the one call of `golang.org/x/term` for it cannot be
cancelled.
## No routes of bytes, 2026-12-24

`Rpc.unaryBytes` and `Rpc.streamingBytes` gave a method the bytes of its messages, for
a server that hands them on to the task which owns its state. They are gone: a wrong
message, or the message of another method, went through them unseen. Such a server
answers with `unary` and `streaming`, and what it hands on is a function that already
has its request, or the message in the form that its own task wants.

## Types for the fields of messages, 2026-12-23

Section 17 ("Wrapper libraries") has the file of types for `protoc-gen-kelp`. Settled
while building it:

1. `Binary`, in `Std.Bytes`, is for bytes what `Textual` is for texts. It is not a view:
   only the generator asks for it, and it knows which fields are bytes.
2. A message with such fields is generated twice: the type that programs use, and a
   private one as it is on the wire, with what turns one into the other. So a type can be
   a text in one message and bytes in the next.
3. A number that is 0 counts as missing too, a port or a time for instance.
4. An `Instant` in an `int64` loses its part of a second. A `uint64` cannot be one: a time
   before 1970 was written as 0 there, unseen. (The owner's ruling of 2026-12-24.)
5. The entries of a map have types too, each part on a line of its own.
6. `Rpc.refusing(route, refusal)` decides what a caller gets whose message cannot be read,
   in binary or JSON. A message that is too large, or in a form that is neither, is refused
   before any route sees it.

## The messages of Google's, 2026-12-24

Section 17 ("Wrapper libraries") has `google.protobuf.Timestamp` and `Duration` among the
types of fields. Settled while building it:

1. The files of `google/protobuf` in proto3 are modules of Lib, written by the same
   generator, `Lib.Protobuf.Timestamp` and so on. A project neither lists nor generates them.
2. They stay messages where the file of types says nothing, as an `int64` stays an `Int`.
3. Reading refuses what the `.proto` of Google's forbids, and a `Duration` of more than
   the 292 years that Kelp's has. Writing cannot fail, so an `Instant` outside the years 1
   to 9999 is written as it is: whoever reads it refuses it, and `toJson` fails.
4. `Lib.Protobuf.Times` turns one into the other also for a program that has such a message.

## Every number has a type, 2026-12-24

The owner's ruling, in section 6 ("Numbers"): an integer literal whose type nothing
says is an `Int`, whatever classes the type needs. Before, that held only for a list of
classes of `Std`, so `Url.asking(url, (page = 2))` did not compile, since the class of a
query is one of `Lib`, and neither did a literal given to a class of the program's own.
A float literal had no such list. `Bounded.maximum() == 255` compiles now too, and asks
for the largest `Int`.

## Two limits of Go interop, 2026-12-23

The owner approved leaving out two rare cases, now in section 14: a type that
another package keeps unnamed as a type argument, and writing the type of an
unnamed struct with tags. The errors are E0513 and E0516; what it would take is
in doc/decisions-goimport.md.

## Purity of values found out at the start, 2026-12-23

Section 9 ("Purity"): `var tag = os.Getenv("TAG")` never changes while a program
runs, but it differs from run to run, so a Go function that reads it is not pure,
and neither is reading it from Kelp. The check of a pure test, which runs again only
when something it uses changed, could have shown the result of another environment.

## Characters that are not seen, 2026-12-23

Section 10 ("Formatter"): `kelp fmt` turned `"\u{a0}"` and `"\u{202e}"` into the
characters themselves, which nobody reading the source could see. It now writes
control characters, format characters and all spaces but the ordinary one as escapes,
as `Show` does. A joiner between two characters that are not ASCII stays, as in an
emoji made of several.
## Small additions to the library, 2026-12-23

Found by counting what std, lib and island wrote by hand, and approved by the owner's coordinator:

1. `orRaise(result)` and `toOption(result)` in the prelude. An operation of an effect
   returns a `Result`, and its callers want a failure or an `Option`.
2. `Go.sure(reason, action)` for Go code whose error never comes. It crashes with the
   reason and Go's message.
3. Each number type converts from every smaller one that always fits, `Float` and
   `Float32` included where the number stays exact. `Int` had them already.
## What island's authors asked of `Lib.Rpc`, 2026-12-23

1. `serve` takes an action, as `Http.serve` does, and serves while it runs. The action
   gets the address to call, with the port that the system chose for port 0, and it runs
   once the server listens. A server that runs until it is stopped has
   `(_) -> Task.forever()`.
2. `Options.silence` ends a stream on which nothing came for so long. Only the time spent
   waiting for a message counts. `Rpc.usual` has the options of a common call, so that a
   program names only what differs.
3. A server that goes away in the middle of a stream is `Unavailable`, "the connection was
   lost", and no longer `Internal`: it is a reason to try again.

## An error that nothing raises, 2026-12-23

`try(() -> 1)` is a `Result<Never, Int>` when nothing else decides the type of
the error. `Never` has the derived instances, so the result can be compared and
shown, and an arm for `Err` is unreachable. Every type that nothing decides and
that a class asks about is an error with a place.

## Dropping a result, 2026-12-23

The owner keeps the rule that a step has no value nobody takes, and `_ =` for
dropping one on purpose. What made it a ritual is gone:

1. **A block may end with `_ = e`** and then gives nothing. It may not end with a
   binding of a name, nor with `Type _ = e`. `kelp fmt` removes a `()` after it,
   unless a comment stands there.
2. **`Chan.send` returns nothing** and does nothing on a closed channel.
   `Chan.offer` waits in the same way and returns whether the value was sent.
   `Lib.LocalSocket` has the same pair. `Chan.onSend` keeps the answer, which its
   function takes or ignores.
3. **`Task.start` returns nothing**, for a task that only acts; `Task.spawn` is for
   a result that is awaited.
4. **The error knows what was dropped.** A step without effects did nothing, so
   `_ =` is not offered: "Map.insert changes nothing: it returns a new Map". For
   `try` it says that a failure would go unnoticed. `_ =` before a call that
   returns nothing is an error, and so is `_ =` before anything without effects,
   except `Debug.log`, the one function with an effect that its type does not show.
5. **Functions that need different effects stand together** in an array, and as the
   branches of an `if` or a `match`, whatever comes first: the type has the effects
   of all. Before, the first one fixed them.

## Speed of release builds, 2026-12-23

1. `nix flake check` compares the results of the benchmark programs and counts their
   allocations; it does not measure time, which depends on what else the machine does.
   `nix run .#bench` measures it, next to Go and Haskell, for `doc/measurements.md`.
2. `Option` of a pointer is laid out like every other `Option` in release builds too. The
   nil-able pointer that section 10 had for them is gone: no benchmark asks for it.
4. An answer turns its failures into an `RpcError`. One of another kind, for a handler
   around `serve`, cannot get there through Go and is a crash (section 7, "Handlers and row
   variables"): the caller gets `Internal`, "internal error", and the log the rest.
5. What the JSON form of a method needs is made at its first call in JSON.

## The whole compiler in Kelp, 2026-12-23

The owner widened the later goal of self-hosting: everything in the compiler that
can sanely be Kelp is ported, not only a first part (section 13, "Self-hosting").

## `Lib.Rpc` in three modules, 2026-12-23

1. `Lib.Rpc` has what both sides speak of: the four kinds of method, `RpcError`, `Status` and
   `Address`. `Lib.Rpc.Server` answers and `Lib.Rpc.Client` calls. What the two share, with Go
   types in it, is `Lib.Internal.Rpc`; listening, limits and stopping are
   `Lib.Internal.Server`, the same as under `Lib.Http`.
2. The body of a call that streams reaches the answer through a pipe. An answer that is done
   while its caller still sends closes the pipe and goes out; the body itself is ended after
   that. Ending it first cancelled the call over HTTP/1.1, and the caller sometimes got
   "canceled" instead of the answer.
## `Lib.Rpc` over HTTP/1.1, 2026-12-23

1. `Client.connectOverHttp1` calls a server that has no HTTP/2, in Connect's own protocol.
   `connect` stays gRPC over HTTP/2, and which of the two a server takes is for the caller to know.
2. What a connection can carry is in its type: `Connection` is `ConnectionOver<Http2>`. `call`
   and `receive` take a connection over any version, `upload` and `exchange` only one over HTTP/2,
   so that the wrong pair does not compile (`tests/wrappers-refused/Calls.kelp`).
3. The headers of a call are those of `Lib.Http`: `Http.with(Client.usual, own.xAttempt, 3)`, and
   `Http.valueOf(call, own.xAttempt)` at the server. Before, they were a map of texts, and the
   name of a header stood in two places.
4. `Server.defaults` is `Server.usual`, as in `Lib.Rpc.Client` and `Lib.Http`.
5. A target says where a call goes: `At(address)`, or `FromPrivilegedPort(host, port)`. Before, the
   source port stood beside the address, also when that was a socket, which has none.
6. What turns a message into JSON is `Lib.Internal.JsonForm`. No program had a use for it.

## When the value of an abort is evaluated, 2026-12-23

`abort e` abandons the computation first, its cleanup and its tasks included, and then
evaluates `e` where the match is written. It was so for a tail call and the other way
round for the rest: the recovery `abort { waited(); value }` fell under the time limit of
what it recovers from, and a crash of it was caught by a `Task.attempt` that was already
abandoned.
## What is checked again after an edit, 2026-12-23

Section 10 ("Separate compilation") says that `kelp build` checks exactly the
modules that use what changed. Before, a change of any interface checked everything
above the module. The one thing that is still coarse: modules that derive a class are
checked again after any edit of the class's module, since its bodies are in them.

## A type whose instances never end, 2026-12-23

A derived instance is one for each constructor or row that a type is given, so a type
`T<f, a>` that holds a `T<G<f>, a>` would need instances without an end. The compiler
looked for them for ever; it now says that there is no instance. `T<Array<a>>` inside
`T<a>` is no such case: one instance serves both.
## What Nix builds again after an edit, 2026-12-23

Section 17 ("Per-module Nix") says what a module's two derivations are made from: what
the interface mentions, and the imports. Before, both had everything below the module.
The unit is the module and not the declaration, so an importer that does not use what
changed has its implementation built again, unlike in `kelp build`.

## Network libraries in Kelp's own terms, 2026-12-23

Section 17 ("Wrapper libraries"): the libraries of a Linux machine say what is meant
(issue 20). Where this differs from "Network libraries" above, this holds.

1. A rule of `Lib.PacketRules` is about some packets and says which of them pass. What a
   packet is may be certain or not, `Not` included, and what is not certain drops it. IPv4
   packets are dropped as before: `tests/lib_packet_rules/Reference.kelp` is the old
   evaluator, and the tests compare the two.
2. Rules are about IPv6 too, with the extension headers read as the kernel reads them. A rule
   without an address is about both kinds. `Lib.Firewall` keeps a table for each kind, and the
   one for IPv4 has the name and family that it had.
3. A test of any bits of a packet went, on purpose: it is Go's form and not a meaning. What is
   missing becomes a variant of `Packets`.
4. A chain first looks at the header of IP, then drops a later fragment, and only then looks
   at what follows. So the kernel's own reading of later fragments does not matter.
5. A service on the bus is a type (`Lib.DBus`). `Variant` holds a value whose type nobody
   stated, and `contentOf` takes it apart. A type that contains itself would have no end as a
   signature; the compiler does not refuse it.
6. `WireGuard.change` takes a list of changes, and a peer a list of settings. The later of two
   counts, so what a peer has and what is new are joined with `++`.
7. `Lib.InterfaceName` is a module of its own, so that `Lib.WireGuard` and `Lib.Firewall` do
   not bring the Go modules of `Lib.Network`.
8. `Lib.Unix` says who may connect to a socket, `Callers`, for every library that listens on
   one, and `admit` does it.

## Programs that end with what they started, 2026-12-23

1. A program of `Lib.Command` leads a session of its own. When its task is cancelled, or a signal
   ends it, everything that it started is asked to end too, and killed after 5 seconds. Before, only
   the program itself was, and its children went on. What it leaves behind when it ends by itself goes
   on as before.
2. Such a program has no terminal. One that would ask there for a password fails, where it used to
   ask or to hang.
3. `Terminal.watched` runs a program with the input and the output of this one. It is in
   `Lib.Terminal` because it takes the terminal and gives it back, for which it needs a Go module that
   the users of `Lib.Command` do not. Ctrl-C reaches the program once, and this one not at all.
   Ctrl-Z does nothing meanwhile, since nobody would let the program go on. What the program started
   ends with it, however it ended: a shell that Ctrl-C interrupts may return a number and leave its
   children behind.
4. **An error for each question.** `Terminal.watched` fails with `Unfinished`: the program was not
   there, did not start, or a signal ended it. `Commands.run` answers with `NoOutput`, which is that or
   too much output, and `outputOf` fails with `CommandError`, which is that or a bad status. Before,
   one type had all five, and whoever matched on it had arms for what could not come.
