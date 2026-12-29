# Syntax decisions

Choices made in `internal/syntax` that SPEC.md leaves open, one line each with
the reason. Shared rules (brackets, bindings, arms) are in `architecture.md`,
"Syntax conventions", and are not repeated here.

## AST changes for the checker

The tree for the syntax of 2026-12-22. Old nodes were replaced, not kept.
"Left" says what the parser does not decide.

### Names

| Node | Change | Left for the checker |
|---|---|---|
| `Name`, `QualName` | `_Row` is an upper-case name and `_helper` a lower-case one; use `QualName.IsUpper` or `IsUpperName`, never the first byte | Visibility: `IsPrivateName` tells the underscore, nothing is enforced |
| `QualName.Qualifier` | May be a module alias, an effect (`Users.find`) or a class (`Functor.map`) | Which one it is |
| `Select` on an upper-case `Ident` | `Repo.Users.find` is `Select{Ident{Repo.Users}, find}`, like `Os.Stdout.Write` | Whether it is an operation or method of a qualified effect or class, or a Go value's member |
| `_` | A token of its own; only `WildcardPat` represents it. Never a `VarPat`, `Ident`, parameter or field name | |

### Module and imports

| Node | Change | Left for the checker |
|---|---|---|
| `Module.Doc` | New: text of the `///` block at the top of the file | |
| `Doc` on `TypeDecl`, `Variant`, `FieldType`, `ConstDecl`, `FuncDecl`, `Param`, `EffectDecl`, `ClassDecl`, `InstanceDecl`, `InstanceMethod` | New: documentation, without slashes, lines joined by `\n`. The comments also stay in `Module.Comments` | |
| `Import.Export` | New: `export import A.B (names)`. `Kind` is `ImportNames`, no alias | That the names exist, and whether they are also in scope in this module |
| `Import.Names` | Upper-case names only, except with `Export` | That a listed name is a type, class or effect and not only a variant |

### Declarations

| Node | Change | Left for the checker |
|---|---|---|
| `Export` fields | Gone from every declaration | |
| `TypeDecl` | `Kind` is `TypeProduct`, `TypeVariants`, `TypeAlias` or `TypeRequirements` (type `TypeDeclKind`); `Fields` is gone; `Opaque` and `Reqs` are new | |
| `TypeDecl.Variants` | For `TypeProduct`, exactly one variant sharing the type's `Name`: `type User(...)`, `type Stop` | Duplicate variant and field names, recursion without an end |
| `Variant.Fields` | `[]*FieldType`, nil without parentheses. All named, or one unnamed: guaranteed | |
| `FieldType` | `Name` may be nil (the unnamed field) and may be upper-case; `External` is the `as "x"` name, only in variants | Duplicate external names |
| `FuncDecl` | `Result` nil means it returns nothing; it is never a `UnitType`. Order in source: result, name, `Reqs`, `Params` | |
| `ClassDecl.Reqs`, `InstanceDecl.Reqs` | Same meaning, now after the head | |
| `Requirements` | In brackets; never empty; no longer a `Type` | Whether an item is an effect, a class or a requirement alias; at most one row variable; where classes are not allowed |

### Types

| Node | Change | Left for the checker |
|---|---|---|
| `FuncType` | `Result` nil means it returns nothing; `Reqs` nil means pure, everywhere. The implicit effect polymorphism of parameters is gone | |
| `RecordType` | Parentheses, at least one field, no `Tail`; field order is source order | Duplicate labels |
| `StringType` | New: a label among type arguments, `Field<"id", t, rest>` | That a label is expected there |
| `RowType` | New: `[Store, Go]` as a type argument, `Route<[Store, Go]>`; `Items` as in `Requirements`, and empty for `[]` | That the parameter stands for effects; which names are effects, aliases or classes |
| `Unit` | Not a name: an error with a fix, unless the module declares or lists its own `Unit` | |

### Expressions

