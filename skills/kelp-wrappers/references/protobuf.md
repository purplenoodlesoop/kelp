# Messages of a `.proto` in Kelp

`protoc-gen-kelp` writes a module of types from a `.proto`, for `Lib.Protobuf` and `Lib.Rpc`.

- A file of types beside the `.proto` gives fields types of Kelp's, `island.v1.Peer.address =
  Lib.Ip.Ip`, or `Option<...>` for one that may be missing.
- A number that is 0 counts as missing unless the field is `optional` in the `.proto`.
- Google's messages are `Lib.Protobuf.Timestamp` and so on, and a `Timestamp` can be a
  `Std.Time.Instant`.
