# Emitter and runtime decisions

Choices made in `internal/emit` and `rt/` that SPEC.md, `architecture.md`
and `decisions.md` leave open, one line each with the reason. The emitter
engineer owns this file.

## Representation

- A variant with fields is a pointer to its struct (`&C_Some{F0: x}`); a variant without fields is the zero-size struct value (`C_None{}`), which Go boxes without allocating, so nullary variants are shared for free.
- Variant struct fields are `F0, F1, ...`: fields are not package-level names, and core patterns and construction are positional.
- Every variant struct has a `KelpVariant() (string, []any)` method (`rt.Variant`), so `rt.Equal` and `rt.Show` print and compare variants without reflecting on mangled names.
- A dictionary is a pointer to its `D_<Class>` struct (`*D_Show`), not a struct value: a pointer goes into an `any` without allocating, a struct value would allocate on every call that passes it. Instance constructors with a context return `*D_<Class>`.
- Dictionary struct fields are `S<i>` (superclasses, in `Supers` order) and `M<i>` (methods, in `Methods` order), all of type `any`; method fields hold function values and are type-asserted at the call (`d.M0.(func(*rt.Ctx, any, any) any)`), because a use site in another module knows the method's index but not its declared shape.
- Default methods are filled through a method the class's module emits on its dictionary type, `(*D_C).Default<i>() any`, which returns the closure that calls `M_<Class>_0<method>` with the dictionary. Only the class's module knows the default's arity, and an instance may live in another module.
- A context-free instance is `var I_x = &D_C{}` with its fields set in an `init` function (function methods first; default methods in one final `init`), which breaks the self-reference Go would reject as an initialisation cycle.
- Inside an instance with context, a recursive reference to the same instance with the same context dictionaries reuses the dictionary being built rather than building a new one per call.
- `Tuple` is `rt.Tuple` (`[]any`); `Record` is `*rt.Record{Labels, Values}` with labels sorted and one shared label slice per label set (package variable `T_<n>`).
- A field is read by static index when the record's type in core is closed, since a closed type fixes the exact field set; open (row-polymorphic) types look the label up at runtime.
- A record literal evaluates its fields in source order; when that differs from sorted order, effectful fields are bound to temporaries first.
- A constant is `var T_<n> rt.Lazy` plus `func V_x() any`, computed on first use with the root context; references are `V_x()`. Constants with dictionaries (no longer producible) would compile to `func V_x(d ...) any`.
- A native is exposed by its std module as a small wrapper `func V_x(ctx, a...) any { return rt.N_...(ctx, a...) }`, which Go inlines, rather than as a function variable, which would prevent inlining.
- The emitter's own package-level names beyond `T_<n>` are `T_tests` (a module's test table) and the parameter names `T_a<i>`/`T_d<i>` inside generated wrappers; none can collide with `T_<n>` or with mangled names.

## Effects

- A handler frame is a `*rt.Ctx` node (`rt.NewFrame(ctx).On(effect, clauses...)`), so pushing a handler costs one node; the first handled effect is stored inline and further effects of the same `match` in a slice.
- Effect keys are compared as strings. Equal string constants share storage after linking, so the comparison usually stops at the pointer check; no registry of effect IDs is needed.
- Operation calls of arity 0 to 3 use `rt.Perform0..3`; larger arities use `rt.Lookup` and a direct call.
- A clause receives the frame's outer context as its `ctx` parameter, which is the context where the handling `match` is written.
- `Abort` sets an atomic flag on its frame and then panics; `Handle`'s deferred function calls `recover` only when its own frame's flag is set. Foreign Go panics and runtime errors are therefore never recovered by a handler frame, so their value and stack reach the top untouched.
- A user-written handler of `Test` gets one extra, ignored `_ any` parameter per clause for the call site the emitter appends to every `Test` operation.

## Code shape

- Package qualifiers are emitted as markers and resolved when the file is assembled, so a package is imported exactly when its name appears in the emitted text; rendering a type only to compare static types never leaves an unused import.

- Expressions compile to statement lists plus a result expression; control flow (`if`, `match`, blocks, handlers) never uses immediately invoked closures.
- Evaluation order is kept: when a later argument needs statements, earlier effectful arguments are bound to temporaries first.
- A match tries arms in order as nested `if` tests. In return position every arm returns. Elsewhere the arms sit in `switch { default: ... }` and a matching arm leaves with `break`. The sequence ends in `rt.Unreachable` unless the last arm cannot fail.
- A `match` on a tuple literal whose arms are tuple patterns or wildcards matches the elements directly and never builds the tuple (the Prelude's `Eq<Option<a>>` does this).
- A variant pattern of a type with one variant in the module being emitted is a plain assertion, not a test.
- Self tail calls in a top-level function become a `for` loop: parameters are named `T_<n>` and rebound to their Kelp names at the top of each iteration, so closures created in different iterations capture different variables. Tail calls in lambdas, clauses, instance methods and between functions are ordinary calls.
- Bindings of variables that are never referenced are dropped (the value is still evaluated with `_ =`), and pattern temporaries are created only when a sub-pattern inspects them, so emitted code never has unused variables. Imports are recorded as names are emitted, so it never has unused imports either.
- Nil checks test the typed Go result (`if r == nil { rt.NilResult("pkg.F") }`) before it is converted to `any`, since a nil pointer inside an `any` is not `== nil`.
- A Go result keeps its Go static type in emitted code until it is used as a Kelp value, so `strings.NewReplacer(...).Replace(...)` binds the receiver without a type assertion.
- A Go func result wrapped as a Kelp function has the arity of its fixed parameters. A Kelp function passed as a variadic callback receives the variadic slice as one extra, unconverted argument.
- Line directives: `//line` before each top-level function and `/*line file:L:C*/` before each statement, because gofmt indents comments in bodies and only the block form is recognised when indented.
- Generated files start with `// Code generated by kelp. DO NOT EDIT.` so Go tools treat them as generated.
- Emitter failures on malformed core are returned as errors naming the module, including failures from unexpected panics inside the emitter; they never escape as panics.

## Runtime behaviour

- Integer arithmetic wraps like Go's; `/` and `%` truncate toward zero; integer division by zero panics with Go's runtime error.
- `floatShow` uses the shortest round-tripping form and appends `.0` when the result would read as an integer (`1.0`, `0.1`, `1e+21`).
- `stringQuote` and `rt.Show` quote strings with Kelp's escapes (`\" \\ \n \t`, other non-printables and invalid bytes as `\u{...}`).
- `rt.Main` prints `error: <message>` for runtime failures (unhandled effect, failed nil check, escaped abort). For a foreign panic it prints `panic: <value>` and the stack. It exits with status 1 in both cases.
- A failed `assert` reports `assertion failed`; a failed `assertEqual` reports both values with `rt.Show`. Both carry the call site's span. A crash reports `panic: <value>` with a trimmed stack and the test's span.
- `rt.Equal` compares opaque Go values with `==` when their type is comparable and with `reflect.DeepEqual` otherwise; functions are never equal.
- `Std.Go.sliceToArray` keeps elements as they are (a Go `int` stays the opaque `Go.Int`); `intsToArray` and `arrayToInts` are the converting forms.
