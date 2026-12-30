---
title: Making choices
section: Reading Kelp
order: 3
---

# Making choices

`match` looks at a value and picks the line that fits:

```kelp
Int price(Order order) {
  each = match order.size {
    Small -> 3,
    Medium -> 4,
    Large -> 5
  }
  each * order.cups
}
```

Read `->` as “then”. If the shop adds an `ExtraLarge`, this stops building until somebody says what it costs, so a forgotten case is an error rather than a surprise in production.

There is `if` as well, for plain yes or no: `if wanted == only.id { Some(only) } else { None }`.

## When there may be nothing

Many programs break because something was expected and wasn’t there. In Kelp, a value that can be missing says so in its type:

```kelp
String receipt(Option<String> name) {
  match name {
    Some(person) -> "Thank you, ${person}!",
    None -> "Thank you!"
  }
}
```

An `Option<String>` is either `Some` text or `None`. You can’t use the text before you’ve looked, so nobody forgets to.

Its sibling is `Result`, which is either `Ok` with the answer or `Err` with what went wrong.

## One step after another

A dot after a value calls one of its functions, and the next dot does something with the result. It reads like a list of instructions:

```kelp
Array<Int> prices(Array<Order> orders) {
  orders.filter((order) -> order.cups > 0).map(price)
}
```

Take the orders, keep those with at least one cup, and work out the price of each. Here `(order) -> order.cups > 0` is a small function without a name, meaning “given an order, are there more than zero cups?”
