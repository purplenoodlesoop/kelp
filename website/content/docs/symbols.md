---
title: Every sign on the screen
section: Look it up
order: 7
---

# Every sign on the screen

Keep this open next to the code.

| Sign                     | Read it as                                          |
| ------------------------ | --------------------------------------------------- |
| `Int price(Order order)` | price takes an order and gives a whole number       |
| `[Orders, Go]`           | it can touch these, and nothing else                |
| `{ ... }`                | the steps; the last one is the answer               |
| `=`                      | is, from here on                                    |
| `==` `!=`                | is the same as, is not                              |
| `->`                     | then; in a small function, gives                    |
| `(order) -> ...`         | a function without a name                           |
| `orders.map(price)`      | do this with orders; the same as map(orders, price) |
| `++`                     | glued to                                            |
| `&&` `\|\|` `!`          | and, or, not                                        |
| `"no order ${id}"`       | text with a hole for `id`                           |
| `Array<Order>`           | a list of orders                                    |
| `Option<Order>`          | an order, or nothing                                |
| `Some(x)` `None`         | there it is, there is none                          |
| `Ok(x)` `Err(e)`         | it worked, it didn’t                                |
| `...order`               | everything else as it was                           |
| `with ...`               | from here to the closing brace                      |
| `_`                      | I don’t need this                                   |
| `_ = ...`                | do it, and deliberately ignore what comes back      |
| `()`                     | nothing                                             |
| `//`                     | a note for people                                   |
| `///`                    | a note that explains what follows                   |

## The thirteen words

`import`, `as` and `export` deal with other files. `type` and `opaque` make new kinds of things, though an opaque one can only be made where it was defined. `effect` lists what can be asked of the world, and `class` and `instance` say what several types have in common. `fn` is the type of a function; `match`, `if` and `else` choose, and `abort` stops early. That’s all of them.
