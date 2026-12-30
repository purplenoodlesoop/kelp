---
title: Pretending, for tests
section: Reading Kelp
order: 5
---

# Pretending, for tests

An effect says what can be asked for, while a handler answers. It’s a `match` whose arms are the questions:

```kelp
Result<String, Order> withOneOrder(Order only, String id) {
  match another(id) {
    Orders.find(wanted) -> if wanted == only.id { Some(only) } else { None },
    Orders.save(_) -> (),
    Fail.raise(message) -> abort Err(message),
    else order -> Ok(order)
  }
}
```

Read it as a script for somebody playing the order book:

- When asked to find an order, you have exactly one, so hand it over if the number fits.
- When asked to save, nod and do nothing; `_` means “whatever it is, I don’t need it”.
- If the function gives up, stop everything (`abort`) and answer with the message.
- Once it finishes, that’s the order.

The brackets are gone from the first line because every question is answered inside. The whole thing only calculates now, so it’s easy to test:

```kelp
aCupIsAdded[Test]() {
  latte = Order(id = "7", size = Medium, cups = 1)
  Test.assertEqual(Ok(Order(...latte, cups = 2)), latte.withOneOrder("7"))
  Test.assertEqual(Err("no order 8"), latte.withOneOrder("8"))
}
```

`assertEqual` puts the expected result first. Tests are the best place to start when you want to know what a piece of a program is supposed to do.

## Setting up a program

A real program needs several answers at once, such as a database, a clock and a log. `with` sets one up for everything below it:

```kelp
Array<Option<Int>> quotes[Roasters, Async](Array<String> roasters) {
  Task.all(roasters, 100, (roaster) -> {
    with Task.timeout(Time.seconds(2))
    Roasters.quote(roaster)
  })
}
```

Read `with` as “from here to the closing brace”. This one gives each roaster two seconds to answer.
