# Decisions

Choices SPEC.md did not dictate, one line each with the reason. Add to the
end of the relevant section; do not rewrite history.

## Build and layout

- `go.mod` says `go 1.23` and pins `golang.org/x/tools v0.36.0`, the newest release that still supports Go 1.23, to honour SPEC.md's floor.
- The flake uses core-flake `evalFlake` with `nix/go.nix` and `nix/tasks.nix`, as the repository's Nix conventions prescribe.
- Go dependencies are fetched by `buildGoModule`'s fixed-output `vendorHash` rather than a committed `vendor/`: it is checked offline once fetched and keeps the tree small.
- The package's `checkPhase` runs `go vet ./...` and `go test ./...` over every package, so one derivation is both the build and the test gate; `fmt-check` runs `nixfmt --check` and `gofmt -l`.
- Tasks find the root by walking up to `flake.nix`, because the tree is not necessarily a git checkout.
- `embed.go` at the module root (package `line`) embeds `rt/*.go` and `std/`, because `go:embed` cannot reach parent directories.
- The default output directory is `<project>/_line`: inside the project's Go module (so its `go.mod` supplies third-party packages), importable (unlike a dot directory), and skipped by the user's `./...` patterns.
- Each example is its own project with its own `go.mod`, because the http example's `github.com/google/uuid` must not enter the compiler's `go.mod` and module names must be upper-case paths under a root.

## Lexical and syntax

- `assert` is a keyword (SPEC.md uses `assert e` without listing it); it forms a statement valid only in test bodies, because it must capture its operand's source text.
- `True` and `False` are lexed as upper-case identifiers and turned into literals by the parser; they cannot be declared.
- `deriving` is a contextual identifier after a data body, not a keyword, since SPEC.md's keyword list omits it.
- The lexer resolves the token-based newline rules; the parser ignores newlines inside comma-separated braces, because only it knows which kind of brace it is in.
- `import M as A (x, y)` is accepted: the alias replaces the qualifier and the list adds unqualified names.
- A name in an import list brings every exported entity with that exact name (type, constructor, class, effect, value); constructors and methods are not implied by their type or class, matching SPEC.md's `(Option, Some, None, map)` example.
- Function definitions take patterns as parameters (irrefutable, checked); lambdas too.
- `export` written on a definition is parsed and reported by the checker (E0204), so the parser stays permissive.
- `{}` in type position parses as an empty record and is reinterpreted as the empty effect row where a row kind is required.
- `handle e { ... }` evaluates `e` under the handler; it is not a thunk that is called.
- Record patterns are open: fields not named are ignored.

## Types and checking

- Type application is curried internally (`types.App` has one argument) so that `Functor<Result<e>>` works; the surface syntax stays `F<a, b>`.
- Effect rows and record rows are flat (`EffectRow{Labels, Tail}`, `Record{Fields, Tail}`), normalized by `types.Zonk`; effect labels sort stably by QName so duplicates keep their order.
- Kinds are `Type`, `Effect`, `EffectRow`, `FieldRow` and arrows; unsolved kind metas default to `Type`.
- Metas are mutable cells solved in place; each module check owns a `types.Supply` so meta numbering is deterministic.
- Built-in types are compiler-defined opaque data types exported by `Std.Prelude` (Int ... Array) and `Std.Go` (Error, Ptr, Bytes, Slice, Map, Any), so ordinary import rules govern `Go.Ptr`.
- `Go` is a Prelude effect with no operations (`export effect Go {}`).
- A Go result of type `any` maps to the opaque `Go.Any`; SPEC.md only covers `any` parameters.
- Record update `{ ...r, f: e }` requires `f` to exist in `r` and keeps its type; it does not extend records.
- Instances from all transitive dependencies are visible (coherence makes them global); names only through direct imports.
- Class constraints are ordered canonically (class QName, then printed type); that order is the dictionary parameter order.
- `Num` has `fromInt: (Int64) -> a`, used for integer literals at a constrained type variable; unary minus is `Num.negate`.
- `Eq.neq` and `Ord.lt/le/gt/ge` have defaults in terms of `eq` and `compare`.
- Top-level values (non-functions) must be pure (E0406), so they need no context.
- A test may perform only `Go` (E0404); it is pure when its row is empty.
- Untyped Go constants take their default Go type (`http.StatusOK` is `int`, hence `Int64`); reading a constant is pure, reading a variable or field has `Go`.
- Callbacks (Line functions passed as Go funcs, Go funcs returned) never turn an `error` result into `Fail`; there it is an ordinary `Go.Error` value.
- Natives are value signatures without a definition, allowed only in standard-library modules, implemented in `rt` as `N_<Module>_<name>`; they never take dictionaries or handle Line data types.
- `Std.Go.arrayToSlice` is not generic in v0 (the uniform representation does not know the element's Go type); monomorphic natives such as `stringsToSlice` are added as examples need them.

## Core and emission

- Core keeps nested patterns and tests arms in order; exhaustiveness is proved by the checker. Simpler for both sides and obviously correct.
- Dictionaries are leading Go parameters of top-level functions, not a curried outer function, to avoid a closure per call.
- A top-level definition's shape (function of arity n, or value) is fixed by its scheme; the checker eta-expands, and `core.Global` copies arity and dictionary count so the emitter needs no other module.
- Record fields stay in source order in core because that is evaluation order; `rt.Record` sorts.
- `&&`, `||` and `!` are a `core.BoolOp` rather than `If`, so the emitter can write Go's operators.
- Constructors and Go members used as values are eta-expanded by the checker; core has no "function reference" nodes for them.
- Effects are identified at runtime by their canonical QName string and operations by index.
- Go names: `L<module>` packages, `V_`, `C_`, `D_`, `I_`, `M_`, `G_` prefixes, locals `name_<id>`, temporaries `T_<n>`, all from `core/mangle.go` with an injective escape.
- `//line` directives use project-relative span file names made relative to the generated file; std files keep `$std/...`.

## Diagnostics and tooling

- Columns are 1-based byte offsets within the line, like Go's tools and `//line`.
- Span file names are project-relative (std files `$std/...`), never absolute, so output is identical across machines.
- Warnings use the same `E` code namespace as errors; severity is a separate field.
- The human format adds a quoted source line with an underline after SPEC.md's first line, then related spans and notes.
- Test results are JSON objects with a `"test"` key, printed alongside diagnostics under `line test --json`.
- `check.Interface` and `check.Check` are separate so interfaces can be computed in dependency order and bodies checked in parallel.
- `goimport.Fake` is provided so the checker and driver can test Go imports without the go command.
