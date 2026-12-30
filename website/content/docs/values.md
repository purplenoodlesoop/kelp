---
title: Values and types
section: Reading Kelp
order: 2
---

# Values and types

Names that start with a capital letter are kinds of things, while those that start with a small letter are the things themselves.

| You see         | It is                                    |
| --------------- | ---------------------------------------- |
| `42`            | an `Int`, a whole number                 |
| `1.5`           | a `Float`, a number with a fraction      |
| `"latte"`       | a `String`, a piece of text              |
| `True`, `False` | a `Bool`, yes or no                      |
| `[1, 2, 3]`     | an `Array<Int>`, a list of whole numbers |
| `()`            | nothing worth mentioning                 |

A name gets its value once, with `=`. There’s no way to change it later, so when you’ve read what `each` is, it stays that way.

Text can have holes in it, filled with whatever stands in `${...}`:

```kelp
String shout(String text) {
  "${text}!"
}
```

## Things made of parts

```kelp
type Order(String id, Size size, Int cups)
```

An order has a number, a size and an amount. You make one with `Order(id = "7", size = Medium, cups = 1)` and read a part with a dot: `order.cups`.

Nothing changes in place, so a changed order is a new order. The three dots mean “everything else as it was”:

```kelp
Order addCup(Order order) {
  Order(...order, cups = order.cups + 1)
}
```

## Things that are one of several

```kelp
type Size = Small | Medium | Large
```

A size is one of these three and never anything else. Each choice can carry something with it:

```kelp
type Payment = Cash | Card(String number)
```

Only a card has a number, so nobody can ask cash for one.
