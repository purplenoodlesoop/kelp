# Messages of a `.proto` in Kelp

`protoc-gen-kelp` writes a module of types from a `.proto`, for `Lib.Protobuf` and `Lib.Rpc`.

- A file of types beside the `.proto` gives fields types of Kelp's, `island.v1.Peer.address =
  Lib.Ip.Ip`, or `Option<...>` for one that may be missing.
- A number that is 0 counts as missing unless the field is `optional` in the `.proto`.
- Google's messages are `Lib.Protobuf.Timestamp` and so on, and a `Timestamp` can be a
  `Std.Time.Instant`.

## Calling

Who calls needs `Calls`, for a method that streams `CallStreams`, and no `Go`: `Client.run` makes
the calls for real, in `main`, and a test answers them itself, with messages in their binary form.

```kelp from=tests/wrappers/RpcAnswersTest.kelp
/// For `main`: `Client.run(() -> doubled(target, 7))`.
Int32 doubled[Calls, Calling](Target target, Int32 number) {
  target.connect((connection) ->
    connection.call(Everything.talkFail, Inner(value = number), Client.usual).value
  )
}

aNumberIsDoubled[Test, Async]() {
  answer = match try(() -> doubled(_target, 7)) {
    Calls.call(_, path, _, _) -> {
      Test.assertEqual(Everything.talkFail.path, path)
      Ok(Protobuf.encode(Inner(value = 14)))
    }
  }
  Test.assertEqual(Ok(14), answer)
}
```

A connection lasts as long as the action of `connect`; one for all calls to a server is enough.
A call lives in the task that asks for it: one under `Task.uncancelled` goes on while `Client.run`
around it stops. `CallStreams.stream(_, path, sending, _, answers)` is answered by sending the
messages to `answers` and giving `Ok(())`.

## Answering

An answer has `[Calling]`, which is `Async` and `Fail<RpcError>`, and the effects of the program. The
`send` of a stream needs no more: `Server.streaming(watch, (call, request, send) -> ...)`. `Go` is for
`Server.serve` alone.
