---
title: What Kelp is
section: Look it up
order: 6.5
---

# What Kelp is

**Kelp** is a general-purpose, statically typed, purely functional programming language with type inference and strict evaluation. It compiles to Go and is designed for AI agents to write and to read. A function’s signature lists every effect that the function may have, such as reading files or using the network, and the compiler checks that list. Kelp combines algebraic effects and handlers with type classes, algebraic data types and pattern matching, and imports Go packages without hand-written bindings.

|                    |                                                                         |
| ------------------ | ----------------------------------------------------------------------- |
| **Paradigm**       | Purely functional, concurrent                                           |
| **First appeared** | 19 December 2026                                                        |
| **Releases**       | [On GitHub](https://github.com/purplenoodlesoop/kelp/releases)          |
| **Typing**         | Static, strong, inferred                                                |
| **Platforms**      | Linux (x86-64 and ARM), macOS                                           |
| **Licence**        | MIT                                                                     |
| **Files**          | `.kelp`                                                                 |
| **Influenced by**  | Haskell (semantics), Go (libraries, compilation), the C family (syntax) |

Kelp’s semantics are based on those of Haskell, with two main differences. Evaluation is strict instead of lazy, and side effects are algebraic effects instead of monadic input and output. An effect is answered by a handler, so a program’s network, clock or files can be replaced in a test without a change to the program. The syntax follows the C family, with braces and the type before the name. The language has thirteen keywords and one canonical layout.

The only implementation is the Kelp compiler, which is written in Go. Programs are built, checked and tested through [Nix](https://nixos.org). The language is defined by a [specification](https://github.com/purplenoodlesoop/kelp/blob/main/SPEC.md) that is kept with the compiler, and it is still subject to change.

Kelp is used in [Island](https://github.com/purplenoodlesoop/island), a private mesh network, and in [Loop](https://github.com/purplenoodlesoop/loop), which gives tickets on a board to coding agents.
