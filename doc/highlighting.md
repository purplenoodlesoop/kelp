# Highlighting

What the parts of a Kelp file are, and how to colour them. The reference is the
compiler: `kelp highlight <file>` prints a file as HTML with the colours below, and
`kelp highlight --json <file>` one object for each part, with its kind. It takes the
kinds from the compiler's tokens and syntax tree (`internal/highlight`), so they are
facts and no patterns. Every other highlighter for Kelp has to say the same.

## The kinds

The colours are for a dark ground, `#06222d`, and a light one, `#fbfdf9`; text without a
kind has the colour of `local`. All of them have a contrast of at least 4.5 to 1.

| Kind | What it is | Example | Dark | Light | |
|---|---|---|---|---|---|
| `keyword` | The thirteen reserved words, `go` and `js` after `import`, and `with` where a step begins | `match`, `abort` | `#a9b8f5` | `#4a55b8` |  |
| `operator` | Operators, and the signs `=`, `->`, `\|` and `...` | `\|>`, `++` | `#8fb3ad` | `#4f6e6c` |  |
| `punctuation` | Brackets, also `<` and `>` around the arguments of a type, commas, points, and `_` | `[`, `,` | `#7d9f9b` | `#5e7775` |  |
| `comment` | `//` to the end of its line | `// why` | `#7a9c97` | `#627a77` |  |
| `doc` | A documentation comment | `/// What it is for` | `#9dbfb0` | `#4a6d61` |  |
| `number` | A number with its sign | `-1.5e-9`, `0xFF` | `#f3c6a5` | `#8f5217` |  |
| `character` | A character | `'a'` | `#b9e4a0` | `#3b7526` |  |
| `string` | Text, with its quotes | `"no order"` | `#b9e4a0` | `#3b7526` |  |
| `escape` | An escape in text or a character | `\n`, `\u{20AC}` | `#e8f2a0` | `#646f00` |  |
| `interpolation` | The signs around code in text; the code has its own kinds | `${`, `}` | `#f2fff8` | `#06242c` |  |
| `external` | What something outside Kelp is called: the path of a Go package, the external name of a field or variant | `as "user_id"` | `#9fd6b0` | `#25704c` |  |
| `type` | A type, where it is declared and where it is used | `Order`, `Int` | `#7fccbd` | `#0b6b73` |  |
| `typevar` | A type variable, also one that stands for effects | `a`, `r` | `#b5ded6` | `#35787a` | italic |
| `effect` | An effect, or a name for a set of requirements | `Orders`, `Go`, `Fail` | `#ff9d78` | `#b03a1a` | bold |
| `class` | A type class | `Show`, `Functor` | `#8cc4ee` | `#1f66a5` |  |
| `module` | A module or a Go package, in an import and before a name | `Std.Map`, `Array` in `Array.get` | `#9ab6c6` | `#526b7a` |  |
| `variant` | A variant, and a type's name where it builds or matches a value | `Some`, `None`, `Order(...)` | `#eeb0d4` | `#a0357a` |  |
| `literal` | `True` and `False` | `True` | `#f3c6a5` | `#8f5217` |  |
| `declaration` | The name of a function, an operation or a method where it is declared | `another` in `Order another[Orders](...)` | `#f0c95a` | `#7a5a0a` | bold |
| `function` | The same names where they are used; what is called after a point, `map` in `users.map(f)`, too | `find` in `Orders.find(id)` | `#f0c95a` | `#7a5a0a` |  |
| `constant` | A constant outside functions, declared and used; a value of a Go package | `Http.StatusOK` | `#f3c6a5` | `#8f5217` |  |
| `parameter` | A parameter of a function, a lambda or an operation arm, where it is declared and used | `id` | `#efe3c8` | `#5c4a1e` |  |
| `local` | A name bound by a step, a pattern or `else` | `order = ...` | `#d6e8df` | `#06242c` |  |
| `field` | A field or a label, declared, given, matched and read | `id` in `order.id` and `Order(id = "1")` | `#c2d8ea` | `#35506a` |  |

