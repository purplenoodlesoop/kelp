# Shared state and waiting

A pool of connections, with `retry` until one is free:

```haskell
withConnection pool use = bracket take give use
 where
  take = atomically $ readTVar pool >>= \case
    [] -> retry
    free : rest -> free <$ writeTVar pool rest
  give c = atomically $ modifyTVar' pool (c :)
```

Waiting for a value is what a channel does, so the channel is the pool:

```kelp
import Std.Array
import Std.Chan (Chan)
import Std.Task

type Connection(Int number)

Chan<Connection> pool[Async](Array<Connection> connections) {
  free = Chan.make(Array.length(connections))
  Foldable.forEach(connections, (connection) -> give(free, connection))
  free
}

a withConnection[Async, r](Chan<Connection> free, a fn[r](Connection) use) {
  using(() -> take(free), (connection) -> give(free, connection), use)
}

Connection take[Async](Chan<Connection> free) {
  match Chan.receive(free) {
    Some(connection) -> connection,
    None -> unreachable("the pool is never closed")
  }
}

give[Async](Chan<Connection> free, Connection connection) {
  Chan.send(free, connection)
}

moreWorkThanConnections[Test, Async]() {
  free = pool([Connection(number = 1), Connection(number = 2)])
  done = Task.all([1, 2, 3, 4], 4, (n) -> withConnection(free, (_) -> n * 10))
  Test.assertEqual([10, 20, 30, 40], done)
}
```

Several `TVar`s that `atomically` keeps in step are one value. The transaction
is a pure function that needs no tasks to be tested:

```kelp
import Std.Map (Map)

type Seats(Int free, Map<String, Int> byGuest)

/// The seat number, `None` when all are taken. A guest who has a seat keeps it.
(Option<Int>, Seats) take(Seats seats, String guest) {
  match Map.get(seats.byGuest, guest) {
    Some(seat) -> (Some(seat), seats),
    None if seats.free == 0 -> (None, seats),
    None -> {
      seat = seats.free
      (Some(seat), Seats(free = seat - 1, byGuest = Map.insert(seats.byGuest, guest, seat)))
    }
  }
}

// In a program with tasks: atomic, without `atomically`.
Option<Int> reserve[State<Seats>](String guest) {
  State.modify((seats) -> take(seats, guest))
}

aGuestKeepsTheSeat[Test]() {
  one = Seats(free = 1, byGuest = Empty.empty())
  ((first, again, other), _) = runState(one, () -> (reserve("Ann"), reserve("Ann"), reserve("Bo")))
  Test.assertEqual((Some(1), Some(1), None), (first, again, other))
}
```
