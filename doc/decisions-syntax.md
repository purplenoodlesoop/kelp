# Syntax decisions

Choices made in `internal/syntax` that SPEC.md, `architecture.md` and
`decisions.md` leave open, one line each with the reason. Shared rules
(brace classification, bindings, arms) are in `architecture.md`, "Syntax
conventions", and are not repeated here.

## Lexer

- A line ending in `>` keeps its newline, although `>` is a binary operator: at a line end it almost always closes type arguments (`-> Option<Int>`). The parser skips a newline after a binary `>` in an expression, so `a >\n b` still continues.
- A line that begins with `(`, `[` or `-` is not joined to the previous line by any next-line rule, but the previous-line rules still apply: `x =\n (a, b)` continues, because the line ends with `=`.
- `...` at the start of a line counts as "begins with `.`".
- `;` is reported (E0110, "Kelp has no semicolons") with a fix, then treated as a line break, so `a = 1; a` recovers as two steps. At the end of a line the fix deletes it; in mid-line it replaces it with a newline and the line's indentation.
- `:` is reported (E0115) and skipped; when it sits in the old `name: Type` shape (a simple, possibly generic type on the same line), the fix rewrites it as `Type name`, and the parser recovers the field, parameter or record member as if written that way.
- `=>` is reported (E0123) with a fix and lexed as `->`.
- Numbers are digits with an optional `.digits`; exponents, hexadecimal and underscores are not in SPEC.md and are malformed (E0104). A number running into letters (`1e5`) is one error.
- Identifiers are ASCII; a non-ASCII letter is E0101 with a message saying so. A leading byte-order mark is skipped and still counts in columns.
- Newline token spans cover the line break itself (`line:col` to `line+1:1`); comments exclude the line break and any `\r`.

## Parser

- Every member list rejects a trailing comma (E0116, with a fix): import lists, type arguments and parameters, parameters, tuples and arrays too, not only the lists SPEC.md names, so the rule has no exceptions.
- A missing comma between two members is reported with an insertion fix, and parsing goes on as if the comma were there.
- A binding's left side is `Type name` when it is longer than one token and ends with a lower-case name; otherwise it is a pattern (`Box(inner) = box` is accepted as a pattern and left to the checker's irrefutability check).
- A function parameter's name must be on the same line as its type. Inside parentheses the lexer drops newlines, and a name on a later line is far more often the next declaration after an unclosed `(`.
- Comparisons are non-associative: `a < b < c` is E0108, and it parses left-associatively for recovery.
- `else` on the line after the `}` of an `if` is E0114, with a fix joining the lines; the `else` is then accepted.
- An instance method written with types (`eq(Int a, Int b)`) or a result type is an error; the names are kept.
- Old-syntax constructs reported with E0123, with a fix where it is mechanical: `let` (delete), `=>` (`->`), `data` (`type`), `handle` (`match`), `return(x) ->` as an arm (`else x ->`), `assert e` (`assert(e)`), `name(x) = e` as an instance method (`{ e }`). Reported without a fix: `! row` after a type, `where` clauses, `test "name" { }`, `deriving`, untyped constants (`answer = 42`), old signatures (`name: Type`, skipped after the colon diagnostic).
- Error recovery synchronizes at declaration boundaries (a newline at bracket depth 0) and at closing brackets. A declaration keyword in column 1, or a column-1 line shaped like a function header (`name(...) ->`, or `{ ... }` before `class`, `instance` or `name(`), ends any open parenthesized list or block, so an unclosed bracket costs one diagnostic (E0111, with the opener's span and a related span) instead of the rest of the file.
- Two diagnostics are never reported at the same offset; nesting beyond 1000 levels is E0112 and stops parsing, so no input can exhaust the stack.
- A node that consumed no tokens gets a zero-width span at the end of the previous token, where its missing children (Bad nodes) are placed as well, so child spans always lie inside their parents.
- `ParseImports` scans the header line by line and lexes only import lines, one at a time; `Parse` uses the same scanner, so an import never continues onto the next line, and both return identical imports and header diagnostics.

## Formatter

`kelp fmt` has one layout and no options. Its rules:

- Width 100 columns, indentation two spaces. A construct that may be printed on one line is printed so only when it fits in the width; otherwise it breaks as described below. Lines may still exceed the width when a single token (a long string) does.
- Layout groups are decided outermost first: an argument list breaks before the expressions inside it.
- Always broken: type bodies (fields and variants), effect, class and instance bodies, function and class-method bodies, `match` arms, and blocks with more than one step. Empty bodies print as `{}`.
- One line when they fit: instance-method bodies, `if`/`else` chains whose branches hold only a result (`if c { a } else { b }`; one branch with steps breaks them all), blocks holding only a result, record literals and types (`{ a = 1, b }`, `{ Int x | r }`), requirements, parameter and argument lists, tuples, arrays, pipes and operator chains.
- Broken lists: one member per line, indented, closing bracket on its own line, no trailing comma. A last argument that is a lambda with a block or `match` body (or a `match`) stays on the call's line when that line fits: `map(xs, (x) -> {` ... `})`.
- Broken pipes put each `|>` at the start of an indented line; broken operator chains (one precedence level) put the operator at the end of the line and indent the operands. Both forms read back the same because of the newline rules.
- Spacing: one space around binary operators, `->`, `=` and after commas; spaces inside record and requirement braces (`{ Go }`), none inside parentheses, brackets and type arguments.
- Blank lines: where the source has one or more blank lines between two declarations, members, steps or arms, one is kept; none is added. Imports are followed by exactly one blank line. No blank line at the start or end of a body.
- Comments are placed by span. A comment on its own line goes before the next declaration, member, step or arm (or before the closing brace when it is the last thing in a body), keeping a preceding blank line. A comment after code stays at the end of that line. A comment inside an expression that has no such slot moves to the next slot. Any comment inside a list forces that list to break.
- Expressions are printed from the tree: parentheses only where the source had them (`Paren` nodes), strings re-escaped canonically (`\n \t \" \\`, other control characters as `\u{...}`, everything else literally), numbers as written.
- Import order and declaration order are kept, because reordering would change the tree.
