# A language becomes data

Go's `regexp` takes a text in a language of its own, which can be malformed, and in
which `.` in a name matches anything. Written as data, a pattern cannot be malformed,
so there is no error to handle, and a text in it is only that text.
`Lib.Regex` is this in full; here is how one begins.

```kelp pattern/Pattern.kelp
/// Finding text by its form, over Go's `regexp`.

import Std.String
import go "regexp" as Regexp

/// The form of a piece of text.
type Pattern =
  /// Exactly this text.
  | Text(String)
  | Digit
  | Letter
  /// One after another.
  | Sequence(Array<Pattern>)
  /// The first of these that fits.
  | Either(Array<Pattern>)
  /// As often as it fits, at least once.
  | Many(Pattern)

/// Every piece of the text that has the form, from left to right.
Array<String> findAll[Go](Pattern pattern, String text) {
  // A Go slice is mutable: copy it into an Array before it leaves.
  Regexp.MustCompile(pattern._written()).FindAllString(text, -1).sliceToArray()
}

String _written(Pattern pattern) {
  match pattern {
    Text(text) -> Regexp.QuoteMeta(text),
    Digit -> "[0-9]",
    Letter -> "\\p{L}",
    Sequence(parts) -> String.join(parts.map(_written), ""),
    Either(parts) -> "(?:${String.join(parts.map(_written), "|")})",
    Many(part) -> "(?:${part._written()})+"
  }
}
```

```kelp pattern/Main.kelp
import Pattern (Pattern)

findsVersions[Test, Go]() {
  number = Many(Digit)
  version = Sequence([number, Text("."), number])
  Test.assertEqual(["1.12", "2.0"], version.findAll("from 1.12 to 2.0, not 3x4"))
}
```