| Node | Change | Left for the checker |
|---|---|---|
| `Call` | `Args` is `[]*Arg` (`Name`, `Value`); `Spread` is `e` of `C(...e, ...)`. Also used for every constructor application. Names and `Spread` only occur when `Fn` is an `Ident` with an upper-case name; when they occur, every unnamed argument is a bare name | What `Fn` is (constructor, Go struct or interface, Go function, conversion). If its fields are named, an unnamed bare name (`Arg.BareName`) stands for `name = name` and any other unnamed argument is an error; if its field is unnamed, arguments are positional. Missing, unknown and repeated fields; a Go function given names; `Stop()` with empty parentheses |
| `RecordLit` | Parentheses; `Spread` replaces `RecordUpdate`, which is gone; `FieldInit.Punned` is gone; `(...user)` has a `Spread` and no `Fields` | |
| `Lambda.Params` | `[]*LambdaParam` (`Type`, `Pattern`), all typed or none | |
| `CharLit`, `InterpString` | New. `InterpString` alternates `Texts` (one more than `Exprs`) and `Exprs` | `Show` of each expression, with a `String` inserted as it is |
| `StringLit.Multi` | New, for the formatter only; `Value` is final | |
| `IntLit.Text` | May be `0xFF` or `1_000`; use `Value` | Range at the literal's type |
| `Block` | The only meaning of braces in an expression; `Result` is nil when the last step is `_ = e` | |

### Match and patterns

| Node | Change | Left for the checker |
|---|---|---|
| `OpArm` | `Effect *QualName` and `Op *Name` replace the old `Op *QualName`; the effect is always present | That it is an effect with that operation, arity, irrefutable parameters |
| `PatternArm.Guard` | New | Type `Bool`, purity, no effect on exhaustiveness |
| `TypePat` | New: `Go.Ptr<X> p`, only as the whole pattern of a `PatternArm`. `Name` is nil for a nameless test, `Os.PathError _`: it binds nothing | That the type is one a Go value can be tested for |
| `VariantPat` | `Args` is `[]*FieldPat` (`Name` nil when unnamed), `Rest` for `...`. When any argument is named, every unnamed one is a bare variable. `None()` does not occur | As for `Call`: `FieldPat.BareName` is the field of that name if the fields are named, else a positional variable. A field that is neither mentioned nor covered by `Rest` |
| `RecordPat` | Closed: fields not mentioned are an error without `Rest`; `Punned` is gone | |
| `TuplePat.Rest` | New: `(first, ...)`, with at least one element | The tuple's size |
| `ArrayPat` | New. `Rest` nil: exactly these elements. `Rest` with a `Name`: `[first, ...rest]`. `Rest` with `Name` nil: `[first, ...]`, any further elements, bound to nothing; it then has at least one element. `After` counts the elements that stand after `Rest` | |
| `AsPat`, `OrPat` | New. `OrPat` occurs only inside match arms, which include operation arms | That alternatives bind the same names at the same types |
| `LitPat` | `Neg` is gone: the sign is in `IntLit.Neg`. `Lit` may be a `CharLit` | Float patterns are still accepted here (`check.CodeFloatPattern`) |

Also left, as before: `abort` outside an operation arm or inside a lambda,
irrefutability of bindings and lambda parameters, natives outside the
standard library.

## Lexer

