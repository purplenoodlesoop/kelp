# Classes and instances

A method is called after a dot, `x.show()`, or through its class: `Show.show(x)`,
`Functor.map(xs, f)`. Operators are methods too (`==` is `Eq`, `<` is `Ord`,
`+` is `Num`, `++` is `Append`).

**`Eq`, `Ord`, `Show` and `Hash` are derived** for every declared type, tuple and
record whose parts have them: nothing to write. `Ord` follows the order of the
variants and fields, and `Show` prints a value as it is written. Not derived:
opaque types, a type holding a function, and `Hash` of a type holding a
`Float`. An instance you write takes precedence. For an opaque type whose derived
instance is right, state it without a body: `instance Eq<Token>`.

```kelp
// `==` and `<` are derived; `Show` is written here to print it differently.
type Money(Int cents)

instance Show<Money> {
  show(value) { "${value.cents} cents" }
}

class Priced<a> {
  Money price(a item),
  // A method with a body is a default.
  Bool isFree(a item) {
    Priced.price(item) == Money(cents = 0)
  }
}

type Book(Int pages)

instance Priced<Book> {
  price(item) { Money(cents = item.pages * 2) }
}

// A constraint goes in the same brackets as effects.
Money dearest[Priced<a>](Array<a> items) {
  Foldable.fold(items, Money(cents = 0), (most, item) -> Ord.max(most, Priced.price(item)))
}

pricing[Test]() {
  Test.assertEqual("20 cents", "${dearest([Book(pages = 10), Book(pages = 3)])}")
  Test.assert(!Priced.isFree(Book(pages = 1)))
  Test.assert(Money(cents = 1) < Money(cents = 2))
}
```

- Instance methods have no types and a block body, and commas between them.
  Superclasses and instance
  contexts are requirements: `class Ord<a>[Eq<a>]`,
  `instance Show<Box<a>>[Show<a>]`.
- One instance per class and type, in the module of the class or of the type.
- `references/library.md` lists the classes of the prelude and their methods.

Maps and sets are `Std.Map`, `Std.Set`, `Std.SortedMap` and `Std.SortedSet`
(`references/library.md`). Writing a class that is derived too:
`references/derivation.md`. `Each<Column, Device>` is the record `Device` with every field
in a `Column`, so that code can name a field of a type and the compiler checks it: the
`kelp-wrappers` skill has an example.
