# Names come from types

`Each<Column, Device>` is the record `Device` with every field in a `Column`:
`(Column<String> name, Column<Int> since)`. With an instance that derives the names, a
caller writes `device.since`, and the compiler knows that it exists and that it is a
number. The library writes `Each<Column, row>` with its own type variable, so that the caller
names the row and nothing else.

```kelp names/Table.kelp
/// The columns of a type, by its fields.

import Std.Json

/// A column that holds an `a`.
opaque type Column<a>(String name)

/// A table with a row for each `row`.
opaque type Table<row>(String name, Each<Column, row> columns)

/// `Table<Device> devices = Table.of("devices")`
Table<row> of[Columns<Each<Column, row>>](String name) {
  Table(name, columns = Columns.columns())
}

/// Which rows are meant.
opaque type Condition(String text)

/// The column holds this value.
Condition is[Show<a>](Column<a> column, a value) {
  Condition(text = "${column.name} = ${value}")
}

/// What finds these rows, for a person to read.
String explain(Table<row> table, Condition fn(Each<Column, row>) condition) {
  "${table.name} where ${condition(table.columns).text}"
}

/// Records of columns, by derivation.
class Columns<a> {
  a columns()
}

instance Columns<Record<label, fields>>[_Fields<fields>] {
  columns() { Record(fields = _Fields.all()) }
}

class _Fields<a> {
  a all()
}

instance _Fields<NoFields> {
  all() { NoFields }
}

instance _Fields<Field<label, column, rest>>[Known<label>, _Named<column>, _Fields<rest>] {
  all() {
    Label<label> label = Known.label()
    Field(
      value = _Named.named(getOr(label.external, Json.snakeCase(label.name))),
      rest = _Fields.all()
    )
  }
}

class _Named<a> {
  a named(String name)
}

instance _Named<Column<a>> {
  named(name) { Column(name) }
}
```

```kelp names/Main.kelp
import Table (Column, Table)

type Device(String name, Int since, Bool isLost)

Table<Device> devices = Table.of("devices")

namesTheColumnByItsField[Test]() {
  lost = Table.explain(devices, (device) -> Table.is(device.isLost, True))
  Test.assertEqual("devices where is_lost = True", lost)
}
```

`device.isLots` is then the error "has no field isLots, did you mean isLost?", and
`Table.is(device.since, "monday")` "expected Int, found String".
