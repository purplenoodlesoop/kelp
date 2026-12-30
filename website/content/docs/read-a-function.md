---
title: One function
section: Reading Kelp
order: 1
---

# Read one function

You don’t have to write Kelp to follow it. If you can read one function, you can read most of a program, because a program is little else.

```kelp
Int double(Int number) {
  number * 2
}
```

Read it from left to right:

1. `Int` is what you get back: a whole number.
2. `double` is the name.
3. `(Int number)` is what you have to give it.
4. Between the braces is how it’s done. **The last line is the answer**, and there is no `return`.

To use it, somebody writes `double(21)` and gets 42.

## The part to look for

Some functions have square brackets between the name and the parentheses:

```kelp
Order another[Orders, Fail<String>](String id) {
  order = Orders.find(id).orFail("no order ${id}")
  bigger = order.addCup()
  Orders.save(bigger)
  bigger
}
```

The brackets list everything this function can touch besides what it was given: the order book, and the right to fail with a message. `double` has no brackets, so it can touch nothing.

That’s the one habit worth learning: **look at the brackets first.** If they’re missing, the function only calculates. If they say `Go`, it can do anything a normal program can, so read that one carefully.

The compiler checks the list. A function that reads a file and doesn’t say so is not a Kelp program.