- A line that ends in `>` does not continue, as SPEC.md says; when the `>` was a comparison the message says so, and the right side is still parsed.
- A line that begins with `(`, `[` or `-` is not joined to the previous line by any next-line rule, but the previous-line rules still apply: `x =\n (a, b)` continues, because the line ends with `=`.
- `...` at the start of a line counts as "begins with `.`"; `||` does not count as "begins with `|`".
- `;` is reported (E0110) with a fix, then treated as a line break, so `a = 1; a` recovers as two steps.
- `:` is reported (E0115) and skipped; in the old `name: Type` shape the fix rewrites it as `Type name`, and the parser recovers the field or parameter as if written that way.
- `=>` is reported (E0123) with a fix and lexed as `->`.
- A number running into letters (`12abc`, `0X1F`, `1E9`) is one error. `1e+9` is not an exponent. A leading zero in the whole part of a decimal number, integer or float (`007`, `00.5`), or in an exponent (`1e09`), is an error with a fix; `0`, `0.5` and `1e0` are fine. `.5` and `5.` get a fix.
- Identifiers are ASCII; a non-ASCII letter is E0101 with a message saying so. A leading byte-order mark is skipped and still counts in columns.
- Newline token spans cover the line break itself (`line:col` to `line+1:1`); comments exclude the line break and any `\r`.
- A string with interpolation is several tokens, `StrHead`, `StrMid`, `StrTail`, which nest like brackets. The matching `}` is found by a scan before the expression is lexed, so the three are always balanced and an unbalanced bracket inside `${...}` cannot swallow the rest of the string.
- The scan gives up when a nested one-line string is not closed on its line: in `"a ${b"` the `}` was forgotten, and the message points at the `${` instead of a brace further down.
- Line breaks are insignificant inside `${...}`, as in parentheses, also in a one-line string.
- Multi-line strings follow the rule approved for open question 42 (Swift's): the text begins on the line after the opening quotes, the closing quotes stand on their own line, their indentation is removed from every line, and neither the first nor the last line break is part of the text. Blank lines may be shorter; any other line further left is an error. `\r\n` becomes `\n`.
- `////` begins an ordinary comment.

## Parser

- A missing comma between two members is reported with an insertion fix, and parsing goes on as if the comma were there. The same holds for a missing `|` between variants on one line.
- A field's or parameter's name must be on the same line as its type. Inside parentheses the lexer drops newlines, and a name on a later line is far more often the next declaration after an unclosed `(`.
- Comparisons are non-associative: `a < b < c` is E0108, and it parses left-associatively for recovery.
- `else` on the line after the `}` of an `if` is E0114, with a fix joining the lines; the `else` is then accepted.
- `T fn(A) fn(B)` is read left to right: a function of `B` returning `T fn(A)`.
- `|` binds weaker than anything in a pattern; `as` beside `|` needs parentheses, because `A | B as x` could mean either. Parentheses do not hide a bare variable: `(x) -> e` is still E0120.
- `with` takes a call and nothing else: with one form, `with f()`, a reader sees that something is called, and `with f` is an error with the fix `()`. A pipe there would hide which call gets the block.
- Each step `with` counts as a level of nesting, since that is what it stands for.
- A guard ends at the first `->` at bracket depth 0, so in `Some(x) if (a) -> b` the guard is `(a)`. A lambda in a guard is written in parentheses.
- `()`, `None()` and `type Stop()`: empty parentheses after a declared variant or in a variant's pattern are an error (E0140). In an expression they are left to the checker, because `Os.Getpid()` has the same shape.
- A pattern that skips everything is written `_`, so `(...)` and `[...]` are errors with that fix.
- A `///` block that is not directly before something it can document is an error (E0135), except at the top of the file. It can document declarations, variants, fields, parameters, operations and methods. The error is left out when the file has other syntax errors.
- An instance method written with types (`eq(Int a, Int b)`) or a result type is an error; the names are kept.
- Earlier syntax is reported once per construct with E0123 and a fix where it is mechanical: `export`, `-> T` after parameters, `Unit`, requirements in braces, `(A) -> B` types, records, updates and record types in braces, type bodies in braces, `let`, `data`, `handle`, `return(x) ->`, `assert e`, `name(x) = e` as an instance method. Without a fix: operation arms without their effect, record patterns in braces, open records, `! row`, `where`, `test "name" { }`, `deriving`, untyped constants.
- Constructs of other languages get one E0123 that names Kelp's way (`habits.go`). They are recognised only where Kelp's grammar has nothing to offer, so that no word becomes reserved: `return x` is answered, a function called `return` is not. Such an error claims the stretch of source it explains, and nothing else, not even the lexer's errors, is reported in there. What cannot be parsed on (a loop, a `switch`, a class body) is skipped by its indentation.
- A fix is offered only when all of the construct is understood: `fn f(x: Int) -> Int {` gets one, with a default value in it only the message. Names of primitive types are translated on the way (`number` to `Int`, `Vec<T>` to `Array<t>`).
- A printable ASCII character that no token has (`?`, `$`, `\`, `@`) is a token of kind `Other`. No rule accepts one, so the parser reports it with what stands around it: `Int?`, `a ? b : c`, `\x -> x`.
- Error recovery synchronizes at declaration boundaries (a newline at bracket depth 0) and at closing brackets; a list ends at a closer that belongs to an outer bracket. A declaration keyword in column 1, or a column-1 line shaped like a function header (`[Type] name[...](...) {`), ends any open list or block, so an unclosed bracket costs one diagnostic (E0111) instead of the rest of the file.
- Two diagnostics of the parser are never reported at the same offset in a row; nesting beyond 1000 levels is E0112 and stops parsing, so no input can exhaust the stack.
- A node that consumed no tokens gets a zero-width span at the end of the previous token, where its missing children (Bad nodes) are placed as well, so child spans always lie inside their parents.
- `ParseImports` scans the header line by line and lexes only imports, one at a time; `Parse` uses the same scanner, and both return identical imports and header diagnostics. The list of an import may go on over lines that are indented, blank or comments, to the one with its `)`. A list that is not closed ends before the first other line, and one error says so. The path stands on the first line, so a scan of lines still finds what a module imports.

## Formatter

`kelp fmt` has one layout and no options. Its rules:

- Width 100 columns, indentation two spaces. A construct that may be printed on one line is printed so exactly when it fits; otherwise it breaks as described below. Lines may still exceed the width when something unbreakable does: a long string, a trailing comment, or an operand of `>`.
- Of two things on one line that could break, the later one does. A result type, a lambda's parameters, a pattern and a guard stay whole while what follows them moves. Within one construct the outer layout is decided first: a list breaks before what is inside its items.
- Always broken: effect, class and instance bodies, function and class-method bodies, `match` arms, and blocks with more than one step. Empty bodies print as `{}`.
- One line when they fit: type declarations (fields and variants), instance-method bodies, `if`/`else` chains whose branches hold only a result (one branch with steps breaks them all), blocks holding only a result or only `_ = e`, products, requirements, parameter and argument lists, arrays, chains of calls with a dot, operator chains and pattern alternatives.
- Broken lists: one member per line, indented, closing bracket on its own line, no trailing comma. An array of numbers and characters is a table instead: as many per line as fit.
- What follows `->` and `=` (see "Bodies" below) and argument lists ("Calls") have rules of their own.
- A `()` after a last `_ = e` is removed, since the block gives nothing anyway, unless a comment stands on its line or between the two (`blockItems`).
- Braces around a single expression after `->` or `=` are removed: `(x) -> { f(x) }` is `(x) -> f(x)`. They stay when they hold a comment, and in `f = { (x) -> f(x) }`, where removing them would make the lambda call itself. Around an argument, `C({ x })`, they stay too, since `C(x)` may be short for `C(x = x)`. This is the only change the formatter makes to the parse tree.
- A step `with` is printed as the call without its last argument, and the steps below it in the same block. Nested actions are not turned into `with`: which reads better depends on what the action is, and the formatter does not change the tree.
- Broken variants: `type T =`, then each variant on its own indented line after `| `. The leading `|` is written only then.
- A guard that does not fit beside its pattern has a line of its own, two levels in, so that it does not look like the arm's body.
- A signature that does not fit breaks its parameters first, then its requirements, and its result type last. Function types follow the same order.
- `x |> f(y)` was an operator until 2026-12-24. The parser still reads it, without an error (`Module.Pipes`), so that the checker can say how the whole chain is written, which depends on the types (`check/pipe.go`). `kelp fmt` has no layout for it and says so.
- A chain is two calls with a dot or more, one on the result of the other. When it does not fit on one line, or a step holds something always broken, each call has an indented line that begins with its dot. Fields read before the first call stay with what they are read of, those read after a call with that call. A single call with a dot is laid out as any call.
- Broken operator chains (one precedence level) put the operator at the end of the line and indent the operands. A line is never broken after `>`, which would end the step.
- Spacing: one space around binary operators, `->`, `=` and `|` and after commas; spaces inside the braces of a one-line block, none inside parentheses, brackets and type arguments.
- Blank lines: where the source has one or more blank lines between two declarations, members, variants, steps or arms, one is kept; none is added. Imports are followed by exactly one blank line. No blank line at the start or end of a body.
- Comments are placed by span. A comment on its own line goes before the next declaration, member, step or arm (or before the closing bracket when it is the last thing in a body), keeping a preceding blank line. A comment after code stays at the end of that line and does not count towards its width. A comment never leaves the brackets it stands in: the block, the arms, the arguments or another list. Inside an expression that has no such slot it moves to the next slot in the same brackets, or to its own line before what it stands in when brackets further on there hold a comment too, so that the two keep their order. Any comment inside a list forces that list to break.
- Expressions are printed from the tree: parentheses only where the source had them (`Paren` nodes), numbers as written. Strings and characters are re-escaped canonically: `\n \t \r \0 \\`, the delimiting quote, `\$` only before `{`, other control characters as `\u{...}`, everything else literally.
- A multi-line string stays one. Its text and closing quotes are indented one level from the line it starts on; a quote is escaped only where three would meet.
- Interpolated expressions are never broken to fit the width, only where they hold something always broken.
- Import order and declaration order are kept, because reordering would change the tree.

### Bodies

The expression after `->` (in a lambda or an arm) and after `=` (in a binding,
a constant or a named field) takes the first of these that fits:

1. All of it on the same line.
2. All of it on the next line, indented. Not for a lambda, whose own body moves
   instead.

   ```
   seventeenth = (Instant now) ->
     try(() -> Invitations.open(full, now, Invitations.code("one more"), None, FirstFree))
   ```

   ```
   (_, _Node(key = k2, value = v2, left = a, right = b, size))
       if size > 3 * _size(left) && _size(left) + size > 1 ->
     _balance(k2, v2, _join(key, value, left, a), b),
   ```
3. Begun on the same line and broken inside: a block, a `match`, a call, a
   bracket. Whatever holds steps or arms ends up here.

   ```
   opened = (Instant now) -> Invitations.open(
     Invitations.withdraw(everyInvitation, reserved),
     now,
     code
   )
   ```
4. Begun on the next line, when only its first piece is too long for this one.
   The first piece of a `match` or an `if` runs to its `{`, and that of a call
   with a last lambda to the lambda's `->`, as far as the next line can hold
   them.

   ```
   opened = Foldable.fold(invitations, Empty.empty(), (open, invitation) ->
     match opening(open, theSecondOneStarts, invitation) {
       Ok(more) -> more,
       Err(reason) -> unreachable("the invitation was not opened: ${reason}")
     }
   )
   ```

An operator chain that has to be broken always begins on the next line, and its
operands line up there. Elsewhere, where a chain begins a line of its own accord
(a step, an argument), its later operands are indented, so that they do not look
like further steps.

```
total =
  oneAmountWithALongName +
  anotherAmountWithALongName +
  aThirdAmountWithALongName
```

### Calls

An argument list that does not fit on one line:

- **The last argument is a lambda, and the only one.** It stays on the call's
  line up to its `->`. Its body then goes whole on the next line, with the
  closing parenthesis on a line of its own; or, when that is not enough and the
  body has brackets of its own, it begins on the call's line. An `if` always
  begins on the next line, so that its branches do not line up with the call.

  ```
  full = Foldable.fold(Array.range(0, 16), Invitations.none, (invitations, number) ->
    opened(invitations, "code ${number}", None, FirstFree)
  )
  ```

  ```
  try(() -> Invitations.open(
    withPin(),
    soon,
    Invitations.code("again"),
    Some(fourDigits("1234")),
    FirstFree
  ))
  ```

  ```
  (_, counts) = runState(Empty.empty(), () -> Task.scope(() -> {
    lines = Chan.make(100)
    Task.all(Array.range(0, 4), 4, (_) -> Chan.forEach(lines, countLine))
  }))
  ```
- **The last argument is another value with brackets of its own**: an array, a
  tuple, a record, a `match`, a multi-line string, or a call when it is the only
  argument. When one argument per line is enough, that is the layout; otherwise
  the value begins on the call's line.

  ```
  handlers = Side.Handlers(Go.arrayToMap([
    ("count", (args) -> Show.show(Go.sliceLength(args))),
    ("first", (args) -> getOr(Go.sliceGet(args, 0), "nothing"))
  ]))
  ```
- **Otherwise one argument per line.** So it is with several lambdas, with
  several arguments of which the last has a name (they are fields), with an
  earlier argument that needs several lines, and with a comment between
  arguments.

  ```
  using(
    () -> open(path),
    (file) -> close(file),
    (file) -> {
      line = readLine(file)
      say(line)
    }
  )
  ```

`internal/syntax/testdata/format/layout.kelp` shows every rule and is checked
by a test.
