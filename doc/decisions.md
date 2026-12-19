# Decisions

Choices SPEC.md did not dictate, one line each with the reason. Add to the
end of the relevant section; when a decision stops applying, rewrite or
remove it so this file describes the current design only.

## Build and layout

- `go.mod` declares module `kelp`, says `go 1.23` and pins `golang.org/x/tools v0.36.0`, the newest release that still supports Go 1.23, to honour SPEC.md's floor.
- The flake uses core-flake `evalFlake` with `nix/go.nix` and `nix/tasks.nix`, as the repository's Nix conventions prescribe.
- Go dependencies are fetched by `buildGoModule`'s fixed-output `vendorHash` rather than a committed `vendor/`: it is checked offline once fetched and keeps the tree small.
- The package's `checkPhase` runs `go vet ./...` and `go test ./...` over every package, so one derivation is both the build and the test gate; `fmt-check` runs `nixfmt --check` and `gofmt -l`.
- Tasks find the root by walking up to `flake.nix`, so they work outside a git checkout too.
- `embed.go` at the module root (package `kelp`) embeds `rt/*.go` and `std/`, because `go:embed` cannot reach parent directories.
- The default output directory is `<project>/_kelp`: inside the project's Go module (so its `go.mod` supplies third-party packages), importable (unlike a dot directory), and skipped by the user's `./...` patterns.
- Each example is its own project with its own `go.mod`, because the http example's `github.com/google/uuid` must not enter the compiler's `go.mod` and module names must be upper-case paths under a root.

## Lexical and syntax

- `go` and `js` are lexed as ordinary lower-case identifiers and recognised by the import scanner after `import`, so they stay usable as names elsewhere.
- `True` and `False` are lexed as upper-case identifiers and turned into literals by the parser; they cannot be declared.
- Comments are not tokens; `Parse` collects them into `Module.Comments` and the formatter places them by span, so no node carries comment fields.
- The lexer resolves the token-based newline rules; the parser ignores newlines between comma-separated members, because only it knows which kind of brace it is in.
- Expression braces: `{}` empty record, `{ ...` update, `{ name ,` or `{ name = e` followed by `,` or `}` record, anything else block; so `{ x }` is a block and a one-field punned record is written `{ x = x }`.
- Type-position braces followed by `(` are function requirements; otherwise `Type name` members make a record type and bare names an effect row type.
- A top-level `{ ... }` is requirements when followed by `class`, `instance` or `name(`; otherwise it starts a record-typed constant.
- A `type` body is variants exactly when its members are upper-case names directly followed by `(`, `,` or `}`; an empty body is an empty record.
- `import M as A (x, y)` is accepted: the alias replaces the qualifier and the list adds unqualified names.
- A name in an import list brings every exported entity with that exact name (type, variant, class, effect, function, constant); variants and methods are not implied by their type or class, matching SPEC.md's `(Option, Some, None, map)` example.
- Lambda parameters, operation-arm parameters and binding left sides are irrefutable patterns; function parameters are `Type name` only.
- `else` must be the last arm and appear at most once; a bare variable or `_` as a whole arm is an error pointing at `else`.
- `export instance` is a syntax error (instances are always exported) rather than silently accepted.
- Constructs of the earlier syntax (`let`, `=>`, `handle`, `data`, `where`, `:` annotations, `!` rows) get a dedicated diagnostic naming the current form, because examples and habits from the old syntax still exist.
- The result type of every function, method and operation is required, `-> Unit` included, matching "every top-level function states its types".
- `{}` in type position not followed by `(` parses as an empty record and is reinterpreted as the empty effect row where a row kind is required.
- Record patterns are open: fields not named are ignored.

## Types and checking

