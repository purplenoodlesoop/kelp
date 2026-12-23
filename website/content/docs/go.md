---
title: Standing on Go
section: Reading Kelp
order: 6
---

# Standing on Go

Kelp is turned into Go, a widely used language from Google, and it uses Go’s libraries directly. A line at the top of the file fetches one:

```kelp
import go "strings" as Strings
```

From then on its functions can be called like any other:

```kelp
String loud(String text) {
  Strings.ToUpper(text)
}
```

`loud` has no brackets, although it calls Go. Kelp reads the Go code, and when it can show that a function only calculates, it says so. Everything else needs `Go` in the brackets:

```kelp
String firstLine[Go, Fail<FileError>](String path) {
  text = File.read(path)
  getOr(Array.get(String.split(text, "\n"), 0), "")
}
```

This one opens a file, and that can go wrong. Both facts are in the first line.

## What this doesn’t buy you

Kelp shows that you’re calling Go. It can’t make a Go library careful. If a library crashes in something it started by itself, the program goes down with it, as it would in Go.
