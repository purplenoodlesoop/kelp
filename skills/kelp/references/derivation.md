# Classes every type gets

A class with instances for the parts of a type is derived for every type that
has no instance of its own. The parts are prelude types: a product (one
variant, a tuple, a record) is `Record<label, fields>` with `Field<label, t,
rest>` ending in `NoFields`; several variants are `Variants<label, cases>` with
`Case<label, fields, rest>` ending in `NoCases`. `Known.label()` gives a name.

```kelp
/// How many values a thing holds.
class Count<a> {
  Int count(a value)
}

instance Count<Int> {
  count(value) { 1 }
}

instance Count<Record<label, fields>>[Count<fields>] {
  count(value) { Count.count(value.fields) }
}

instance Count<Field<label, t, rest>>[Count<t>, Count<rest>] {
  count(value) { Count.count(value.value) + Count.count(value.rest) }
}

instance Count<NoFields> {
  count(value) { 0 }
}

instance Count<Variants<label, cases>>[Count<cases>] {
  count(value) { Count.count(value.cases) }
}

instance Count<Case<label, fields, rest>>[Count<fields>, Count<rest>] {
  count(value) {
    match value {
      IsCase(fields) -> Count.count(fields),
      OtherCase(rest) -> Count.count(rest)
    }
  }
}

instance Count<NoCases> {
  count(value) { 0 }
}

type Point(Int x, Int y)

type Shape = Dot | Line(Point from, Point to)

counts[Test]() {
  Test.assertEqual(2, Count.count(Point(x = 1, y = 2)))
  Test.assertEqual(0, Count.count(Dot))
  Test.assertEqual(4, Count.count(Line(from = Point(x = 0, y = 0), to = Point(x = 1, y = 1))))
}
```

A class that needs names asks for `Known<label>` in the instance and reads
`Label<label> label = Known.label()`: `label.name` is the written name,
`label.external` the one after `as`, `label.form` whether the fields are named.
`Eq`, `Ord`, `Show` and `Hash` are written this way in the prelude.

## Types that are a text

A type with an instance of `Textual`, an address or a day, is one thing to most
classes and not its parts. A class takes all of them with an instance for `AsText`,
which comes before `Record` and `Variants` and after an instance that is written:

```kelp
import Std.Time (Date)

type Cell = Number(Int) | Written(String)

class ToCell<a> {
  Cell toCell(a value)
}

instance ToCell<Int> {
  toCell(value) { Number(value) }
}

instance ToCell<AsText<label, a>>[Textual<a>] {
  toCell(value) { Written(Textual.format(value.value)) }
}

aDayIsItsText[Test]() {
  Option<Date> day = Time.parseDate("2026-12-22")
  Test.assertEqual(Some(Written("2026-12-22")), Functor.map(day, ToCell.toCell))
}
```

## A record of something for each field

`Each<f, record>` is a built-in type: the same fields, each in `f`. `Each<Column, User>` is
`(Column<String> id, Column<Int> age)`. It takes a closed record or a type with one variant
whose fields are named. With an instance for `Record` that makes a `Column` out of each
label, a library gets the names of the fields from the type, and its caller writes
`user.age`. The `kelp-wrappers` skill has the whole of it, "Names come from types".