- Type application is curried internally (`types.App` has one argument) so that `Functor<Result<e>>` works; the surface syntax stays `F<a, b>`.
- Effect rows and record rows are flat (`EffectRow{Labels, Tail}`, `Record{Fields, Tail}`), normalized by `types.Zonk`; effect labels sort stably by QName so duplicates keep their order.
- Kinds are `Type`, `Effect`, `EffectRow`, `FieldRow` and arrows; unsolved kind metas default to `Type`.
- Metas are mutable cells solved in place; each module check owns a `types.Supply` so meta numbering is deterministic.
- Types, effects and classes share one namespace per module, so the checker can classify a requirement by what its name resolves to.
- A requirement list holds at most one row variable, since a row has one tail.
- Implicit effect polymorphism applies only to a function type that is directly a parameter type of a top-level function, native or class method; nested function types, variant fields, record fields, aliases, constants and effect operations are pure unless braces say otherwise, because only there does "the enclosing function performs whatever the argument performs" have a clear meaning (effect operations run their arguments in the handler, not the caller).
- All implicitly polymorphic parameters of one declaration share one row variable, which is also the declaration's row tail: the written row variable if any, otherwise a hidden `Var{Implicit: true}` named `e` (or `e1`, ...), printed and serialized like any variable.
- Function values have their closed outermost rows opened at instantiation, so several arguments with different effects can share one implicit variable.
- Built-in types are compiler-defined opaque data types exported by `Std.Prelude` (Int ... Array) and `Std.Go` (Error, Ptr, Bytes, Slice, Map, Any), so ordinary import rules govern `Go.Ptr`.
- `Go` is a Prelude effect with no operations (`export effect Go {}`).
- A Go result of type `any` maps to the opaque `Go.Any`; SPEC.md only covers `any` parameters.
- A record type declaration is an alias of the structural record type (`AliasInfo.Record`), as SPEC.md's "two record declarations with the same fields are the same type" requires.
- Variant field names are documentation only in v0 (kept in `CtorInfo.FieldNames`); construction and patterns stay positional.
- Record update `{ ...r, f = e }` requires `f` to exist in `r` and keeps its type; it does not extend records.
- Rebinding is checked against local names only; a local may shadow a top-level or imported name, so Prelude names such as `show` or `get` do not become unusable as local names.
- Instances from all transitive dependencies are visible (coherence makes them global); names only through direct imports.
- Class constraints are ordered canonically (class QName, then printed type); that order, not the source order of requirements, is the dictionary parameter order.
- `Num` has `fromInt(Int64 value) -> a`, used for integer literals at a constrained type variable; unary minus is `Num.negate`.
- `Eq.neq` and `Ord.lt/le/gt/ge` have defaults in terms of `eq` and `compare`.
- Constants have no requirements: they are pure, unconstrained, and need no context or dictionaries.
- Untyped Go constants take their default Go type (`http.StatusOK` is `int`, hence `Int64`); reading a constant is pure, reading a variable or field has `Go`.
- Callbacks (Kelp functions passed as Go funcs, Go funcs returned) never turn an `error` result into `Fail`; there it is an ordinary `Go.Error` value.
- Natives are functions or constants without a body, allowed only in standard-library modules, implemented in `rt` as `N_<Module>_<name>`; they never take dictionaries or handle Kelp variant types.
- `Std.Go.arrayToSlice` is not generic in v0 (the uniform representation does not know the element's Go type); monomorphic natives such as `stringsToSlice` are added as examples need them.
- `import js` parses and is rejected by the checker until the JavaScript backend exists.

## Effects and tests

- A handling `match` elaborates to `core.Handle` with the pattern and else arms as the return clause's ordinary `core.Match`, so core and the emitter keep one handler representation.
- The `Test` effect has two operations, `assert(Bool)` and `assertEqual(a, a)`; making `assertEqual` an operation (rather than a Prelude function over `assert`) is what lets the runtime report the user's call site.
- Every `Perform` of a `Test` operation carries its call site as a trailing argument added by the emitter; this is the only operation with a hidden argument.
- `assertEqual` compares structurally and shows values with the runtime's generic printer, because an effect operation cannot take class dictionaries.
- A test's result must be `Unit` and its requirements may only add `Go`; constraints and row variables are rejected since the runner has nothing to supply for them.
- Tests are ordinary functions: `core.Test` marks a Def instead of holding a body, so a test can also be called from other code.

## Core and emission

- Core keeps nested patterns and tests arms in order; exhaustiveness is proved by the checker. Simpler for both sides and obviously correct.
- Dictionaries are leading Go parameters of top-level functions, not a curried outer function, to avoid a closure per call.
- A top-level definition's shape (function of arity n, or constant) is fixed by its scheme; `core.Global` copies arity and dictionary count so the emitter needs no other module.
- Record fields stay in source order in core because that is evaluation order; `rt.Record` sorts.
- `&&`, `||` and `!` are a `core.BoolOp` rather than `If`, so the emitter can write Go's operators.
- Variants and Go members used as values are eta-expanded by the checker; core has no "function reference" nodes for them.
- Effects are identified at runtime by their canonical QName string and operations by index.
- Go names: `L<module>` packages, `V_`, `C_`, `D_`, `I_`, `M_`, `G_` prefixes, locals `name_<id>`, temporaries `T_<n>`, all from `core/mangle.go` with an injective escape.
- `//line` directives use project-relative span file names made relative to the generated file; std files keep `$std/...`.

## Diagnostics and tooling

- Columns are 1-based byte offsets within the line, like Go's tools and `//line`.
- Span file names are project-relative (std files `$std/...`), never absolute, so output is identical across machines.
- Warnings use the same `E` code namespace as errors; severity is a separate field. Retired codes stay reserved.
- The human format adds a quoted source line with an underline after SPEC.md's first line, then related spans and notes.
- Test results are JSON objects with a `"test"` key, printed alongside diagnostics under `kelp test --json`.
- Types print in the source syntax; a pure function type in a parameter position prints `{}` so printed types never depend on the implicit-polymorphism rule to be read correctly.
- `check.Interface` and `check.Check` are separate so interfaces can be computed in dependency order and bodies checked in parallel.
- `goimport.Fake` is provided so the checker and driver can test Go imports without the go command.
