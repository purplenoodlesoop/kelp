---
title: Touching the world
section: Reading Kelp
order: 4
---

# Touching the world

Sooner or later a program has to save something. In Kelp you first write down what can be asked for:

```kelp
effect Orders {
  Option<Order> find(String id),
  save(Order order)
}
```

An effect is a menu. It says that you can find an order and save one, and not how. A function that wants to use it puts the name in its brackets, and its lines then say where the world is touched:

```kelp
Order another[Orders, Fail<String>](String id) {
  order = Orders.find(id) |> orFail("no order ${id}")
  bigger = addCup(order)
  Orders.save(bigger)
  bigger
}
```

`Orders.find` and `Orders.save` ask the world for something. `addCup(order)` doesn’t, and you can tell without opening it.

## Names you will meet in brackets

| In the brackets                       | The function can                                      |
| ------------------------------------- | ----------------------------------------------------- |
| nothing                               | only calculate                                        |
| `Fail<String>`                        | give up, with a text that says why                    |
| `State<Int>`                          | read and change one number that it was given for this |
| `Async`                               | wait, and do several things at once                   |
| `Log`, `Clock`, `Random`              | write to the log, ask for the time, roll dice         |
| a name of the program’s own, `Orders` | what that effect lists                                |
| `Go`                                  | anything: files, network, the lot                     |

Good Kelp keeps `Go` at the edges. When you review a change and `Go` turns up in the brackets of something that used to calculate prices, that’s the line to ask about.