The idea behind them: what a function can touch is what one reads Kelp for, so effects have
the only warm red and are a little bolder, in the brackets and wherever an operation is
called. Everything that is a type or like one is green to blue, everything that is called is
gold, and values one builds are pink. Names of values stay close to plain text, and brackets
and signs stand back. In a theme with colours of its own, keep these relations rather than
the values, and never give two of type, effect, class, variant, function and module the same
colour.

## What a name is

- A bare name is the innermost parameter or local name around it, then a function or
  constant of the file, then a function of the prelude. A parameter that is called stays a
  parameter. A name that nothing binds is a function if it is called anywhere, and otherwise
  taken for a local one.
- `User(id, name)` builds or matches fields by names in scope, and `id` is that name: a
  parameter or a local name. In `User(id = x)` it is a field.
- One file does not say whether an imported name is a type, an effect or a class. For `Std`
  and `Lib` it is known. Any other name is an effect where only an effect can stand (an
  operation arm, the brackets of a function type) and a class where only a class can (after
  `instance`, in the brackets of a class); in the brackets of a function `Name<a>`, applied to
  a type variable or to `Each<f, a>`, is a class and any other an effect. What one place tells holds in the
  whole file.
- Before a point, a name is an effect or a class if it is known as one, and otherwise a
  module. `Random` is both: `Random.between` is the effect's operation, `Random.pick` a
  function of the module.
- A name of a Go package is a function where it is called and a constant where it is not; with
  named fields it builds a struct and is a variant. The compiler would have to load the
  package to know more.

## A file that does not parse

It gets the same kinds wherever the parser finds its way again. A name in a part it
stepped over is told by what stands beside it: `name(` is a function, `Name(` a variant,
`Name.` a module. What is no part of Kelp has no kind.

## Without the compiler

A web page or an app shows Kelp without the compiler, and shows pieces that do not parse
alone. For the website there is a small reader of the grammar in TypeScript,
`website/src/code/kelp`; one in Dart follows it line by line and lives in the program that uses
it. They are held to the reference:

- **On whole files** each character has the same kind. `website/test/files.txt` has a hash
  of what the reference says of every Kelp file in this repository that parses.
- **On pieces** - declarations, signatures without a body, arms, expressions, steps, and
  blocks with a line `...` in them - each character has the kind it has in the whole file,
  except where the piece cannot tell. `website/test/samples.jsonl` has such pieces.

These are all the exceptions, and `website/test/highlight.test.ts` allows no other:

1. A name that is bound outside the piece is a function if the piece calls it and a local
   name otherwise, though it is a parameter, a local name, a constant or a function.
2. An effect or a class that the libraries do not have is a module before a point, where
   nothing in the piece says what it is, and a type where it stands alone, as `Orders` or
   `Orders<Int>`. A module or a type with the name of a library's effect or class is taken
   for that one. `Repo.Users.find()` is an effect's, also when `Users` is a class.
3. `Site.Missing` is taken for a name of Go, a function or a constant, when the import of
   `Site` is not there, though it is a variant.
4. `noise()` and `save(User)`, declarations without a result, a body or a name for a
   parameter, look like a call.
5. A single arm with nothing but names, or one variant, in parentheses, `(a, b) -> a + b` or
   `(Some(a)) -> a`, looks like a lambda, so its names are parameters. The type `(k, v)`
   alone looks like two values.

A piece on a page or in an answer stands among others, and those tell what it cannot: where
one block declares `effect Orders`, a plain `Orders` or `Orders.find` in the text is that
effect. So a page's blocks are read first, and its other pieces with the names that they
declare, import and use (`namesOf`). What a piece says itself comes first.

A name alone in the text, with or without arguments, is what it would be in a signature's
brackets if the libraries or the page know it: `Fail<String>` is an effect, `Show` a class and
`None` a variant. Any other is a type. `with` alone is the keyword.

After a change to a Kelp file or to the reference, `go test ./internal/highlight -update`
writes both files again, and `npm test` in `website/` reads them. With `-cuts <file>` the
first also writes every piece of every file, for `KELP_SAMPLES=<file> npm test`.
