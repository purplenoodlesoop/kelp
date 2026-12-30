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

An effect is a menu. It says that you can find an order and save one, without saying how. A function that uses that effect has the name in its brackets, and the lines inside show where it touches the world:

```kelp
Order another[Orders, Fail<String>](String id) {
  order = Orders.find(id).orFail("no order ${id}")
  bigger = order.addCup()
  Orders.save(bigger)
  bigger
}
```

`Orders.find` and `Orders.save` ask the world for something. `order.addCup()` doesn’t, and you can tell without opening it.

## Names you will meet in brackets

| In the brackets                            | The function can                                      |
| ------------------------------------------ | ----------------------------------------------------- |
| nothing                                    | only calculate                                        |
| `Fail<String>`                             | give up, with text that says why                      |
| `State<Int>`                               | read and change one number given to it for this       |
| `Async`                                    | wait, and do several things at once                   |
| `Log`, `Clock`, `Random`                   | write to the log, ask for the time or wait, roll dice |
| a name of the program’s own, like `Orders` | do what that effect lists                             |
| `Go`                                       | do anything: files, network, the lot                  |

Good Kelp keeps `Go` at the edges. When you review a change and `Go` turns up in the brackets of something that used to calculate prices, that’s the line to ask about.
