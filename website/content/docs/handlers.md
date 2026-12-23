---
title: Pretending, for tests
section: Reading Kelp
order: 5
---

# Pretending, for tests

An effect says what can be asked for. A handler answers. It’s a `match` whose arms are the questions:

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

- Asked to find an order? You have exactly one. Hand it over if the number fits.
- Asked to save? Nod, and do nothing. `_` means “whatever it is, I don’t need it”.
- It gives up? Stop everything (`abort`) and answer with the message.
- It finished? Then this is the order.

The brackets are gone from the first line, because every question is answered inside. The whole thing only calculates now, and so it’s easy to test:

```kelp
aCupIsAdded[Test]() {
  latte = Order(id = "7", size = Medium, cups = 1)
  Test.assertEqual(Ok(Order(...latte, cups = 2)), withOneOrder(latte, "7"))
  Test.assertEqual(Err("no order 8"), withOneOrder(latte, "8"))
}
```

`assertEqual` puts the expected result first. Tests are the best place to start when you want to know what a piece of a program is supposed to do.

## Setting up a program

A real program needs several answers at once: a database, a clock, a log. `with` sets one up for everything below it:

```kelp
Array<Option<Int>> quotes[Roasters, Async](Array<String> roasters) {
  Task.all(roasters, 100, (roaster) -> {
    with Task.timeout(Time.seconds(2))
    Roasters.quote(roaster)
  })
}
```

Read `with` as “from here to the closing brace”. This one gives each roaster two seconds to answer.
